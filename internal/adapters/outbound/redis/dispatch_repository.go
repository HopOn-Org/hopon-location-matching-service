package redis

import (
	"context"
	_ "embed"
	"errors"
	"strconv"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

const (
	dispatchStreamKey = "hopon:dispatch:events"
	dispatchDueKey    = "hopon:dispatch:due"
)

//go:embed lua/dispatch_start.lua
var dispatchStartLua string

//go:embed lua/dispatch_transition.lua
var dispatchTransitionLua string
var dispatchStartScript = goredis.NewScript(dispatchStartLua)
var dispatchTransitionScript = goredis.NewScript(dispatchTransitionLua)
var dispatchUnlockScript = goredis.NewScript(`if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("DEL",KEYS[1]) end;return 0`)

type RedisDispatchRepository struct{ Client *goredis.Client }

var _ ports.DispatchStore = (*RedisDispatchRepository)(nil)

func NewRedisDispatchRepository(c *goredis.Client) *RedisDispatchRepository {
	return &RedisDispatchRepository{Client: c}
}
func dispatchStateKey(id string) string { return "hopon:dispatch:" + id + ":state" }
func dispatchTriedKey(id string) string { return "hopon:dispatch:" + id + ":tried" }
func dispatchLockKey(id string) string  { return "hopon:dispatch:" + id + ":lock" }
func dispatchFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (r *RedisDispatchRepository) valid(id string) bool {
	return r != nil && r.Client != nil && domain.ValidInternalUUID(id)
}

func (r *RedisDispatchRepository) Enqueue(ctx context.Context, q domain.MatchDispatchRequest, window time.Duration) (bool, error) {
	if !r.valid(q.RideID) || q.Validate() != nil || window < time.Millisecond || window > 10*time.Minute {
		return false, domain.ErrDispatchInvalid
	}
	code, err := dispatchStartScript.Run(ctx, r.Client, []string{dispatchStateKey(q.RideID), dispatchStreamKey, dispatchDueKey}, q.RideID, dispatchFloat(q.Pickup.Latitude), dispatchFloat(q.Pickup.Longitude), q.VehicleType, window.Milliseconds()).Int()
	if err != nil {
		return false, err
	}
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	case 2:
		return false, domain.ErrDispatchConflict
	default:
		return false, domain.ErrDispatchInvalid
	}
}

func (r *RedisDispatchRepository) transition(ctx context.Context, mode, id, a, b, c string) (bool, error) {
	if !r.valid(id) {
		return false, domain.ErrDispatchInvalid
	}
	lease := ports.DispatchLeaseFromContext(ctx)
	if lease.Token != "" && lease.RideID != id {
		return false, domain.ErrDispatchLocked
	}
	code, err := dispatchTransitionScript.Run(ctx, r.Client, []string{dispatchStateKey(id), dispatchTriedKey(id), dispatchDueKey, dispatchStreamKey, rideConfirmationKey(id), dispatchLockKey(id)}, mode, id, lease.Token, a, b, c).Int()
	if err != nil {
		return false, err
	}
	if code == -2 {
		return false, domain.ErrDispatchLocked
	}
	if code < 0 {
		return false, domain.ErrDispatchInvalid
	}
	return code == 1, nil
}

func (r *RedisDispatchRepository) Cancel(ctx context.Context, id string) error {
	_, err := r.transition(ctx, "cancel", id, "", "", "")
	return err
}

func (r *RedisDispatchRepository) Wake(ctx context.Context, id string) error {
	_, err := r.transition(ctx, "wake", id, "", "", "")
	return err
}

func (r *RedisDispatchRepository) Schedule(ctx context.Context, id string, at time.Time) error {
	if at.IsZero() {
		return domain.ErrDispatchInvalid
	}
	_, err := r.transition(ctx, "schedule", id, strconv.FormatInt(at.UnixMilli(), 10), "", "")
	return err
}

func (r *RedisDispatchRepository) ScheduleAfter(ctx context.Context, id string, delay time.Duration) error {
	if delay < 0 || delay > time.Minute {
		return domain.ErrDispatchInvalid
	}
	_, err := r.transition(ctx, "delay", id, strconv.FormatInt(delay.Milliseconds(), 10), "", "")
	return err
}

func (r *RedisDispatchRepository) AttachOffer(ctx context.Context, id string, res domain.DriverReservation) (bool, error) {
	if id != res.RideID || !domain.ValidInternalUUID(res.DriverID) || !domain.ValidOfferToken(res.ReservationID) || res.ExpiresAt.IsZero() {
		return false, domain.ErrDispatchInvalid
	}
	return r.transition(ctx, "attach", id, res.DriverID, res.ReservationID, strconv.FormatInt(res.ExpiresAt.UnixMilli(), 10))
}

func (r *RedisDispatchRepository) ClearOffer(ctx context.Context, id, driver, token string) (bool, error) {
	if !domain.ValidInternalUUID(driver) || !domain.ValidOfferToken(token) {
		return false, domain.ErrDispatchInvalid
	}
	return r.transition(ctx, "clear", id, driver, token, "")
}

func (r *RedisDispatchRepository) MarkNoDriverPending(ctx context.Context, id string) (bool, error) {
	return r.transition(ctx, "no-driver", id, "", "", "")
}

func (r *RedisDispatchRepository) MarkFinished(ctx context.Context, id string, status domain.DispatchStatus) error {
	ok, err := r.transition(ctx, "finish", id, string(status), "", "")
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrDispatchInactive
	}
	return nil
}

func (r *RedisDispatchRepository) Now(ctx context.Context) (time.Time, error) {
	if r == nil || r.Client == nil {
		return time.Time{}, domain.ErrDispatchInvalid
	}
	return r.Client.Time(ctx).Result()
}

func (r *RedisDispatchRepository) Due(ctx context.Context, limit int) ([]string, error) {
	if r == nil || r.Client == nil || limit < 1 || limit > 100 {
		return nil, domain.ErrDispatchInvalid
	}
	now, err := r.Now(ctx)
	if err != nil {
		return nil, err
	}
	return r.Client.ZRangeByScore(ctx, dispatchDueKey, &goredis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.UnixMilli(), 10), Count: int64(limit)}).Result()
}

func (r *RedisDispatchRepository) Acquire(ctx context.Context, id string, ttl time.Duration) (string, bool, error) {
	if !r.valid(id) || ttl < time.Millisecond || ttl > time.Minute {
		return "", false, domain.ErrDispatchInvalid
	}
	token, err := generateReservationID()
	if err != nil {
		return "", false, err
	}
	ok, err := r.Client.SetNX(ctx, dispatchLockKey(id), token, ttl).Result()
	return token, ok, err
}

func (r *RedisDispatchRepository) Unlock(ctx context.Context, id, token string) error {
	if !r.valid(id) || !domain.ValidOfferToken(token) {
		return domain.ErrDispatchInvalid
	}
	return dispatchUnlockScript.Run(ctx, r.Client, []string{dispatchLockKey(id)}, token).Err()
}

func (r *RedisDispatchRepository) Get(ctx context.Context, id string) (domain.DispatchState, error) {
	s := domain.DispatchState{TriedDrivers: map[string]bool{}}
	if !r.valid(id) {
		return s, domain.ErrDispatchInvalid
	}
	m, err := r.Client.HGetAll(ctx, dispatchStateKey(id)).Result()
	if err != nil {
		return s, err
	}
	if len(m) == 0 {
		return s, domain.ErrDispatchNotFound
	}
	if m["ride_id"] != id {
		return s, domain.ErrDispatchInvalid
	}
	s.Request.RideID = id
	s.Request.VehicleType = m["vehicle_type"]
	s.Status = domain.DispatchStatus(m["status"])
	s.DriverID = m["driver_id"]
	s.ReservationID = m["reservation_id"]
	s.Finished = m["finished"] == "1"
	switch s.Status {
	case domain.DispatchCancelled:
	case domain.DispatchSearching, domain.DispatchOffered, domain.DispatchAssigned, domain.DispatchNoDriverPending, domain.DispatchNoDriver, domain.DispatchCompleted:
	default:
		return s, domain.ErrDispatchInvalid
	}
	if m["pickup_lat"] != "" {
		lat, e1 := strconv.ParseFloat(m["pickup_lat"], 64)
		lng, e2 := strconv.ParseFloat(m["pickup_lng"], 64)
		s.Request.Pickup = domain.GeoPoint{Latitude: lat, Longitude: lng}
		if e1 != nil || e2 != nil || s.Request.Validate() != nil {
			return s, domain.ErrDispatchInvalid
		}
	}
	for field, dest := range map[string]*time.Time{"deadline_ms": &s.SearchDeadline, "offer_expires_at_ms": &s.OfferExpiresAt} {
		if m[field] != "" {
			ms, e := strconv.ParseInt(m[field], 10, 64)
			if e != nil || ms <= 0 {
				return s, domain.ErrDispatchInvalid
			}
			*dest = time.UnixMilli(ms).UTC()
		}
	}
	if m["attempts"] != "" {
		n, e := strconv.Atoi(m["attempts"])
		if e != nil || n < 0 || n > 50 {
			return s, domain.ErrDispatchInvalid
		}
		s.Attempts = n
	}
	count, err := r.Client.SCard(ctx, dispatchTriedKey(id)).Result()
	if err != nil {
		return s, err
	}
	if count > 50 {
		return s, domain.ErrDispatchInvalid
	}
	tried, err := r.Client.SMembers(ctx, dispatchTriedKey(id)).Result()
	if err != nil {
		return s, err
	}
	for _, driver := range tried {
		s.TriedDrivers[driver] = true
	}
	confirmation, err := r.Client.HGet(ctx, rideConfirmationKey(id), "status").Result()
	if err != nil && !errors.Is(err, goredis.Nil) {
		return s, err
	}
	s.ConfirmationStatus = confirmation
	// Recover the reserve-before-attach crash window using both ownership hashes.
	lease, err := r.Client.HGetAll(ctx, reservationRideKey(id)).Result()
	if err != nil {
		return s, err
	}
	if len(lease) > 0 {
		driver, token := lease["driver_id"], lease["reservation_id"]
		if !domain.ValidInternalUUID(driver) || !domain.ValidOfferToken(token) {
			return s, domain.ErrReservationInconsistent
		}
		d, err := r.Client.HGetAll(ctx, reservationDriverKey(driver)).Result()
		if err != nil {
			return s, err
		}
		if d["ride_id"] == id && d["reservation_id"] == token {
			expiry, e := strconv.ParseInt(d["expires_at_ms"], 10, 64)
			if e != nil {
				return s, domain.ErrReservationInconsistent
			}
			s.Reservation = &domain.DriverReservation{RideID: id, DriverID: driver, VehicleID: d["vehicle_id"], VehicleType: d["vehicle_type"], ReservationID: token, ExpiresAt: time.UnixMilli(expiry).UTC(), Reused: true}
		}
	}
	return s, nil
}
