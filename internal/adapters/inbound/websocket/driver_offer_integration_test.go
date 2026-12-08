package websocket

import (
	"context"
	"encoding/json"
	"fmt"
	ws "github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	rideadapter "hopon-location-matching-service/internal/adapters/outbound/ride"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Real Redis, WebSocket, OAuth HTTP client, lost callback response, and recovery.
// Identity/JWT policy is tested separately with signed tokens and a JWKS server.
func TestDriverOffersRedisWebSocketConfirmationRecovery(t *testing.T) {
	addr := os.Getenv("HOPON_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires dedicated Redis on localhost:6399")
	}
	if addr != "127.0.0.1:6399" && addr != "localhost:6399" {
		t.Fatal("unsafe Redis address")
	}
	c := goredis.NewClient(&goredis.Options{Addr: addr})
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	driver, ride, vehicle := wsOfferDriver, wsOfferRide, wsOfferVehicle
	state := "driver:" + driver + ":state"
	driverLease := "driver:" + driver + ":reservation"
	rideLease := "ride:" + ride + ":reservation"
	index := "h3:9:abcdef987654321:available"
	cleanup := func() {
		q := context.Background()
		c.Del(q, "hopon:dispatch:"+ride+":state", "hopon:dispatch:"+ride+":tried", state, driverLease, rideLease, "driver:"+driver+":offer", "ride:"+ride+":confirmation")
		c.ZRem(q, "hopon:dispatch:due", ride)
		c.ZRem(q, index, driver)
		c.ZRem(q, "hopon:reservations:deadlines", driver)
		c.ZRem(q, "hopon:assignments:pending", ride)
	}
	// Fixed test identities are used only on the mandatory isolated server.
	cleanup()
	defer cleanup()
	now := time.Now().Add(-time.Second)
	err := redisadapter.NewDriverStateRepository(c, time.Minute, 30*time.Second).Save(ctx, domain.DriverLocation{DriverID: driver, Vehicle: domain.Vehicle{VehicleID: vehicle, VehicleType: "MINI", MatchingEligible: true}, Point: domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}, Cell: domain.Cell{ID: "abcdef987654321", Resolution: 9}, RecordedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	reservations := redisadapter.NewReservationRepository(c)
	lease, err := reservations.TryReserve(ctx, domain.ReserveDriverRequest{RideID: ride, DriverID: driver, VehicleID: vehicle, VehicleType: "MINI", LeaseTTL: 20 * time.Second, MaxGPSAge: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	store := redisadapter.NewRedisDispatchRepository(c)
	if _, e := store.Enqueue(ctx, domain.MatchDispatchRequest{RideID: ride, Pickup: domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612}, VehicleType: "MINI"}, time.Minute); e != nil {
		t.Fatal(e)
	}
	if ok, e := store.AttachOffer(ctx, ride, lease); e != nil || !ok {
		t.Fatal(e)
	}
	var persisted, tokenCalls atomic.Bool
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenCalls.Store(true)
			w.Write([]byte(`{"access_token":"matching-service-token","token_type":"Bearer","expires_in":300}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer matching-service-token" || r.Header.Get("Idempotency-Key") != ride {
			t.Error("missing service identity")
		}
		if !persisted.Swap(true) {
			// The assignment was saved, but a gateway returned a failure instead
			// of its successful response. The callback result remains ambiguous.
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": ride, "driver_id": driver, "vehicle_id": vehicle, "status": "DRIVER_ASSIGNED"})
	}))
	defer callback.Close()
	offerRepo := redisadapter.NewRideOfferRepository(c)
	u := usecase.NewDriverOffers(offerRepo, reservations, rideadapter.NewAssignmentClient(callback.URL, callback.URL+"/token", "matching", "secret"), 30*time.Second)
	offer, err := u.Publish(ctx, lease, domain.GeoPoint{Latitude: 6.9271, Longitude: 79.8612})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(&DriverOfferHandler{Verifier: &offerVerifier{}, Offers: u, Events: offerRepo, Context: ctx})
	defer server.Close()
	conn, _, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Authorization": []string{"Bearer driver-token"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var message map[string]any
	if err := conn.ReadJSON(&message); err != nil || message["type"] != "ride.offer" {
		t.Fatalf("%v %v", message, err)
	}
	if err := conn.WriteJSON(map[string]string{"type": "ride.offer.accept", "ride_id": ride, "offer_id": offer.OfferID}); err != nil {
		t.Fatal(err)
	}
	seenPending := 0
	for i := 0; i < 6; i++ {
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatal(err)
		}
		if message["type"] == "ride.offer.pending" {
			seenPending++
			// One authoritative state notification and one decision response:
			// wait for Decide's reschedule before forcing the test retry due.
			if seenPending == 2 {
				break
			}
		}
	}
	if seenPending != 2 || !persisted.Load() || !tokenCalls.Load() || c.HGet(ctx, state, "assignment_pending").Val() != "1" {
		t.Fatal("lost callback was treated as confirmation")
	}
	if err := offerRepo.RetryLater(ctx, ride, 0); err != nil {
		t.Fatal(err)
	}
	if err := u.RetryConfirmations(ctx, 50); err != nil {
		t.Fatal(err)
	}
	seenAssigned := false
	for i := 0; i < 4; i++ {
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatal(err)
		}
		if message["type"] == "ride.assigned" {
			seenAssigned = true
			break
		}
	}
	if !seenAssigned || c.HGet(ctx, state, "active_ride_id").Val() != ride {
		t.Fatal(fmt.Sprintf("confirmation not delivered: %v", message))
	}
	cancel()
}
