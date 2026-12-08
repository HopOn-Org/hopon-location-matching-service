package redis

import (
	"context"
	_ "embed"
	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/domain"
	"strconv"
	"time"
)

//go:embed lua/driver_online.lua
var driverOnlineLua string
var driverOnlineScript = goredis.NewScript(driverOnlineLua)

type DriverOnlineRepository struct{ client *goredis.Client }

func NewDriverOnlineRepository(c *goredis.Client) *DriverOnlineRepository {
	return &DriverOnlineRepository{client: c}
}
func driverOnlineKey(id string) string { return "driver:" + id + ":online" }
func (r *DriverOnlineRepository) run(ctx context.Context, mode, driver, id string, v domain.Vehicle, ttl time.Duration) (domain.DriverOnlineSession, error) {
	var empty domain.DriverOnlineSession
	if r == nil || r.client == nil || !domain.ValidInternalUUID(driver) {
		return empty, domain.ErrOnlineInvalid
	}
	for attempt := 0; attempt < 8; attempt++ {
		fields, err := r.client.HMGet(ctx, reservationStateKey(driver), "h3_cell", "h3_resolution").Result()
		if err != nil {
			return empty, err
		}
		cellText, res := redisString(fields[0]), redisString(fields[1])
		cell := domain.Cell{ID: "none", Resolution: 9}
		if cellText != "" {
			n, e := strconv.Atoi(res)
			if e != nil || n < 0 || n > 15 || !reservationCellPattern.MatchString(cellText) {
				return empty, domain.ErrOnlineUnavailable
			}
			cell = domain.Cell{ID: cellText, Resolution: n}
		}
		values, err := driverOnlineScript.Run(ctx, r.client, []string{driverOnlineKey(driver), reservationStateKey(driver), cellIndexKey(cell)}, mode, driver, id, v.VehicleID, v.VehicleType, ttl.Milliseconds(), cellText, res).Slice()
		if err != nil {
			return empty, err
		}
		if len(values) == 0 {
			return empty, domain.ErrOnlineUnavailable
		}
		code := redisString(values[0])
		if code == "3" {
			continue
		}
		if code == "1" || code == "2" {
			return empty, domain.ErrOnlineConflict
		}
		if code != "0" {
			return empty, domain.ErrOnlineUnavailable
		}
		if mode == "offline" {
			return empty, nil
		}
		if len(values) != 6 {
			return empty, domain.ErrOnlineUnavailable
		}
		ms, e := strconv.ParseInt(redisString(values[5]), 10, 64)
		if e != nil {
			return empty, domain.ErrOnlineUnavailable
		}
		return domain.DriverOnlineSession{DriverID: driver, SessionID: redisString(values[1]), VehicleID: redisString(values[2]), VehicleType: redisString(values[3]), Status: domain.DriverAvailability(redisString(values[4])), ExpiresAt: time.UnixMilli(ms).UTC()}, nil
	}
	return empty, domain.ErrReservationStateChanged
}
func (r *DriverOnlineRepository) Online(ctx context.Context, driver string, v domain.Vehicle, id string, ttl time.Duration) (domain.DriverOnlineSession, error) {
	if !domain.ValidOfferToken(id) || !domain.ValidInternalUUID(v.VehicleID) || v.Validate() != nil || !v.MatchingEligible || ttl < 30*time.Second || ttl > 5*time.Minute {
		return domain.DriverOnlineSession{}, domain.ErrOnlineInvalid
	}
	return r.run(ctx, "online", driver, id, v, ttl)
}
func (r *DriverOnlineRepository) Renew(ctx context.Context, driver, id string, ttl time.Duration) (domain.DriverOnlineSession, error) {
	if !domain.ValidOfferToken(id) || ttl < 30*time.Second || ttl > 5*time.Minute {
		return domain.DriverOnlineSession{}, domain.ErrOnlineInvalid
	}
	return r.run(ctx, "renew", driver, id, domain.Vehicle{}, ttl)
}
func (r *DriverOnlineRepository) Session(ctx context.Context, driver string) (*domain.DriverOnlineSession, error) {
	s, err := r.run(ctx, "read", driver, "", domain.Vehicle{}, 0)
	if err == domain.ErrOnlineConflict {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}
func (r *DriverOnlineRepository) Offline(ctx context.Context, driver, id string) error {
	if !domain.ValidOfferToken(id) {
		return domain.ErrOnlineInvalid
	}
	_, err := r.run(ctx, "offline", driver, id, domain.Vehicle{}, 0)
	return err
}
