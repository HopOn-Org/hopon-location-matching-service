package redis

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

const (
	reservationDeadlineIndexKey = "hopon:reservations:deadlines"
	maxLifecycleRetries         = 8
	maxRecoveryBatch            = 500
	recoveryIndexTTL            = 60 * time.Second
)

//go:embed lua/finalize_reservation.lua
var finalizeReservationLua string
var finalizeReservationScript = goredis.NewScript(finalizeReservationLua)
var _ ports.ReservationLifecycleRepository = (*ReservationRepository)(nil)

const (
	lifecycleReleasedAvailable int64 = iota
	lifecycleReleasedOffline
	lifecycleCleanedUnchanged
	lifecycleOrphaned
	lifecycleNotDue
	lifecycleNotOwner
	lifecycleCellChanged
	lifecycleStateMissing
	lifecycleInconsistent
)

type lifecycleSnapshot struct {
	Cell                  domain.Cell
	RideID, ReservationID string
}

func (r *ReservationRepository) readLifecycleSnapshot(ctx context.Context, driver string) (lifecycleSnapshot, error) {
	var result lifecycleSnapshot
	fields, err := r.client.HGetAll(ctx, reservationStateKey(driver)).Result()
	if err != nil {
		return result, fmt.Errorf("read reservation snapshot: %w", err)
	}

	if len(fields) == 0 {
		result.Cell = domain.Cell{ID: "none", Resolution: 9}
		return result, nil
	}

	cell, resText := fields["h3_cell"], fields["h3_resolution"]
	res, err := strconv.Atoi(resText)
	if err != nil || res < 0 || res > 15 || strconv.Itoa(res) != resText || !reservationCellPattern.MatchString(cell) {
		return result, domain.ErrReservationInconsistent
	}

	result.Cell = domain.Cell{ID: cell, Resolution: res}
	result.RideID, result.ReservationID = fields["reserved_ride_id"], fields["reservation_id"]

	return result, nil
}

func (r *ReservationRepository) finalize(ctx context.Context, mode, driver, ride, token string, maxGPSAge time.Duration) (int64, error) {
	if r == nil || r.client == nil || maxGPSAge < time.Millisecond || (mode != "release" && mode != "expire") {
		return 0, domain.ErrReservationInvalidInput
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	validation := domain.ReleaseReservationRequest{RideID: driver, DriverID: driver, ReservationID: "00000000000000000000000000000000", MaxGPSAge: maxGPSAge}
	if validation.Validate() != nil {
		return 0, domain.ErrReservationInvalidInput
	}

	if mode == "release" {
		validation.RideID, validation.ReservationID = ride, token
		if err := validation.Validate(); err != nil {
			return 0, err
		}
	}

	for attempt := 0; attempt < maxLifecycleRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		snapshot, err := r.readLifecycleSnapshot(ctx, driver)
		if err != nil {
			return 0, err
		}
		actualRide, actualToken := ride, token

		if mode == "expire" {
			actualRide, actualToken = snapshot.RideID, snapshot.ReservationID
			if actualRide != "" {
				validation.RideID, validation.ReservationID = actualRide, actualToken
				if validation.Validate() != nil {
					return 0, domain.ErrReservationInconsistent
				}
			} else if actualToken != "" {
				return 0, domain.ErrReservationInconsistent
			}
		}
		rideKey := "ride:_orphan_:reservation"
		if actualRide != "" {
			rideKey = reservationRideKey(actualRide)
		}

		code, err := finalizeReservationScript.Run(ctx, r.client, []string{
			reservationStateKey(driver), reservationDriverKey(driver), rideKey, cellIndexKey(snapshot.Cell), reservationDeadlineIndexKey, dispatchLockKey(ride),
		}, mode, driver, actualRide, actualToken, snapshot.Cell.ID, strconv.Itoa(snapshot.Cell.Resolution), maxGPSAge.Milliseconds(), reservationFutureSkew.Milliseconds(), recoveryIndexTTL.Milliseconds(), ports.DispatchLeaseFromContext(ctx).Token).Int64()
		if err != nil {
			return 0, fmt.Errorf("execute reservation lifecycle: %w", err)
		}

		if code == -2 {
			return 0, domain.ErrDispatchLocked
		}
		if code == lifecycleCellChanged {
			continue
		}

		return code, nil
	}
	return 0, domain.ErrReservationStateChanged
}

func (r *ReservationRepository) Release(ctx context.Context, req domain.ReleaseReservationRequest) (domain.ReservationReleaseResult, error) {
	result := domain.ReservationReleaseResult{DriverID: req.DriverID, RideID: req.RideID}
	if err := req.Validate(); err != nil {
		return result, err
	}
	code, err := r.finalize(ctx, "release", req.DriverID, req.RideID, req.ReservationID, req.MaxGPSAge)
	if err != nil {
		return result, err
	}
	switch code {
	case lifecycleReleasedAvailable:
		result.Released = true
		result.Availability = domain.DriverAvailable
	case lifecycleReleasedOffline:
		result.Released = true
		result.Availability = domain.DriverOffline
	case lifecycleNotOwner:
		return result, domain.ErrReservationNotOwner
	case lifecycleStateMissing:
		return result, domain.ErrReservationNotFound
	default:
		return result, domain.ErrReservationInconsistent
	}
	return result, nil
}

func (r *ReservationRepository) RecoverExpired(ctx context.Context, limit int, maxGPSAgeMs int64) (domain.ReservationRecoveryStats, error) {
	var stats domain.ReservationRecoveryStats
	if r == nil || r.client == nil || limit <= 0 || limit > maxRecoveryBatch || maxGPSAgeMs <= 0 || maxGPSAgeMs > math.MaxInt64/int64(time.Millisecond) {
		return stats, domain.ErrReservationInvalidInput
	}
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	now, err := r.client.Time(ctx).Result()
	if err != nil {
		return stats, fmt.Errorf("read Redis time: %w", err)
	}
	ids, err := r.client.ZRangeByScore(ctx, reservationDeadlineIndexKey, &goredis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.UnixMilli(), 10), Count: int64(limit)}).Result()
	if err != nil {
		return stats, fmt.Errorf("read reservation deadlines: %w", err)
	}
	var failures []error
	for _, driver := range ids {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		stats.Checked++
		code, err := r.finalize(ctx, "expire", driver, "", "", time.Duration(maxGPSAgeMs)*time.Millisecond)
		if err != nil {
			stats.Skipped++
			failures = append(failures, fmt.Errorf("recover driver %s: %w", driver, err))
			continue
		}
		switch code {
		case lifecycleReleasedAvailable, lifecycleReleasedOffline, lifecycleCleanedUnchanged:
			stats.Released++
		case lifecycleOrphaned:
			stats.Orphaned++
		case lifecycleNotDue, lifecycleNotOwner:
			stats.Skipped++
		default:
			stats.Skipped++
			failures = append(failures, fmt.Errorf("recover driver %s: %w", driver, domain.ErrReservationInconsistent))
		}
	}
	return stats, errors.Join(failures...)
}
