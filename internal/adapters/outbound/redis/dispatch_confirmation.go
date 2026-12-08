package redis

import (
	"context"
	_ "embed"
	"errors"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"strconv"

	goredis "github.com/redis/go-redis/v9"
)

//go:embed lua/finish_ride_assignment.lua
var finishRideAssignmentLua string
var finishRideAssignmentScript = goredis.NewScript(finishRideAssignmentLua)
var _ ports.DispatchConfirmationReader = (*RideOfferRepository)(nil)

func (r *RideOfferRepository) Confirmation(ctx context.Context, id string) (*domain.PendingAssignment, error) {
	if !r.valid() || !domain.ValidInternalUUID(id) {
		return nil, domain.ErrOfferInvalid
	}
	status, err := r.client.HGet(ctx, rideConfirmationKey(id), "status").Result()
	if errors.Is(err, goredis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := r.readConfirmation(ctx, id)
	if err != nil {
		return nil, err
	}
	if status == "ABORTED" || status == "COMPLETED" {
		return nil, nil
	}
	return &p, nil
}

func (r *RideOfferRepository) FinishRide(ctx context.Context, p domain.PendingAssignment, status string) error {
	if !r.valid() || p.Validate() != nil || (status != "CANCELLED" && status != "COMPLETED" && status != "NO_DRIVER_FOUND") {
		return domain.ErrAssignmentInconsistent
	}
	for attempt := 0; attempt < 8; attempt++ {
		fields, err := r.client.HMGet(ctx, reservationStateKey(p.DriverID), "h3_cell", "h3_resolution").Result()
		if err != nil {
			return err
		}
		cellText, resText := redisString(fields[0]), redisString(fields[1])
		cell := domain.Cell{ID: "none", Resolution: 9}
		if cellText != "" {
			n, e := strconv.Atoi(resText)
			if e != nil || n < 0 || n > 15 || !reservationCellPattern.MatchString(cellText) {
				return domain.ErrAssignmentInconsistent
			}
			cell = domain.Cell{ID: cellText, Resolution: n}
		}
		code, err := finishRideAssignmentScript.Run(ctx, r.client, []string{reservationStateKey(p.DriverID), rideConfirmationKey(p.RideID), confirmationRetryIndexKey, driverOfferChannel(p.DriverID), cellIndexKey(cell)}, p.RideID, p.DriverID, p.ReservationID, status, cellText, resText).Int()
		if err != nil {
			return err
		}
		if code == 3 {
			continue
		}
		if code == 0 || code == 1 {
			return nil
		}
		return domain.ErrAssignmentInconsistent
	}
	return domain.ErrReservationStateChanged
}
