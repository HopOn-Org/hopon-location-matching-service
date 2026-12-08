package redis

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"strconv"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

//go:embed lua/create_ride_offer.lua
var createRideOfferLua string

//go:embed lua/accept_ride_offer.lua
var acceptRideOfferLua string

//go:embed lua/confirm_ride_assignment.lua
var confirmRideAssignmentLua string
var createRideOfferScript = goredis.NewScript(createRideOfferLua)
var acceptRideOfferScript = goredis.NewScript(acceptRideOfferLua)
var confirmRideAssignmentScript = goredis.NewScript(confirmRideAssignmentLua)

const confirmationRetryIndexKey = "hopon:assignments:pending"

var currentRideOfferScript = goredis.NewScript(`
local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
if redis.call("HGET",KEYS[5],"status")~="OFFERED" or redis.call("HGET",KEYS[5],"driver_id")~=ARGV[1] then return {} end
local token=redis.call("HGET",KEYS[4],"reservation_id")
local expiry=tonumber(redis.call("HGET",KEYS[4],"expires_at_ms") or "")
if redis.call("HGET",KEYS[5],"reservation_id")~=token or not token or not expiry or expiry<=now or redis.call("HGET",KEYS[4],"ride_id")~=ARGV[2]
    or redis.call("HGET",KEYS[4],"driver_id")~=ARGV[1]
    or redis.call("HGET",KEYS[1],"availability")~="RESERVED"
    or redis.call("HGET",KEYS[1],"reserved_ride_id")~=ARGV[2]
    or redis.call("HGET",KEYS[1],"reservation_id")~=token
    or tonumber(redis.call("HGET",KEYS[1],"reservation_expires_at_ms") or "")~=expiry
    or redis.call("HGET",KEYS[2],"ride_id")~=ARGV[2] or redis.call("HGET",KEYS[2],"reservation_id")~=token
    or redis.call("HGET",KEYS[3],"driver_id")~=ARGV[1] or redis.call("HGET",KEYS[3],"reservation_id")~=token then return {} end
return redis.call("HGETALL",KEYS[4])`)
var deferRideConfirmationScript = goredis.NewScript(`
if redis.call("HGET",KEYS[1],"status")=="PENDING" then
 local clock=redis.call("TIME");local now=tonumber(clock[1])*1000+math.floor(tonumber(clock[2])/1000)
 redis.call("ZADD",KEYS[2],now+tonumber(ARGV[1]),ARGV[2]);return 1
end
redis.call("ZREM",KEYS[2],ARGV[2]);return 0`)

type RideOfferRepository struct {
	client    *goredis.Client
	maxGPSAge time.Duration
}

var _ ports.RideOfferStore = (*RideOfferRepository)(nil)
var _ ports.DriverOfferEvents = (*RideOfferRepository)(nil)

func NewRideOfferRepository(c *goredis.Client, age ...time.Duration) *RideOfferRepository {
	a := 30 * time.Second
	if len(age) > 0 {
		a = age[0]
	}
	return &RideOfferRepository{client: c, maxGPSAge: a}
}
func driverOfferKey(id string) string      { return "driver:" + id + ":offer" }
func rideConfirmationKey(id string) string { return "ride:" + id + ":confirmation" }
func driverOfferChannel(id string) string  { return "hopon:driver-offers:" + id }
func (r *RideOfferRepository) valid() bool {
	return r != nil && r.client != nil && r.maxGPSAge >= time.Millisecond
}
func (r *RideOfferRepository) Create(ctx context.Context, lease domain.DriverReservation, p domain.GeoPoint) (domain.RideOffer, error) {
	var empty domain.RideOffer
	if !r.valid() || !domain.ValidInternalUUID(lease.RideID) || !domain.ValidInternalUUID(lease.DriverID) || !domain.ValidInternalUUID(lease.VehicleID) || !domain.ValidOfferToken(lease.ReservationID) || p.Validate() != nil {
		return empty, domain.ErrOfferInvalid
	}
	if (domain.Vehicle{VehicleID: lease.VehicleID, VehicleType: lease.VehicleType}).Validate() != nil {
		return empty, domain.ErrOfferInvalid
	}
	id, err := generateReservationID()
	if err != nil {
		return empty, err
	}
	code, err := createRideOfferScript.Run(ctx, r.client, []string{reservationStateKey(lease.DriverID), reservationDriverKey(lease.DriverID), reservationRideKey(lease.RideID), driverOfferKey(lease.DriverID), driverOfferChannel(lease.DriverID), rideConfirmationKey(lease.RideID), dispatchStateKey(lease.RideID)}, lease.RideID, lease.DriverID, lease.VehicleID, lease.ReservationID, id, strconv.FormatFloat(p.Latitude, 'f', -1, 64), strconv.FormatFloat(p.Longitude, 'f', -1, 64), lease.VehicleType).Int()
	if err != nil {
		return empty, err
	}
	if code == 2 {
		return empty, domain.ErrOfferUnavailable
	}
	if code != 0 && code != 1 {
		return empty, domain.ErrAssignmentInconsistent
	}
	s, err := r.Current(ctx, lease.DriverID)
	if err != nil {
		return empty, err
	}
	if s == nil || s.Offer.RideID != lease.RideID || s.ReservationID != lease.ReservationID {
		return empty, domain.ErrOfferUnavailable
	}
	return s.Offer, nil
}

func (r *RideOfferRepository) Current(ctx context.Context, id string) (*domain.StoredRideOffer, error) {
	if !r.valid() || !domain.ValidInternalUUID(id) {
		return nil, domain.ErrOfferInvalid
	}
	ride, err := r.client.HGet(ctx, driverOfferKey(id), "ride_id").Result()
	if errors.Is(err, goredis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !domain.ValidInternalUUID(ride) {
		return nil, domain.ErrAssignmentInconsistent
	}
	fields, err := currentRideOfferScript.Run(ctx, r.client, []string{reservationStateKey(id), reservationDriverKey(id), reservationRideKey(ride), driverOfferKey(id), dispatchStateKey(ride)}, id, ride).StringSlice()
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, nil
	}
	if len(fields)%2 != 0 {
		return nil, domain.ErrAssignmentInconsistent
	}
	m := map[string]string{}
	for i := 0; i < len(fields); i += 2 {
		m[fields[i]] = fields[i+1]
	}
	lat, e1 := strconv.ParseFloat(m["pickup_lat"], 64)
	lng, e2 := strconv.ParseFloat(m["pickup_lng"], 64)
	expiry, e3 := strconv.ParseInt(m["expires_at_ms"], 10, 64)
	s := &domain.StoredRideOffer{Offer: domain.RideOffer{OfferID: m["offer_id"], RideID: ride, DriverID: id, VehicleID: m["vehicle_id"], Pickup: domain.GeoPoint{Latitude: lat, Longitude: lng}, ExpiresAt: time.UnixMilli(expiry).UTC()}, ReservationID: m["reservation_id"]}
	if e1 != nil || e2 != nil || e3 != nil || s.Offer.Pickup.Validate() != nil || !domain.ValidOfferToken(s.Offer.OfferID) || !domain.ValidOfferToken(s.ReservationID) || !domain.ValidInternalUUID(s.Offer.VehicleID) {
		return nil, domain.ErrAssignmentInconsistent
	}
	return s, nil
}

func (r *RideOfferRepository) readConfirmation(ctx context.Context, id string) (domain.PendingAssignment, error) {
	m, err := r.client.HGetAll(ctx, rideConfirmationKey(id)).Result()
	if err != nil {
		return domain.PendingAssignment{}, err
	}
	p := domain.PendingAssignment{RideID: m["ride_id"], DriverID: m["driver_id"], VehicleID: m["vehicle_id"], OfferID: m["offer_id"], ReservationID: m["reservation_id"], Status: m["status"]}
	if p.RideID != id || p.Validate() != nil {
		return domain.PendingAssignment{}, domain.ErrAssignmentInconsistent
	}
	return p, nil
}

func (r *RideOfferRepository) Accept(ctx context.Context, driver, ride, offer string) (domain.PendingAssignment, error) {
	var empty domain.PendingAssignment
	if !r.valid() || !domain.ValidInternalUUID(driver) || !domain.ValidInternalUUID(ride) || !domain.ValidOfferToken(offer) {
		return empty, domain.ErrOfferInvalid
	}
	code, err := acceptRideOfferScript.Run(ctx, r.client, []string{reservationStateKey(driver), reservationDriverKey(driver), reservationRideKey(ride), driverOfferKey(driver), rideConfirmationKey(ride), confirmationRetryIndexKey, reservationDeadlineIndexKey, driverOfferChannel(driver), dispatchStateKey(ride)}, driver, ride, offer, r.maxGPSAge.Milliseconds()).Int()
	if err != nil {
		return empty, err
	}
	if code == 3 {
		return empty, domain.ErrOfferUnavailable
	}
	if code < 0 || code > 2 {
		return empty, domain.ErrAssignmentInconsistent
	}
	p, err := r.readConfirmation(ctx, ride)
	if err != nil {
		return empty, err
	}
	if p.DriverID != driver || p.OfferID != offer {
		return empty, domain.ErrOfferNotOwner
	}
	return p, nil
}

func (r *RideOfferRepository) Confirm(ctx context.Context, p domain.PendingAssignment) error {
	if !r.valid() {
		return domain.ErrOfferInvalid
	}
	if err := p.Validate(); err != nil {
		return err
	}
	code, err := confirmRideAssignmentScript.Run(ctx, r.client, []string{reservationStateKey(p.DriverID), rideConfirmationKey(p.RideID), confirmationRetryIndexKey, driverOfferChannel(p.DriverID), dispatchStateKey(p.RideID)}, p.RideID, p.DriverID, p.OfferID, p.ReservationID, p.VehicleID).Int()
	if err != nil {
		return err
	}
	if code != 0 && code != 1 {
		return domain.ErrAssignmentInconsistent
	}
	return nil
}
func (r *RideOfferRepository) AssignmentForDriver(ctx context.Context, id string) (*domain.PendingAssignment, error) {
	if !r.valid() || !domain.ValidInternalUUID(id) {
		return nil, domain.ErrOfferInvalid
	}
	values, err := r.client.HMGet(ctx, reservationStateKey(id), "assignment_pending", "reserved_ride_id", "active_ride_id", "last_ride_id").Result()
	if err != nil {
		return nil, err
	}
	ride := redisString(values[2])
	if redisString(values[0]) == "1" {
		ride = redisString(values[1])
	}
	if ride == "" {
		outcome, err := r.cancelledOffer(ctx, id)
		if err != nil || outcome != nil {
			return outcome, err
		}
		ride = redisString(values[3])
		if ride == "" {
			return nil, nil
		}
	}

	if !domain.ValidInternalUUID(ride) {
		return nil, domain.ErrAssignmentInconsistent
	}
	p, err := r.readConfirmation(ctx, ride)
	if err != nil {
		return nil, err
	}
	if p.DriverID != id {
		return nil, domain.ErrOfferNotOwner
	}
	return &p, nil
}

// cancelledOffer exposes no ownership token outside the application port.
func (r *RideOfferRepository) cancelledOffer(ctx context.Context, id string) (*domain.PendingAssignment, error) {
	m, err := r.client.HGetAll(ctx, driverOfferKey(id)).Result()
	if err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, nil
	}
	if !domain.ValidInternalUUID(m["ride_id"]) || m["driver_id"] != id {
		return nil, domain.ErrAssignmentInconsistent
	}
	status, err := r.client.HGet(ctx, dispatchStateKey(m["ride_id"]), "status").Result()
	if errors.Is(err, goredis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if status != "CANCELLED" {
		return nil, nil
	}
	p := domain.PendingAssignment{RideID: m["ride_id"], DriverID: id, VehicleID: m["vehicle_id"], OfferID: m["offer_id"], ReservationID: m["reservation_id"], Status: "ABORTED"}
	if p.Validate() != nil {
		return nil, domain.ErrAssignmentInconsistent
	}
	return &p, nil
}

func (r *RideOfferRepository) Pending(ctx context.Context, limit int) ([]domain.PendingAssignment, error) {
	if !r.valid() || limit < 1 || limit > 100 {
		return nil, domain.ErrOfferInvalid
	}
	now, err := r.client.Time(ctx).Result()
	if err != nil {
		return nil, err
	}
	ids, err := r.client.ZRangeByScore(ctx, confirmationRetryIndexKey, &goredis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.UnixMilli(), 10), Count: int64(limit)}).Result()
	if err != nil {
		return nil, err
	}
	items := make([]domain.PendingAssignment, 0, len(ids))
	var failures []error
	for _, id := range ids {
		if !domain.ValidInternalUUID(id) {
			failures = append(failures, domain.ErrAssignmentInconsistent)
			continue
		}
		p, e := r.readConfirmation(ctx, id)
		if e != nil {
			failures = append(failures, fmt.Errorf("read pending ride %s: %w", id, e))
			continue
		}
		if p.Status == "PENDING" {
			items = append(items, p)
		} else {
			if e := r.RetryLater(ctx, id, 0); e != nil {
				failures = append(failures, e)
			}
		}
	}
	return items, errors.Join(failures...)
}

func (r *RideOfferRepository) RetryLater(ctx context.Context, id string, delay time.Duration) error {
	if !r.valid() || !domain.ValidInternalUUID(id) || delay < 0 || delay > time.Hour {
		return domain.ErrOfferInvalid
	}
	return deferRideConfirmationScript.Run(ctx, r.client, []string{rideConfirmationKey(id), confirmationRetryIndexKey}, delay.Milliseconds(), id).Err()
}

func (r *RideOfferRepository) Subscribe(ctx context.Context, id string) (<-chan string, func(), error) {
	if !r.valid() || !domain.ValidInternalUUID(id) {
		return nil, nil, domain.ErrOfferInvalid
	}
	sub := r.client.Subscribe(ctx, driverOfferChannel(id))
	setup, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, err := sub.Receive(setup)
	cancel()
	if err != nil {
		sub.Close()
		return nil, nil, err
	}
	out := make(chan string, 1)
	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done); sub.Close() }) }
	in := sub.Channel()
	go func() {
		defer close(out)
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case _, ok := <-in:
				if !ok {
					return
				}
				select {
				case out <- "changed":
				default:
				}
			}
		}
	}()
	return out, stop, nil
}
