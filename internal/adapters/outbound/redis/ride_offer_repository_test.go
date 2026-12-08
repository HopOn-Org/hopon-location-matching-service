package redis

import (
	"context"
	"encoding/json"
	"errors"
	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func rideOfferFixture(t *testing.T) (*goredis.Client, *RideOfferRepository, reservationIntegrationFixture, domain.DriverReservation) {
	t.Helper()
	c := reservationIntegrationClient(t)
	f := reservationIntegrationSeed(t, c)
	req := reservationIntegrationRequest(t, c, f, "")
	lease, err := NewReservationRepository(c).TryReserve(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	store := NewRedisDispatchRepository(c)
	if _, e := store.Enqueue(context.Background(), domain.MatchDispatchRequest{RideID: lease.RideID, Pickup: domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}, VehicleType: lease.VehicleType}, time.Minute); e != nil {
		t.Fatal(e)
	}
	if ok, e := store.AttachOffer(context.Background(), lease.RideID, lease); e != nil || !ok {
		t.Fatalf("attach fixture: %v", e)
	}
	t.Cleanup(func() {
		c.Del(context.Background(), dispatchStateKey(lease.RideID), dispatchTriedKey(lease.RideID), dispatchLockKey(lease.RideID))
		c.ZRem(context.Background(), dispatchDueKey, lease.RideID)
	})
	t.Cleanup(func() {
		ctx := context.Background()
		c.Del(ctx, driverOfferKey(f.DriverID), rideConfirmationKey(req.RideID))
		c.ZRem(ctx, confirmationRetryIndexKey, req.RideID)
	})
	return c, NewRideOfferRepository(c), f, lease
}
func TestRideOfferRepositoryCreateReplayAndPrivacy(t *testing.T) {
	_, repo, f, r := rideOfferFixture(t)
	ctx := context.Background()
	p := domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}
	events, stop, err := repo.Subscribe(ctx, f.DriverID)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	o, err := repo.Create(ctx, r, p)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("no live notification")
	}
	o2, err := repo.Create(ctx, r, p)
	if err != nil || o2.OfferID != o.OfferID {
		t.Fatal("publish is not idempotent")
	}
	s, err := repo.Current(ctx, f.DriverID)
	if err != nil || s == nil || s.ReservationID != r.ReservationID {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(s.Offer)
	text := string(wire)
	if strings.Contains(text, r.ReservationID) || strings.Contains(text, r.DriverID) || strings.Contains(text, r.VehicleID) || !strings.Contains(text, `"latitude"`) {
		t.Fatalf("unsafe payload: %s", wire)
	}
}
func TestRideOfferRepositoryAcceptConcurrentAndConfirm(t *testing.T) {
	c, repo, f, r := rideOfferFixture(t)
	ctx := context.Background()
	o, err := repo.Create(ctx, r, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	out := make(chan error, 20)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, e := repo.Accept(ctx, f.DriverID, r.RideID, o.OfferID); out <- e }()
	}
	close(start)
	wg.Wait()
	close(out)
	for e := range out {
		if e != nil {
			t.Fatal(e)
		}
	}
	pending, err := repo.AssignmentForDriver(ctx, f.DriverID)
	if err != nil || pending == nil || pending.Status != "PENDING" {
		t.Fatalf("%+v %v", pending, err)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "BUSY" || c.PTTL(ctx, f.StateKey).Val() != -1 {
		t.Fatal("pending driver is not protected persistently")
	}
	if s, e := repo.Current(ctx, f.DriverID); e != nil || s != nil {
		t.Fatal("accepted offer still active")
	}
	// A stale recovery deadline and a GPS update cannot clear pending ownership.
	c.ZAdd(ctx, reservationDeadlineIndexKey, goredis.Z{Score: float64(time.Now().Add(-time.Second).UnixMilli()), Member: f.DriverID})
	if _, e := NewReservationRepository(c).RecoverExpired(ctx, 100, 30000); e != nil {
		t.Fatal(e)
	}
	if c.HGet(ctx, f.StateKey, "reservation_id").Val() != r.ReservationID {
		t.Fatal("recovery discarded pending ownership")
	}
	now := time.Now()
	vehicle := domain.Vehicle{VehicleID: f.VehicleID, VehicleType: "MINI", MatchingEligible: true}
	if e := NewDriverStateRepository(c, time.Minute, 30*time.Second).Save(ctx, domain.DriverLocation{DriverID: f.DriverID, Vehicle: vehicle, Cell: f.Cell, Point: domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}, RecordedAt: now, UpdatedAt: now}); e != nil {
		t.Fatal(e)
	}
	if c.PTTL(ctx, f.StateKey).Val() != -1 {
		t.Fatal("GPS restored a TTL to the pending lock")
	}
	// The same ride cannot acquire another driver after temporary lease deletion.
	f2 := reservationIntegrationSeed(t, c)
	req := reservationIntegrationRequest(t, c, f2, r.RideID)
	if _, e := NewReservationRepository(c).TryReserve(ctx, req); !errors.Is(e, domain.ErrReservationRideLocked) {
		t.Fatalf("pending ride reserved second driver: %v", e)
	}
	if e := repo.Confirm(ctx, *pending); e != nil {
		t.Fatal(e)
	}
	if e := repo.Confirm(ctx, *pending); e != nil {
		t.Fatal("confirmation not idempotent")
	}
	a, e := repo.AssignmentForDriver(ctx, f.DriverID)
	if e != nil || a.Status != "CONFIRMED" || c.HGet(ctx, f.StateKey, "active_ride_id").Val() != r.RideID {
		t.Fatal("confirmation not replayable")
	}
	items, e := repo.Pending(ctx, 100)
	if e != nil || len(items) != 0 {
		t.Fatal("confirmed callback still pending")
	}
}
func TestRideOfferRepositoryRejectsInvalidAcceptance(t *testing.T) {
	for _, scenario := range []string{"wrong offer", "expired", "revoked", "offline", "corrupt pending index"} {
		t.Run(scenario, func(t *testing.T) {
			c, repo, f, r := rideOfferFixture(t)
			ctx := context.Background()
			o, e := repo.Create(ctx, r, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9})
			if e != nil {
				t.Fatal(e)
			}
			id := o.OfferID
			switch scenario {
			case "wrong offer":
				id = "ffffffffffffffffffffffffffffffff"
			case "expired":
				c.HSet(ctx, f.StateKey, "reservation_expires_at_ms", time.Now().Add(-time.Second).UnixMilli())
			case "revoked":
				c.HSet(ctx, f.StateKey, "matching_eligible", "false")
			case "offline":
				c.HSet(ctx, f.StateKey, "availability_intent", "OFFLINE")
			case "corrupt pending index":
				if c.Exists(ctx, confirmationRetryIndexKey).Val() != 0 {
					t.Fatal("unexpected shared index")
				}
				c.Set(ctx, confirmationRetryIndexKey, "corrupt", time.Second)
				t.Cleanup(func() { c.Del(ctx, confirmationRetryIndexKey) })
			}
			_, e = repo.Accept(ctx, f.DriverID, r.RideID, id)
			if e == nil {
				t.Fatal("invalid offer accepted")
			}
			if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" || c.Exists(ctx, rideConfirmationKey(r.RideID)).Val() != 0 {
				t.Fatal("rejection partially mutated assignment")
			}
		})
	}
}

type redisOfferRides struct {
	calls atomic.Int32
	fail  atomic.Bool
}

func (r *redisOfferRides) AssignDriver(context.Context, string, string, string) error {
	r.calls.Add(1)
	if r.fail.Load() {
		return errors.New("ambiguous lost response")
	}
	return nil
}
func TestRideOfferRepositoryAmbiguousCallbackRecovery(t *testing.T) {
	c, repo, f, r := rideOfferFixture(t)
	ctx := context.Background()
	o, e := repo.Create(ctx, r, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9})
	if e != nil {
		t.Fatal(e)
	}
	rides := &redisOfferRides{}
	rides.fail.Store(true)
	u := usecase.NewDriverOffers(repo, NewReservationRepository(c), rides, 30*time.Second)
	if e := u.Decide(ctx, f.DriverID, r.RideID, o.OfferID, true); !errors.Is(e, domain.ErrAssignmentPending) {
		t.Fatal(e)
	}
	if c.HGet(ctx, f.StateKey, "assignment_pending").Val() != "1" {
		t.Fatal("ambiguous callback freed driver")
	}
	rides.fail.Store(false)
	if e := repo.RetryLater(ctx, r.RideID, 0); e != nil {
		t.Fatal(e)
	}
	if e := u.RetryConfirmations(ctx, 50); e != nil {
		t.Fatal(e)
	}
	a, e := repo.AssignmentForDriver(ctx, f.DriverID)
	if e != nil || a.Status != "CONFIRMED" || rides.calls.Load() != 2 {
		t.Fatal("callback recovery failed")
	}
}
func TestRideOfferRepositoryAcceptanceRacesRelease(t *testing.T) {
	c, repo, f, r := rideOfferFixture(t)
	ctx := context.Background()
	o, e := repo.Create(ctx, r, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9})
	if e != nil {
		t.Fatal(e)
	}
	start := make(chan struct{})
	out := make(chan error, 2)
	go func() { <-start; _, e := repo.Accept(ctx, f.DriverID, r.RideID, o.OfferID); out <- e }()
	go func() {
		<-start
		_, e := NewReservationRepository(c).Release(ctx, domain.ReleaseReservationRequest{RideID: r.RideID, DriverID: f.DriverID, ReservationID: r.ReservationID, MaxGPSAge: 30 * time.Second})
		out <- e
	}()
	close(start)
	wins := 0
	for i := 0; i < 2; i++ {
		e := <-out
		if e == nil {
			wins++
		} else if !errors.Is(e, domain.ErrOfferUnavailable) && !errors.Is(e, domain.ErrReservationNotOwner) {
			t.Fatal(e)
		}
	}
	if wins != 1 {
		t.Fatalf("%d racing operations succeeded", wins)
	}
	status := c.HGet(ctx, f.StateKey, "availability").Val()
	hasPending := c.Exists(ctx, rideConfirmationKey(r.RideID)).Val() == 1
	if (status == "BUSY") != hasPending || (status != "BUSY" && status != "AVAILABLE") {
		t.Fatal("contradictory assignment and availability")
	}
}
