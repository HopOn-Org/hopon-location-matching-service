package redis

import (
	"context"
	"errors"
	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"testing"
	"time"
)

func dispatchFixture(t *testing.T) (*goredis.Client, *RedisDispatchRepository, domain.MatchDispatchRequest) {
	t.Helper()
	c := reservationIntegrationClient(t)
	s := NewRedisDispatchRepository(c)
	q := domain.MatchDispatchRequest{RideID: reservationIntegrationUUID(t), Pickup: domain.GeoPoint{Latitude: 6.9, Longitude: 79.9}, VehicleType: "MINI"}
	t.Cleanup(func() {
		ctx := context.Background()
		c.Del(ctx, dispatchStateKey(q.RideID), dispatchTriedKey(q.RideID), dispatchLockKey(q.RideID))
		c.ZRem(ctx, dispatchDueKey, q.RideID)
		messages, _ := c.XRange(ctx, dispatchStreamKey, "-", "+").Result()
		for _, m := range messages {
			if m.Values["ride_id"] == q.RideID {
				c.XDel(ctx, dispatchStreamKey, m.ID)
			}
		}
	})
	return c, s, q
}
func TestRedisDispatchIdempotencyTombstoneAndLockFence(t *testing.T) {
	_, s, q := dispatchFixture(t)
	ctx := context.Background()
	if ok, e := s.Enqueue(ctx, q, time.Minute); e != nil || !ok {
		t.Fatal(e)
	}
	if ok, e := s.Enqueue(ctx, q, time.Minute); e != nil || ok {
		t.Fatal(e)
	}
	bad := q
	bad.VehicleType = "TUK"
	if _, e := s.Enqueue(ctx, bad, time.Minute); !errors.Is(e, domain.ErrDispatchConflict) {
		t.Fatal(e)
	}
	token, ok, e := s.Acquire(ctx, q.RideID, time.Second)
	if e != nil || !ok {
		t.Fatal(e)
	}
	if _, ok, _ := s.Acquire(ctx, q.RideID, time.Second); ok {
		t.Fatal("two owners")
	}
	if e := s.Unlock(ctx, q.RideID, "ffffffffffffffffffffffffffffffff"); e != nil {
		t.Fatal(e)
	}
	if _, ok, _ := s.Acquire(ctx, q.RideID, time.Second); ok {
		t.Fatal("wrong unlock")
	}
	leased := ports.WithDispatchLease(ctx, q.RideID, token)
	if e := s.ScheduleAfter(leased, q.RideID, time.Second); e != nil {
		t.Fatal(e)
	}
	if e := s.Unlock(ctx, q.RideID, token); e != nil {
		t.Fatal(e)
	}
	if e := s.ScheduleAfter(leased, q.RideID, time.Second); !errors.Is(e, domain.ErrDispatchLocked) {
		t.Fatal("stale lease mutated dispatch", e)
	}
	if e := s.Cancel(ctx, q.RideID); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Enqueue(ctx, q, time.Minute); e != nil {
		t.Fatal("identical delayed request should remain cancelled", e)
	}
	state, e := s.Get(ctx, q.RideID)
	if e != nil || state.Status != domain.DispatchCancelled {
		t.Fatal(e)
	}
	_, other, late := dispatchFixture(t)
	if e := other.Cancel(ctx, late.RideID); e != nil {
		t.Fatal(e)
	}
	if _, e := other.Enqueue(ctx, late, time.Minute); !errors.Is(e, domain.ErrDispatchConflict) {
		t.Fatal("tombstone recreated", e)
	}
}
func TestRedisDispatchFinishCannotBeRescheduled(t *testing.T) {
	c, s, q := dispatchFixture(t)
	ctx := context.Background()
	s.Enqueue(ctx, q, time.Minute)
	if ok, e := s.MarkNoDriverPending(ctx, q.RideID); e != nil || !ok {
		t.Fatal(e)
	}
	if e := s.MarkFinished(ctx, q.RideID, domain.DispatchNoDriver); e != nil {
		t.Fatal(e)
	}
	s.ScheduleAfter(ctx, q.RideID, 0)
	s.Wake(ctx, q.RideID)
	if _, e := c.ZScore(ctx, dispatchDueKey, q.RideID).Result(); !errors.Is(e, goredis.Nil) {
		t.Fatal("finished resurrected")
	}
}
func TestDispatchCancellationBlocksOfferAcceptanceAndReplay(t *testing.T) {
	c, o, f, r := rideOfferFixture(t)
	ctx := context.Background()
	offer, e := o.Create(ctx, r, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9})
	if e != nil {
		t.Fatal(e)
	}
	s := NewRedisDispatchRepository(c)
	if e = s.Cancel(ctx, r.RideID); e != nil {
		t.Fatal(e)
	}
	if _, e = o.Accept(ctx, f.DriverID, r.RideID, offer.OfferID); !errors.Is(e, domain.ErrOfferUnavailable) {
		t.Fatal(e)
	}
	if current, e := o.Current(ctx, f.DriverID); e != nil || current != nil {
		t.Fatal("cancelled replay", e)
	}
	if outcome, e := o.AssignmentForDriver(ctx, f.DriverID); e != nil || outcome == nil || outcome.Status != "ABORTED" {
		t.Fatal("cancelled offer outcome missing", e)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
		t.Fatal("cancel bypassed owner release")
	}
}

func TestRedisDispatchLeaseFencesReservationAndRelease(t *testing.T) {
	c, s, q := dispatchFixture(t)
	f := reservationIntegrationSeed(t, c)
	ctx := context.Background()
	if _, e := s.Enqueue(ctx, q, time.Minute); e != nil {
		t.Fatal(e)
	}
	token, ok, e := s.Acquire(ctx, q.RideID, time.Second)
	if e != nil || !ok {
		t.Fatal(e)
	}
	old := ports.WithDispatchLease(ctx, q.RideID, token)
	s.Unlock(ctx, q.RideID, token)
	repo := NewReservationRepository(c)
	req := reservationIntegrationRequest(t, c, f, q.RideID)
	if _, e := repo.TryReserve(old, req); e == nil {
		t.Fatal("expired worker reserved driver")
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "AVAILABLE" {
		t.Fatal("expired worker mutated driver")
	}
	r, e := repo.TryReserve(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := repo.Release(old, domain.ReleaseReservationRequest{RideID: q.RideID, DriverID: f.DriverID, ReservationID: r.ReservationID, MaxGPSAge: 30 * time.Second}); !errors.Is(e, domain.ErrDispatchLocked) {
		t.Fatal("expired worker released adopted lease", e)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
		t.Fatal("lease owner lost reservation")
	}
}
func TestDispatchAcceptedCancellationAndCompletionCleanup(t *testing.T) {
	for _, status := range []string{"CANCELLED", "COMPLETED"} {
		t.Run(status, func(t *testing.T) {
			c, o, f, r := rideOfferFixture(t)
			ctx := context.Background()
			offer, e := o.Create(ctx, r, domain.GeoPoint{Latitude: 6.9, Longitude: 79.9})
			if e != nil {
				t.Fatal(e)
			}
			p, e := o.Accept(ctx, f.DriverID, r.RideID, offer.OfferID)
			if e != nil {
				t.Fatal(e)
			}
			if status == "COMPLETED" {
				if e = o.Confirm(ctx, p); e != nil {
					t.Fatal(e)
				}
			} else {
				NewRedisDispatchRepository(c).Cancel(ctx, r.RideID)
				if e = o.Confirm(ctx, p); !errors.Is(e, domain.ErrAssignmentInconsistent) {
					t.Fatal("cancelled confirmation finalized")
				}
			}
			if e = o.FinishRide(ctx, p, status); e != nil {
				t.Fatal(e)
			}
			if e = o.FinishRide(ctx, p, status); e != nil {
				t.Fatal(e)
			}
			if c.HGet(ctx, f.StateKey, "availability").Val() != "OFFLINE" || c.HExists(ctx, f.StateKey, "active_ride_id").Val() || c.HExists(ctx, f.StateKey, "assignment_pending").Val() {
				t.Fatal("terminal lock remains")
			}
			replay, e := o.AssignmentForDriver(ctx, f.DriverID)
			if e != nil || replay == nil || (replay.Status != "ABORTED" && replay.Status != "COMPLETED") {
				t.Fatal("terminal state not replayed", e)
			}
			// An old callback must never unlock another active ride.
			c.HSet(ctx, f.StateKey, "availability", "BUSY", "active_ride_id", reservationIntegrationUUID(t))
			if e = o.FinishRide(ctx, p, status); e != nil {
				t.Fatal(e)
			}
			if c.HGet(ctx, f.StateKey, "availability").Val() != "BUSY" {
				t.Fatal("new ride unlocked")
			}
		})
	}
}
func TestRedisDispatchRecoversUnattachedReservation(t *testing.T) {
	c, s, q := dispatchFixture(t)
	f := reservationIntegrationSeed(t, c)
	ctx := context.Background()
	s.Enqueue(ctx, q, time.Minute)
	r, e := NewReservationRepository(c).TryReserve(ctx, reservationIntegrationRequest(t, c, f, q.RideID))
	if e != nil {
		t.Fatal(e)
	}
	state, e := s.Get(ctx, q.RideID)
	if e != nil || state.Reservation == nil || state.Reservation.ReservationID != r.ReservationID {
		t.Fatal("orphan not recoverable", e)
	}
	if ok, e := s.AttachOffer(ctx, q.RideID, *state.Reservation); e != nil || !ok {
		t.Fatal(e)
	}
}
