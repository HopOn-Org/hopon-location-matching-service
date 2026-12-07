package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/domain"
)

func reservationIntegrationUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func reservationIntegrationClient(t *testing.T) *goredis.Client {
	t.Helper()
	addr := os.Getenv("HOPON_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set HOPON_TEST_REDIS_ADDR to dedicated local Redis on port 6399")
	}
	if addr != "127.0.0.1:6399" && addr != "localhost:6399" {
		t.Fatal("reservation tests require dedicated local Redis on port 6399")
	}
	c := goredis.NewClient(&goredis.Options{Addr: addr, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second})
	t.Cleanup(func() { c.Close() })
	if err := c.Ping(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	return c
}

type reservationIntegrationFixture struct {
	DriverID, VehicleID           string
	Cell                          domain.Cell
	StateKey, DriverKey, IndexKey string
}

func reservationIntegrationSeed(t *testing.T, c *goredis.Client) reservationIntegrationFixture {
	t.Helper()
	id, vehicle := reservationIntegrationUUID(t), reservationIntegrationUUID(t)
	var cellBytes [8]byte
	if _, err := rand.Read(cellBytes[:]); err != nil {
		t.Fatal(err)
	}
	cell := domain.Cell{ID: hex.EncodeToString(cellBytes[:])[:15], Resolution: 9}
	f := reservationIntegrationFixture{DriverID: id, VehicleID: vehicle, Cell: cell, StateKey: reservationStateKey(id), DriverKey: reservationDriverKey(id), IndexKey: cellIndexKey(cell)}
	ctx := context.Background()
	now := time.Now().Add(-time.Second).UnixMilli()
	if err := c.HSet(ctx, f.StateKey, map[string]any{"lat": "6.9271", "lng": "79.8612", "h3_cell": cell.ID, "h3_resolution": "9", "updated_at": now, "recorded_at": now, "status_event_at": now, "vehicle_id": vehicle, "vehicle_type": "MINI", "matching_eligible": "true", "availability": "AVAILABLE"}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.PExpire(ctx, f.StateKey, 60*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.ZAdd(ctx, f.IndexKey, goredis.Z{Score: float64(now), Member: id}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.PExpire(ctx, f.IndexKey, 60*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Del(context.Background(), f.StateKey, f.DriverKey, f.IndexKey)
		c.ZRem(context.Background(), reservationDeadlineIndexKey, f.DriverID)
	})
	return f
}

func reservationIntegrationRequest(t *testing.T, c *goredis.Client, f reservationIntegrationFixture, ride string) domain.ReserveDriverRequest {
	t.Helper()
	if ride == "" {
		ride = reservationIntegrationUUID(t)
	}
	t.Cleanup(func() { c.Del(context.Background(), reservationRideKey(ride)) })
	return domain.ReserveDriverRequest{RideID: ride, DriverID: f.DriverID, VehicleID: f.VehicleID, VehicleType: "MINI", LeaseTTL: 20 * time.Second, MaxGPSAge: 30 * time.Second}
}

func TestReservationRepositoryConcurrentSameDriver(t *testing.T) {
	c := reservationIntegrationClient(t)
	ctx := context.Background()
	f := reservationIntegrationSeed(t, c)
	repo := NewReservationRepository(c)
	statusAt := c.HGet(ctx, f.StateKey, "status_event_at").Val()
	type outcome struct {
		req    domain.ReserveDriverRequest
		result domain.DriverReservation
		err    error
	}
	out := make(chan outcome, 20)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		req := reservationIntegrationRequest(t, c, f, "")
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := repo.TryReserve(ctx, req)
			out <- outcome{req, result, err}
		}()
	}
	close(start)
	wg.Wait()
	close(out)
	wins := 0
	var winner outcome
	for item := range out {
		if item.err == nil {
			wins++
			winner = item
		} else if !errors.Is(item.err, domain.ErrReservationDriverLocked) && !errors.Is(item.err, domain.ErrReservationDriverUnavailable) {
			t.Fatal(item.err)
		}
	}
	if wins != 1 {
		t.Fatalf("got %d winners", wins)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" || c.HGet(ctx, f.StateKey, "status_event_at").Val() != statusAt {
		t.Fatal("invalid reserved state or changed event timestamp")
	}
	if err := c.ZScore(ctx, f.IndexKey, f.DriverID).Err(); !errors.Is(err, goredis.Nil) {
		t.Fatal("reserved driver remains indexed")
	}
	for _, key := range []string{f.DriverKey, reservationRideKey(winner.req.RideID)} {
		ttl, err := c.PTTL(ctx, key).Result()
		if err != nil || ttl <= 0 || ttl > winner.req.LeaseTTL {
			t.Fatalf("invalid TTL: %s %v %v", key, ttl, err)
		}
		if c.HGet(ctx, key, "reservation_id").Val() != winner.result.ReservationID {
			t.Fatal("ownership tokens disagree")
		}
	}
	if c.PTTL(ctx, f.StateKey).Val() < 79*time.Second {
		t.Fatal("state TTL not extended")
	}
	replayed, err := repo.TryReserve(ctx, winner.req)
	if err != nil || !replayed.Reused || replayed.ReservationID != winner.result.ReservationID || !replayed.ExpiresAt.Equal(winner.result.ExpiresAt) {
		t.Fatalf("idempotent replay: %+v %v", replayed, err)
	}
}

func TestReservationRepositoryConcurrentSameRide(t *testing.T) {
	c := reservationIntegrationClient(t)
	repo := NewReservationRepository(c)
	ctx := context.Background()
	ride := reservationIntegrationUUID(t)
	fixtures := []reservationIntegrationFixture{reservationIntegrationSeed(t, c), reservationIntegrationSeed(t, c)}
	requests := []domain.ReserveDriverRequest{reservationIntegrationRequest(t, c, fixtures[0], ride), reservationIntegrationRequest(t, c, fixtures[1], ride)}
	start := make(chan struct{})
	out := make(chan error, 2)
	for _, req := range requests {
		go func() { <-start; _, err := repo.TryReserve(ctx, req); out <- err }()
	}
	close(start)
	wins := 0
	for range requests {
		err := <-out
		if err == nil {
			wins++
		} else if !errors.Is(err, domain.ErrReservationRideLocked) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("got %d winners", wins)
	}
	reserved := c.HGet(ctx, reservationRideKey(ride), "driver_id").Val()
	for _, f := range fixtures {
		if f.DriverID != reserved {
			if c.HGet(ctx, f.StateKey, "availability").Val() != "AVAILABLE" || c.Exists(ctx, f.DriverKey).Val() != 0 || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != nil {
				t.Fatal("losing driver mutated")
			}
		}
	}
}

func TestReservationRepositoryRejectsInvalidState(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(context.Context, *goredis.Client, reservationIntegrationFixture)
		want   error
	}{
		{"ineligible", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "matching_eligible", "false")
		}, domain.ErrReservationCandidateChanged},
		{"missing eligibility", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HDel(ctx, f.StateKey, "matching_eligible")
		}, domain.ErrReservationCandidateChanged},
		{"numeric eligibility", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "matching_eligible", "1")
		}, domain.ErrReservationCandidateChanged},
		{"busy", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "availability", "BUSY")
		}, domain.ErrReservationDriverUnavailable},
		{"vehicle", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "vehicle_id", reservationIntegrationUUID(t))
		}, domain.ErrReservationCandidateChanged},
		{"category", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "vehicle_type", "TUK")
		}, domain.ErrReservationCandidateChanged},
		{"stale GPS", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "updated_at", time.Now().Add(-time.Minute).UnixMilli())
		}, domain.ErrReservationStaleLocation},
		{"future GPS", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "updated_at", time.Now().Add(time.Minute).UnixMilli())
		}, domain.ErrReservationStaleLocation},
		{"bad coordinates", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.StateKey, "lat", "nan")
		}, domain.ErrReservationStaleLocation},
		{"missing index", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.ZRem(ctx, f.IndexKey, f.DriverID)
		}, domain.ErrReservationNotIndexed},
		{"stale index", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.ZAdd(ctx, f.IndexKey, goredis.Z{Score: float64(time.Now().Add(-time.Minute).UnixMilli()), Member: f.DriverID})
		}, domain.ErrReservationNotIndexed},
		{"orphan lease", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.HSet(ctx, f.DriverKey, "reservation_id", "corrupt")
		}, domain.ErrReservationInconsistent},
		{"wrong index type", func(ctx context.Context, c *goredis.Client, f reservationIntegrationFixture) {
			c.Del(ctx, f.IndexKey)
			c.Set(ctx, f.IndexKey, "corrupt", time.Minute)
		}, domain.ErrReservationInconsistent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := reservationIntegrationClient(t)
			ctx := context.Background()
			f := reservationIntegrationSeed(t, c)
			req := reservationIntegrationRequest(t, c, f, "")
			tc.mutate(ctx, c, f)
			before := c.HGetAll(ctx, f.StateKey).Val()
			_, err := NewReservationRepository(c).TryReserve(ctx, req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if c.Exists(ctx, reservationRideKey(req.RideID)).Val() != 0 || c.HGet(ctx, f.StateKey, "availability").Val() != before["availability"] {
				t.Fatal("rejection wrote state")
			}
		})
	}
}

func TestReservationRepositoryCellChanged(t *testing.T) {
	c := reservationIntegrationClient(t)
	ctx := context.Background()
	f := reservationIntegrationSeed(t, c)
	req := reservationIntegrationRequest(t, c, f, "")
	if err := c.HSet(ctx, f.StateKey, "h3_cell", "abcdef123456789").Err(); err != nil {
		t.Fatal(err)
	}
	// Simulate movement between the adapter's pre-read and Lua execution.
	reply, err := reserveDriverScript.Run(ctx, c, []string{f.StateKey, f.DriverKey, reservationRideKey(req.RideID), f.IndexKey, reservationDeadlineIndexKey, rideConfirmationKey(req.RideID)}, f.DriverID, req.RideID, f.VehicleID, "MINI", "0123456789abcdef0123456789abcdef", 20000, 30000, f.Cell.ID, 9, 5000, 80000).Result()
	if err != nil {
		t.Fatal(err)
	}
	code, _, _, err := decodeReservationResult(reply)
	if err != nil || code != reservationCellChanged || c.Exists(ctx, f.DriverKey, reservationRideKey(req.RideID)).Val() != 0 || c.HGet(ctx, f.StateKey, "availability").Val() != "AVAILABLE" {
		t.Fatalf("%v %v", reply, err)
	}
}

func TestReservationRepositoryExpiryAndMQTTGuards(t *testing.T) {
	c := reservationIntegrationClient(t)
	ctx := context.Background()
	f := reservationIntegrationSeed(t, c)
	req := reservationIntegrationRequest(t, c, f, "")
	req.LeaseTTL = 200 * time.Millisecond
	if _, err := NewReservationRepository(c).TryReserve(ctx, req); err != nil {
		t.Fatal(err)
	}
	states := NewDriverStateRepository(c, time.Minute, 30*time.Second)
	vehicle := domain.Vehicle{VehicleID: f.VehicleID, VehicleType: "MINI", MatchingEligible: true}
	now := time.Now()
	err := states.Save(ctx, domain.DriverLocation{DriverID: f.DriverID, Vehicle: vehicle, Point: domain.GeoPoint{Latitude: 6.9272, Longitude: 79.8612}, Cell: f.Cell, RecordedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" || c.ZScore(ctx, f.IndexKey, f.DriverID).Err() != goredis.Nil {
		t.Fatal("GPS update made reserved driver available")
	}
	if err := states.SetAvailability(ctx, f.DriverID, domain.DriverAvailable, now.Add(time.Millisecond), vehicle); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for c.Exists(ctx, f.DriverKey, reservationRideKey(req.RideID)).Val() > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.Exists(ctx, f.DriverKey, reservationRideKey(req.RideID)).Val() != 0 || c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
		t.Fatal("expired lease changed availability or failed to expire")
	}
	if _, err := NewReservationRepository(c).TryReserve(ctx, req); !errors.Is(err, domain.ErrReservationDriverUnavailable) {
		t.Fatal(err)
	}
}

func TestReservationRepositoryMalformedReply(t *testing.T) {
	for _, reply := range []any{nil, "bad", []any{int64(0)}, []any{"0", "token", "1"}, []any{int64(0), "token", "bad"}} {
		if _, _, _, err := decodeReservationResult(reply); !errors.Is(err, domain.ErrReservationInconsistent) {
			t.Fatalf("accepted %v", reply)
		}
	}
	code, token, expiry, err := decodeReservationResult([]any{int64(1), "token", strconv.FormatInt(1234, 10)})
	if err != nil || code != 1 || token != "token" || expiry != 1234 {
		t.Fatal(err)
	}
}

func TestReservationRepositoryValidatesDirectCall(t *testing.T) {
	// No server is needed: invalid input must be rejected before Redis I/O.
	c := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"})
	defer c.Close()
	for _, req := range []domain.ReserveDriverRequest{{}, {RideID: "123", DriverID: "456", VehicleID: "789", VehicleType: "MINI", LeaseTTL: time.Second, MaxGPSAge: time.Second}} {
		if _, err := NewReservationRepository(c).TryReserve(context.Background(), req); !errors.Is(err, domain.ErrReservationInvalidInput) {
			t.Fatal(err)
		}
	}
}

func TestReservationRepositoryConcurrentIdempotentRetries(t *testing.T) {
	c := reservationIntegrationClient(t)
	ctx := context.Background()
	f := reservationIntegrationSeed(t, c)
	req := reservationIntegrationRequest(t, c, f, "")
	repo := NewReservationRepository(c)
	type outcome struct {
		result domain.DriverReservation
		err    error
	}
	start := make(chan struct{})
	out := make(chan outcome, 20)
	for i := 0; i < 20; i++ {
		go func() { <-start; result, err := repo.TryReserve(ctx, req); out <- outcome{result, err} }()
	}
	close(start)
	created := 0
	var first domain.DriverReservation
	for i := 0; i < 20; i++ {
		item := <-out
		if item.err != nil {
			t.Fatal(item.err)
		}
		if !item.result.Reused {
			created++
		}
		if i == 0 {
			first = item.result
		}
		if first.ReservationID != item.result.ReservationID || !first.ExpiresAt.Equal(item.result.ExpiresAt) {
			t.Fatal("retry changed ownership or extended expiry")
		}
	}
	if created != 1 {
		t.Fatalf("created %d leases", created)
	}
}

func TestReservationRepositoryRejectsInconsistentReplay(t *testing.T) {
	for _, corruption := range []string{"missing ride lease", "token mismatch", "revoked eligibility", "vehicle changed", "persistent lease"} {
		t.Run(corruption, func(t *testing.T) {
			c := reservationIntegrationClient(t)
			ctx := context.Background()
			f := reservationIntegrationSeed(t, c)
			req := reservationIntegrationRequest(t, c, f, "")
			repo := NewReservationRepository(c)
			original, err := repo.TryReserve(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			switch corruption {
			case "missing ride lease":
				err = c.Del(ctx, reservationRideKey(req.RideID)).Err()
			case "token mismatch":
				err = c.HSet(ctx, reservationRideKey(req.RideID), "reservation_id", "wrong").Err()
			case "revoked eligibility":
				err = c.HSet(ctx, f.StateKey, "matching_eligible", "false").Err()
			case "vehicle changed":
				err = c.HSet(ctx, f.StateKey, "vehicle_id", reservationIntegrationUUID(t)).Err()
			case "persistent lease":
				err = c.Persist(ctx, f.DriverKey).Err()
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repo.TryReserve(ctx, req); !errors.Is(err, domain.ErrReservationInconsistent) {
				t.Fatal(err)
			}
			if c.HGet(ctx, f.DriverKey, "reservation_id").Val() != original.ReservationID || c.HGet(ctx, f.StateKey, "availability").Val() != "RESERVED" {
				t.Fatal("corrupt replay mutated driver lease")
			}
		})
	}
}
