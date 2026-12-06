package redis

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/domain"
)

func lifecycleLeaseFixture(t *testing.T, ttl time.Duration) (*goredis.Client, *ReservationRepository, reservationIntegrationFixture, domain.DriverReservation) {
	t.Helper()
	c := reservationIntegrationClient(t)
	f := reservationIntegrationSeed(t, c)
	req := reservationIntegrationRequest(t, c, f, "")
	req.LeaseTTL = ttl
	repo := NewReservationRepository(c)
	lease, err := repo.TryReserve(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return c, repo, f, lease
}
func lifecycleTestFixture(t *testing.T) (*goredis.Client, *ReservationRepository, reservationIntegrationFixture, domain.DriverReservation) {
	t.Helper()
	return lifecycleLeaseFixture(t, 20*time.Second)
}
func lifecycleReleaseRequest(r domain.DriverReservation) domain.ReleaseReservationRequest {
	return domain.ReleaseReservationRequest{RideID: r.RideID, DriverID: r.DriverID, ReservationID: r.ReservationID, MaxGPSAge: 30 * time.Second}
}
func lifecycleMakeDue(t *testing.T, c *goredis.Client, f reservationIntegrationFixture, r domain.DriverReservation) {
	t.Helper()
	ctx := context.Background()
	now, err := c.Time(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	expiry := now.Add(-time.Second).UnixMilli()
	p := c.TxPipeline()
	p.Del(ctx, f.DriverKey, reservationRideKey(r.RideID))
	p.HSet(ctx, f.StateKey, "reservation_expires_at_ms", expiry)
	p.ZAdd(ctx, reservationDeadlineIndexKey, goredis.Z{Score: float64(expiry), Member: f.DriverID})
	if _, err := p.Exec(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReservationLifecycleReleaseAndOwnership(t *testing.T) {
	c, repo, f, first := lifecycleTestFixture(t)
	ctx := context.Background()
	bad := lifecycleReleaseRequest(first)
	bad.ReservationID = "ffffffffffffffffffffffffffffffff"
	if _, err := repo.Release(ctx, bad); !errors.Is(err, domain.ErrReservationNotOwner) {
		t.Fatal(err)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
		t.Fatal("wrong owner mutated state")
	}
	got, err := repo.Release(ctx, lifecycleReleaseRequest(first))
	if err != nil || !got.Released || got.Availability != domain.DriverAvailable {
		t.Fatalf("%+v %v", got, err)
	}
	if c.Exists(ctx, f.DriverKey, reservationRideKey(first.RideID)).Val() != 0 || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != nil || c.ZScore(ctx, reservationDeadlineIndexKey, f.DriverID).Err() != goredis.Nil || c.HExists(ctx, f.StateKey, "reservation_id").Val() {
		t.Fatal("release failed to restore index or clean ownership")
	}
	req := reservationIntegrationRequest(t, c, f, "")
	second, err := repo.TryReserve(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.ReservationID == first.ReservationID {
		t.Fatal("token reused across reservations")
	}
	if _, err := repo.Release(ctx, lifecycleReleaseRequest(first)); !errors.Is(err, domain.ErrReservationNotOwner) {
		t.Fatal(err)
	}
	if c.HGet(ctx, f.DriverKey, "ride_id").Val() != second.RideID || c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
		t.Fatal("old release affected new reservation")
	}
}

func TestReservationLifecycleRecoveryAfterLeaseTTL(t *testing.T) {
	c, repo, f, r := lifecycleLeaseFixture(t, 150*time.Millisecond)
	ctx := context.Background()
	deadline := time.Now().Add(3 * time.Second)
	for c.Exists(ctx, f.DriverKey, reservationRideKey(r.RideID)).Val() > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.Exists(ctx, f.DriverKey, reservationRideKey(r.RideID)).Val() != 0 || c.HGet(ctx, f.StateKey, "reservation_id").Val() != r.ReservationID {
		t.Fatal("lease TTL or durable metadata incorrect")
	}
	stats, err := repo.RecoverExpired(ctx, 100, 30000)
	if err != nil || stats.Released != 1 {
		t.Fatalf("%+v %v", stats, err)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "AVAILABLE" || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != nil {
		t.Fatal("driver not restored")
	}
	stats, err = repo.RecoverExpired(ctx, 100, 30000)
	if err != nil || stats.Checked != 0 {
		t.Fatalf("repeated recovery: %+v %v", stats, err)
	}
}

func TestReservationLifecycleOfflineIntentAndVehicleGates(t *testing.T) {
	c, repo, f, r := lifecycleTestFixture(t)
	ctx := context.Background()
	states := NewDriverStateRepository(c, time.Minute, 30*time.Second)
	vehicle := domain.Vehicle{VehicleID: f.VehicleID, VehicleType: "MINI", MatchingEligible: true}
	event := time.Now()
	if err := states.SetAvailability(ctx, f.DriverID, domain.DriverOffline, event, vehicle); err != nil {
		t.Fatal(err)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" || c.HGet(ctx, f.StateKey, "availability_intent").Val() != "OFFLINE" {
		t.Fatal("intent overwrote status or was lost")
	}
	if c.PTTL(ctx, f.StateKey).Val() < 70*time.Second {
		t.Fatal("intent shortened protected TTL")
	}
	wrong := vehicle
	wrong.VehicleID = reservationIntegrationUUID(t)
	if err := states.SetAvailability(ctx, f.DriverID, domain.DriverAvailable, event.Add(time.Millisecond), wrong); !errors.Is(err, domain.ErrStaleEvent) {
		t.Fatalf("vehicle gate bypassed: %v", err)
	}
	if err := states.SetAvailability(ctx, f.DriverID, domain.DriverAvailable, event.Add(-time.Millisecond), vehicle); !errors.Is(err, domain.ErrStaleEvent) {
		t.Fatal("old intent accepted")
	}
	// A later GPS update must not undo the driver's OFFLINE intent or shorten TTL.
	now := event.Add(2 * time.Millisecond)
	if err := states.Save(ctx, domain.DriverLocation{DriverID: f.DriverID, Vehicle: vehicle, Point: domain.GeoPoint{Latitude: 6.9272, Longitude: 79.8612}, Cell: f.Cell, RecordedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Release(ctx, lifecycleReleaseRequest(r))
	if err != nil || got.Availability != domain.DriverOffline {
		t.Fatalf("%+v %v", got, err)
	}
	if c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != goredis.Nil {
		t.Fatal("offline driver indexed")
	}
}

func TestReservationLifecycleFailClosedRestore(t *testing.T) {
	for _, tc := range []struct{ name, key, value string }{
		{"stale GPS", "updated_at", strconv.FormatInt(time.Now().Add(-time.Minute).UnixMilli(), 10)},
		{"future GPS", "updated_at", strconv.FormatInt(time.Now().Add(time.Minute).UnixMilli(), 10)},
		{"bad GPS", "updated_at", "not-a-number"},
		{"revoked eligibility", "matching_eligible", "false"},
		{"nonboolean eligibility", "matching_eligible", "1"},
		{"bad latitude", "lat", "nan"},
		{"bad vehicle", "vehicle_id", "123"},
		{"bad category", "vehicle_type", ""},
		{"unknown intent", "availability_intent", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, repo, f, r := lifecycleTestFixture(t)
			ctx := context.Background()
			if err := c.HSet(ctx, f.StateKey, tc.key, tc.value).Err(); err != nil {
				t.Fatal(err)
			}
			got, err := repo.Release(ctx, lifecycleReleaseRequest(r))
			if err != nil || !got.Released || got.Availability != domain.DriverOffline || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != goredis.Nil {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
}

func TestReservationLifecycleBusyAndOrphans(t *testing.T) {
	t.Run("BUSY", func(t *testing.T) {
		c, repo, f, r := lifecycleTestFixture(t)
		ctx := context.Background()
		c.HSet(ctx, f.StateKey, "availability", "BUSY")
		if _, err := repo.Release(ctx, lifecycleReleaseRequest(r)); !errors.Is(err, domain.ErrReservationNotOwner) {
			t.Fatal(err)
		}
		lifecycleMakeDue(t, c, f, r)
		stats, err := repo.RecoverExpired(ctx, 100, 30000)
		if err != nil || stats.Released != 1 || c.HGet(ctx, f.StateKey, "availability").Val() != "BUSY" || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != goredis.Nil {
			t.Fatalf("%+v %v", stats, err)
		}
	})
	t.Run("missing state", func(t *testing.T) {
		c, repo, f, r := lifecycleTestFixture(t)
		ctx := context.Background()
		lifecycleMakeDue(t, c, f, r)
		c.Del(ctx, f.StateKey)
		stats, err := repo.RecoverExpired(ctx, 100, 30000)
		if err != nil || stats.Orphaned != 1 || c.Exists(ctx, f.StateKey).Val() != 0 {
			t.Fatalf("%+v %v", stats, err)
		}
		if _, err := repo.Release(ctx, lifecycleReleaseRequest(r)); !errors.Is(err, domain.ErrReservationNotFound) {
			t.Fatal(err)
		}
	})
	t.Run("legacy reserved without metadata", func(t *testing.T) {
		c, repo, f, r := lifecycleTestFixture(t)
		ctx := context.Background()
		lifecycleMakeDue(t, c, f, r)
		c.HDel(ctx, f.StateKey, "reserved_ride_id", "reservation_id", "reservation_expires_at_ms")
		_, err := repo.RecoverExpired(ctx, 100, 30000)
		if !errors.Is(err, domain.ErrReservationInconsistent) || c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
			t.Fatal("legacy state was unlocked")
		}
	})
	t.Run("malformed state is not missing state", func(t *testing.T) {
		c, repo, f, r := lifecycleTestFixture(t)
		ctx := context.Background()
		lifecycleMakeDue(t, c, f, r)
		c.HDel(ctx, f.StateKey, "h3_cell", "h3_resolution")
		if _, err := repo.RecoverExpired(ctx, 100, 30000); !errors.Is(err, domain.ErrReservationInconsistent) {
			t.Fatal(err)
		}
		if c.ZScore(ctx, reservationDeadlineIndexKey, f.DriverID).Err() != nil {
			t.Fatal("discarded malformed state deadline")
		}
	})
}

func TestReservationLifecycleConcurrentRecovery(t *testing.T) {
	c, repo, f, r := lifecycleTestFixture(t)
	lifecycleMakeDue(t, c, f, r)
	ctx := context.Background()
	type outcome struct {
		stats domain.ReservationRecoveryStats
		err   error
	}
	out := make(chan outcome, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stats, err := repo.RecoverExpired(ctx, 100, 30000)
			out <- outcome{stats, err}
		}()
	}
	wg.Wait()
	close(out)
	released := 0
	for item := range out {
		if item.err != nil {
			t.Fatal(item.err)
		}
		released += item.stats.Released
	}
	if released != 1 || c.HGet(ctx, f.StateKey, "availability").Val() != "AVAILABLE" || c.ZScore(ctx, reservationDeadlineIndexKey, f.DriverID).Err() != goredis.Nil {
		t.Fatalf("released %d times", released)
	}
}

func TestReservationLifecycleMovementAndCorruptLease(t *testing.T) {
	c, repo, f, r := lifecycleTestFixture(t)
	ctx := context.Background()
	newCell := domain.Cell{ID: "abcdef123456789", Resolution: 9}
	newIndex := cellIndexKey(newCell)
	t.Cleanup(func() { c.ZRem(context.Background(), newIndex, f.DriverID) })
	c.HSet(ctx, f.StateKey, "h3_cell", newCell.ID)
	code, err := finalizeReservationScript.Run(ctx, c, []string{f.StateKey, f.DriverKey, reservationRideKey(r.RideID), f.IndexKey, reservationDeadlineIndexKey}, "release", f.DriverID, r.RideID, r.ReservationID, f.Cell.ID, 9, 30000, 5000, 60000).Int64()
	if err != nil || code != lifecycleCellChanged || c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
		t.Fatalf("%d %v", code, err)
	}
	c.HDel(ctx, reservationRideKey(r.RideID), "reservation_id")
	if _, err := repo.Release(ctx, lifecycleReleaseRequest(r)); !errors.Is(err, domain.ErrReservationInconsistent) {
		t.Fatal(err)
	}
	c.HSet(ctx, reservationRideKey(r.RideID), "reservation_id", r.ReservationID)
	if _, err := repo.Release(ctx, lifecycleReleaseRequest(r)); err != nil {
		t.Fatal(err)
	}
	if c.ZScore(ctx, newIndex, f.DriverID).Err() != nil || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != goredis.Nil {
		t.Fatal("release restored old H3 membership")
	}
}

func TestReservationLifecycleBoundedRecoveryAndValidation(t *testing.T) {
	c, repo, f, r := lifecycleTestFixture(t)
	ctx := context.Background()
	stats, err := repo.RecoverExpired(ctx, 1, 30000)
	if err != nil || stats.Checked != 0 {
		t.Fatalf("live lease recovered: %+v %v", stats, err)
	}
	lifecycleMakeDue(t, c, f, r)
	f2 := reservationIntegrationSeed(t, c)
	req2 := reservationIntegrationRequest(t, c, f2, "")
	r2, err := repo.TryReserve(ctx, req2)
	if err != nil {
		t.Fatal(err)
	}
	lifecycleMakeDue(t, c, f2, r2)
	stats, err = repo.RecoverExpired(ctx, 1, 30000)
	if err != nil || stats.Checked != 1 || stats.Released != 1 {
		t.Fatalf("batch exceeded: %+v %v", stats, err)
	}
	stats, err = repo.RecoverExpired(ctx, 1, 30000)
	if err != nil || stats.Checked != 1 || stats.Released != 1 {
		t.Fatalf("second batch: %+v %v", stats, err)
	}
	if _, err := repo.RecoverExpired(ctx, 1, math.MaxInt64); !errors.Is(err, domain.ErrReservationInvalidInput) {
		t.Fatal("duration overflow accepted")
	}
	if _, err := repo.Release(ctx, domain.ReleaseReservationRequest{}); !errors.Is(err, domain.ErrReservationInvalidInput) {
		t.Fatal(err)
	}
}

func TestReservationLifecycleReleaseRacesRecovery(t *testing.T) {
	c, repo, f, r := lifecycleTestFixture(t)
	lifecycleMakeDue(t, c, f, r)
	ctx := context.Background()
	start := make(chan struct{})
	type outcome struct {
		count int
		err   error
	}
	out := make(chan outcome, 2)
	go func() {
		<-start
		result, err := repo.Release(ctx, lifecycleReleaseRequest(r))
		count := 0
		if result.Released {
			count = 1
		}
		if errors.Is(err, domain.ErrReservationNotOwner) {
			err = nil
		}
		out <- outcome{count, err}
	}()
	go func() {
		<-start
		stats, err := repo.RecoverExpired(ctx, 100, 30000)
		out <- outcome{stats.Released, err}
	}()
	close(start)
	released := 0
	for i := 0; i < 2; i++ {
		result := <-out
		if result.err != nil {
			t.Fatal(result.err)
		}
		released += result.count
	}
	if released != 1 || c.HGet(ctx, f.StateKey, "availability").Val() != "AVAILABLE" {
		t.Fatalf("released %d times", released)
	}
}

func TestReservationLifecycleRejectsMismatchedDeadline(t *testing.T) {
	c, repo, f, _ := lifecycleTestFixture(t)
	ctx := context.Background()
	now, err := c.Time(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ZAdd(ctx, reservationDeadlineIndexKey, goredis.Z{Score: float64(now.Add(-time.Second).UnixMilli()), Member: f.DriverID}).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RecoverExpired(ctx, 100, 30000); !errors.Is(err, domain.ErrReservationInconsistent) {
		t.Fatal(err)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" || c.Exists(ctx, f.DriverKey).Val() != 1 {
		t.Fatal("mismatched deadline unlocked active lease")
	}
}
