package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

const maxLocationUpdateRetries = 8

type DriverStateRepository struct {
	client               *goredis.Client
	ttl                  time.Duration
	freshGPSAge          time.Duration
	requireOnlineSession bool
}

var _ ports.DriverStateRepository = (*DriverStateRepository)(nil)

func NewDriverStateRepository(
	client *goredis.Client,
	ttl time.Duration,
	freshGPSAge time.Duration,
	requireSession ...bool,
) *DriverStateRepository {
	return &DriverStateRepository{
		client:      client,
		ttl:         ttl,
		freshGPSAge: freshGPSAge, requireOnlineSession: len(requireSession) > 0 && requireSession[0],
	}
}

func (r *DriverStateRepository) previousCellKeys(
	ctx context.Context,
	stateKey string,
	newCell domain.Cell,
) (string, string, string, error) {
	values, err := r.client.HMGet(
		ctx,
		stateKey,
		"h3_cell",
		"h3_resolution",
	).Result()

	if err != nil {
		return "", "", "", err
	}

	oldCellID := redisString(values[0])
	oldResolutionText := redisString(values[1])

	oldCellKey := cellIndexKey(newCell)

	if oldCellID != "" {
		resolution := newCell.Resolution

		if oldResolutionText != "" {
			resolution, err = strconv.Atoi(oldResolutionText)
			if err != nil || resolution < 0 || resolution > 15 {
				return "", "", "", fmt.Errorf(
					"invalid stored H3 resolution: %q",
					oldResolutionText,
				)
			}
		}

		oldCellKey = cellIndexKey(domain.Cell{
			ID:         oldCellID,
			Resolution: resolution,
		})
	}

	return oldCellID, oldResolutionText, oldCellKey, nil
}

func (r *DriverStateRepository) Save(
	ctx context.Context,
	location domain.DriverLocation,
) error {
	stateKey := fmt.Sprintf(
		"driver:%s:state",
		location.DriverID,
	)

	newCellKey := cellIndexKey(location.Cell)

	for attempt := 0; attempt < maxLocationUpdateRetries; attempt++ {
		oldCellID, oldResolution, oldCellKey, err :=
			r.previousCellKeys(ctx, stateKey, location.Cell)

		if err != nil {
			return fmt.Errorf("read previous cell: %w", err)
		}

		code, err := updateLocationScript.Run(
			ctx,
			r.client,
			[]string{stateKey, oldCellKey, newCellKey, driverOnlineKey(location.DriverID)},
			location.DriverID,
			strconv.FormatFloat(
				location.Point.Latitude, 'f', -1, 64,
			),
			strconv.FormatFloat(
				location.Point.Longitude, 'f', -1, 64,
			),
			location.Cell.ID,
			location.Cell.Resolution,
			location.RecordedAt.UnixMilli(),
			location.UpdatedAt.UnixMilli(),
			r.ttl.Milliseconds(),
			oldCellID,
			oldResolution,
			location.Vehicle.VehicleID,
			location.Vehicle.VehicleType,
			strconv.FormatBool(location.Vehicle.MatchingEligible), location.OnlineSessionID, strconv.FormatBool(r.requireOnlineSession),
		).Int()

		if err != nil {
			return fmt.Errorf("update driver state: %w", err)
		}

		switch code {
		case 0:
			return nil
		case 1:
			continue
		case 5:
			return domain.ErrOnlineForbidden
		case 2:
			return domain.ErrStaleEvent
		default:
			return fmt.Errorf(
				"unexpected update script result: %d",
				code,
			)
		}
	}

	return fmt.Errorf(
		"concurrent driver location changes exceeded retry limit",
	)
}

func (r *DriverStateRepository) SetAvailability(
	ctx context.Context,
	driverID string,
	status domain.DriverAvailability,
	eventAt time.Time,
	vehicles ...domain.Vehicle,
) error {
	var vehicle domain.Vehicle
	if len(vehicles) > 0 {
		vehicle = vehicles[0]
	}
	return r.SetSessionAvailability(ctx, driverID, status, eventAt, "", vehicle)
}
func (r *DriverStateRepository) SetSessionAvailability(ctx context.Context, driverID string, status domain.DriverAvailability, eventAt time.Time, sessionID string, vehicle domain.Vehicle) error {
	stateKey := fmt.Sprintf(
		"driver:%s:state",
		driverID,
	)

	for attempt := 0; attempt < maxLocationUpdateRetries; attempt++ {
		fallbackCell := domain.Cell{
			ID:         "none",
			Resolution: 9,
		}

		oldCellID, oldResolution, oldCellKey, err :=
			r.previousCellKeys(
				ctx,
				stateKey,
				fallbackCell,
			)

		if err != nil {
			return fmt.Errorf("read previous cell: %w", err)
		}

		code, err := setAvailabilityScript.Run(
			ctx,
			r.client,
			[]string{stateKey, oldCellKey, driverOnlineKey(driverID)},
			driverID,
			string(status),
			eventAt.UnixMilli(),
			time.Now().UTC().UnixMilli(),
			r.ttl.Milliseconds(),
			oldCellID,
			oldResolution,
			r.freshGPSAge.Milliseconds(),
			vehicle.VehicleID,
			vehicle.VehicleType,
			strconv.FormatBool(vehicle.MatchingEligible), sessionID, strconv.FormatBool(r.requireOnlineSession),
		).Int()

		if err != nil {
			return fmt.Errorf(
				"update driver availability: %w",
				err,
			)
		}

		switch code {
		case 0:
			return nil
		case 1:
			continue
		case 5:
			return domain.ErrOnlineForbidden
		case 2:
			return domain.ErrStaleEvent
		case 3:
			return domain.ErrDriverOnRide
		case 4:
			return nil
		default:
			return fmt.Errorf(
				"unexpected availability result: %d",
				code,
			)
		}
	}

	return fmt.Errorf(
		"concurrent availability changes exceeded retry limit",
	)
}

func redisString(value interface{}) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
