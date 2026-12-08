package scheduler

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	httpadapter "hopon-location-matching-service/internal/adapters/inbound/http"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

func workerUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		t.Fatal(e)
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type workerRide struct {
	mu              sync.Mutex
	status          string
	driver, vehicle string
	noDriver        int
}

func (r *workerRide) GetRideState(context.Context, string) (ports.DispatchRideState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ports.DispatchRideState{Status: r.status, DriverID: r.driver, VehicleID: r.vehicle}, nil
}
func (r *workerRide) MarkNoDriver(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status != "SEARCHING" && r.status != "NO_DRIVER_FOUND" {
		return fmt.Errorf("ride inactive")
	}
	if r.status == "SEARCHING" {
		r.noDriver++
	}
	r.status = "NO_DRIVER_FOUND"
	return nil
}
func (r *workerRide) AssignDriver(_ context.Context, _, driver, vehicle string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = "DRIVER_ASSIGNED"
	r.driver = driver
	r.vehicle = vehicle
	return nil
}

type workerFinder struct{ candidates []domain.MatchingCandidate }

func (f workerFinder) Execute(context.Context, usecase.FindMatchingDriversInput) (usecase.FindMatchingDriversResult, error) {
	return usecase.FindMatchingDriversResult{Candidates: append([]domain.MatchingCandidate(nil), f.candidates...)}, nil
}

type workerETA struct{}

func (workerETA) Execute(_ context.Context, _ domain.GeoPoint, c []domain.MatchingCandidate) ([]domain.MatchingCandidate, error) {
	for i := range c {
		n := int64(120 + i)
		c[i].PickupETASeconds = &n
		c[i].PickupRoadDistanceMeters = &n
	}
	return c, nil
}
func workerRedis(t *testing.T) *goredis.Client {
	t.Helper()
	if os.Getenv("HOPON_TEST_REDIS_ADDR") == "" {
		t.Skip("requires dedicated Redis on 127.0.0.1:6399")
	}
	if os.Getenv("HOPON_TEST_REDIS_ADDR") != "127.0.0.1:6399" {
		t.Fatal("unsafe Redis address")
	}
	c := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:6399", DB: 14})
	if e := c.Ping(context.Background()).Err(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func workerSetup(t *testing.T, drivers int) (*goredis.Client, *DispatchWorker, *usecase.DriverOffers, *workerRide, domain.MatchDispatchRequest) {
	t.Helper()
	c := workerRedis(t)
	ctx := context.Background()
	q := domain.MatchDispatchRequest{RideID: workerUUID(t), Pickup: domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}, VehicleType: "MINI"}
	s := redisadapter.NewRedisDispatchRepository(c)
	r := &workerRide{status: "SEARCHING"}
	repo := redisadapter.NewReservationRepository(c)
	offerRepo := redisadapter.NewRideOfferRepository(c)
	offers := usecase.NewDriverOffers(offerRepo, repo, r, 30*time.Second)
	f := workerFinder{}
	for i := 0; i < drivers; i++ {
		id, vehicle := workerUUID(t), workerUUID(t)
		cell := domain.Cell{ID: "abcdef123456789", Resolution: 9}
		state := "driver:" + id + ":state"
		index := "h3:9:" + cell.ID + ":available"
		now := time.Now().Add(-time.Second)
		if e := redisadapter.NewDriverStateRepository(c, time.Minute, 30*time.Second).Save(ctx, domain.DriverLocation{DriverID: id, Vehicle: domain.Vehicle{VehicleID: vehicle, VehicleType: "MINI", MatchingEligible: true}, Point: q.Pickup, Cell: cell, RecordedAt: now, UpdatedAt: now}); e != nil {
			t.Fatal(e)
		}
		f.candidates = append(f.candidates, domain.MatchingCandidate{DriverID: id, VehicleID: vehicle, VehicleType: "MINI", Point: q.Pickup, DistanceMeters: float64(i + 1)})
		t.Cleanup(func() {
			c.Del(ctx, state, "driver:"+id+":reservation", "driver:"+id+":offer")
			c.ZRem(ctx, index, id)
			c.ZRem(ctx, "hopon:reservations:deadlines", id)
		})
	}
	u := usecase.NewDispatchRides(s, r, f, workerETA{}, usecase.NewRankMatchingDrivers(), usecase.NewReserveDriver(repo, 2*time.Second, 30*time.Second), offers, repo, offerRepo)
	u.SearchWindow = 5 * time.Second
	u.RetryDelay = 20 * time.Millisecond
	w := NewDispatchWorker(c, s, u, slog.New(slog.NewTextHandler(io.Discard, nil)), workerUUID(t))
	t.Cleanup(func() {
		c.Del(ctx, "hopon:dispatch:"+q.RideID+":state", "hopon:dispatch:"+q.RideID+":tried", "hopon:dispatch:"+q.RideID+":lock", "ride:"+q.RideID+":reservation", "ride:"+q.RideID+":confirmation")
		c.ZRem(ctx, "hopon:dispatch:due", q.RideID)
		c.ZRem(ctx, "hopon:assignments:pending", q.RideID)
	})
	return c, w, offers, r, q
}
func runTestWorker(t *testing.T, w *DispatchWorker) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case e := <-done:
			if e != nil {
				t.Error(e)
			}
		case <-time.After(5 * time.Second):
			t.Error("worker did not stop")
		}
	})
	return cancel
}
func waitDispatch(t *testing.T, w *DispatchWorker, id string, predicate func(domain.DispatchState) bool) domain.DispatchState {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	var state domain.DispatchState
	for time.Now().Before(deadline) {
		state, _ = w.Store.Get(context.Background(), id)
		if predicate(state) {
			return state
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("dispatch did not converge: %+v", state)
	return state
}
func TestDispatchWorkerHTTPStreamNoDriver(t *testing.T) {
	c, w, _, rides, q := workerSetup(t, 0)
	w.Dispatch.SearchWindow = 50 * time.Millisecond
	h := &httpadapter.DispatchHandler{Dispatch: w.Dispatch}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/matches", h.Start)
	server := httptest.NewServer(mux)
	defer server.Close()
	runTestWorker(t, w)
	body, _ := json.Marshal(q)
	for i := 0; i < 2; i++ {
		resp, e := http.Post(server.URL+"/internal/v1/matches", "application/json", bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		resp.Body.Close()
		if resp.StatusCode != 202 {
			t.Fatal(resp.StatusCode)
		}
	}
	waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool { return s.Finished && s.Status == domain.DispatchNoDriver })
	rides.mu.Lock()
	calls := rides.noDriver
	rides.mu.Unlock()
	if calls != 1 {
		t.Fatal("duplicate callback", calls)
	}
	// Leave another durable event to exercise duplicate delivery on the next worker.
	if e := c.XAdd(context.Background(), &goredis.XAddArgs{Stream: dispatchWorkerStream, Values: map[string]any{"ride_id": q.RideID}}).Err(); e != nil {
		t.Fatal(e)
	}
}
func TestDispatchWorkerRejectNextDriverAcceptAndCancel(t *testing.T) {
	_, w, offers, rides, q := workerSetup(t, 2)
	ctx := context.Background()
	if _, e := w.Dispatch.Request(ctx, q); e != nil {
		t.Fatal(e)
	}
	runTestWorker(t, w)
	first := waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool { return s.Status == domain.DispatchOffered })
	o, e := offers.Current(ctx, first.DriverID)
	if e != nil || o == nil {
		t.Fatal(e)
	}
	if e = offers.Decide(ctx, first.DriverID, q.RideID, o.OfferID, false); e != nil {
		t.Fatal(e)
	}
	w.Store.Wake(ctx, q.RideID)
	second := waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool {
		return s.Status == domain.DispatchOffered && s.DriverID != first.DriverID
	})
	o, e = offers.Current(ctx, second.DriverID)
	if e != nil || o == nil {
		t.Fatal(e)
	}
	if e = offers.Decide(ctx, second.DriverID, q.RideID, o.OfferID, true); e != nil {
		t.Fatal(e)
	}
	w.Store.Wake(ctx, q.RideID)
	waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool { return s.Status == domain.DispatchAssigned })
	rides.mu.Lock()
	rides.status = "CANCELLED"
	rides.mu.Unlock()
	if e = w.Dispatch.Cancel(ctx, q.RideID); e != nil {
		t.Fatal(e)
	}
	waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool { return s.Status == domain.DispatchCancelled && s.Finished })
	p, e := offers.Assignment(ctx, second.DriverID)
	if e != nil || p == nil || p.Status != "ABORTED" {
		t.Fatal("accepted cancellation not reconciled", e)
	}
}
func TestDispatchWorkerReclaimsAbandonedEvent(t *testing.T) {
	c, w, _, _, q := workerSetup(t, 0)
	ctx := context.Background()
	c.XGroupCreateMkStream(ctx, dispatchWorkerStream, dispatchWorkerGroup, "0")
	w.Dispatch.SearchWindow = time.Millisecond
	if _, e := w.Dispatch.Request(ctx, q); e != nil {
		t.Fatal(e)
	}
	messages, e := c.XReadGroup(ctx, &goredis.XReadGroupArgs{Group: dispatchWorkerGroup, Consumer: "crashed-test-worker", Streams: []string{dispatchWorkerStream, ">"}, Count: 100, Block: -1}).Result()
	if e != nil {
		t.Fatal(e)
	}
	found := ""
	for _, s := range messages {
		for _, m := range s.Messages {
			if m.Values["ride_id"] == q.RideID {
				found = m.ID
			}
		}
	}
	if found == "" {
		t.Fatal("event not delivered")
	}
	if e = c.Do(ctx, "XCLAIM", dispatchWorkerStream, dispatchWorkerGroup, "crashed-test-worker", 0, found, "IDLE", 60000).Err(); e != nil {
		t.Fatal(e)
	}
	runTestWorker(t, w)
	waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool { return s.Finished })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if entries := c.XRange(ctx, dispatchWorkerStream, found, found).Val(); len(entries) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("reclaimed event not acknowledged/deleted")
}

func TestDispatchWorkerTimeoutOffersNextDriver(t *testing.T) {
	c, w, offers, _, q := workerSetup(t, 2)
	w.Dispatch.Reserver = usecase.NewReserveDriver(redisadapter.NewReservationRepository(c), 500*time.Millisecond, 30*time.Second)
	ctx := context.Background()
	if _, e := w.Dispatch.Request(ctx, q); e != nil {
		t.Fatal(e)
	}
	runTestWorker(t, w)
	first := waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool { return s.Status == domain.DispatchOffered })
	old, e := offers.Current(ctx, first.DriverID)
	if e != nil || old == nil {
		t.Fatal("initial offer missing", e)
	}
	second := waitDispatch(t, w, q.RideID, func(s domain.DispatchState) bool {
		return s.Status == domain.DispatchOffered && s.DriverID != first.DriverID
	})
	if second.Attempts != 2 || !second.TriedDrivers[first.DriverID] {
		t.Fatal("timeout did not preserve attempt history")
	}
	if e := offers.Decide(ctx, first.DriverID, q.RideID, old.OfferID, true); !errors.Is(e, domain.ErrOfferUnavailable) {
		t.Fatal("expired acceptance succeeded", e)
	}
}
