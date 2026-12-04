package redis

import (
	"context"
	"errors"
	"fmt"
	"hopon-location-matching-service/internal/domain"
	"os"
	"testing"
	"time"
)

func TestVehicleSwitchGate(t *testing.T) {
	if os.Getenv("RUN_REDIS_INTEGRATION") != "1" {
		t.Skip("set RUN_REDIS_INTEGRATION=1")
	}
	url := os.Getenv("REDIS_URL")
	if url == "" {
		url = "redis://127.0.0.1:6379/0"
	}
	ctx := context.Background()
	client, err := NewClient(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	repo := NewDriverStateRepository(client, time.Minute, 30*time.Second)
	id := fmt.Sprintf("vehicle-switch-%d", time.Now().UnixNano())
	key := "driver:" + id + ":state"
	cell := domain.Cell{ID: id, Resolution: 9}
	defer client.Del(ctx, key, cellIndexKey(cell))
	tuk := domain.Vehicle{VehicleID: "456", VehicleType: "TUK", MatchingEligible: true}
	mini := domain.Vehicle{VehicleID: "789", VehicleType: "MINI", MatchingEligible: true}
	now := time.Now().Add(-time.Second).UTC()
	loc := domain.DriverLocation{DriverID: id, Vehicle: tuk, Point: domain.GeoPoint{Latitude: 6.9, Longitude: 79.8}, Cell: cell, RecordedAt: now, UpdatedAt: now}
	save := func() {
		t.Helper()
		if err := repo.Save(ctx, loc); err != nil {
			t.Fatal(err)
		}
	}
	stale := func(err error) {
		t.Helper()
		if !errors.Is(err, domain.ErrStaleEvent) {
			t.Fatalf("expected rejected vehicle event, got %v", err)
		}
	}
	offline := func(v domain.Vehicle, at time.Time) {
		t.Helper()
		if err := repo.SetAvailability(ctx, id, domain.DriverOffline, at, v); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if err := client.ZScore(ctx, cellIndexKey(cell), id).Err(); err != nil {
		t.Fatal("new vehicle should activate", err)
	}
	// A different type cannot replace an online vehicle.
	loc.Vehicle = mini
	loc.RecordedAt = now.Add(time.Millisecond)
	stale(repo.Save(ctx, loc))
	offline(tuk, now.Add(2*time.Millisecond))
	// A short TTL proves ignored messages do not prolong the offline tombstone.
	client.PExpire(ctx, key, 2*time.Second)
	loc.Vehicle = tuk
	loc.RecordedAt = now.Add(3 * time.Millisecond)
	stale(repo.Save(ctx, loc))
	stale(repo.SetAvailability(ctx, id, domain.DriverAvailable, now.Add(4*time.Millisecond), tuk))
	if ttl := client.PTTL(ctx, key).Val(); ttl > 2*time.Second {
		t.Fatal("rejected event extended TTL")
	}
	loc.Vehicle = mini
	loc.RecordedAt = now.Add(5 * time.Millisecond)
	save()
	state := client.HGetAll(ctx, key).Val()
	if state["vehicle_id"] != "789" || state["vehicle_type"] != "MINI" || state["matching_eligible"] != "true" || state["availability"] != "AVAILABLE" {
		t.Fatalf("bad vehicle hash: %v", state)
	}
	loc.Vehicle = tuk
	loc.RecordedAt = now.Add(6 * time.Millisecond)
	stale(repo.Save(ctx, loc))
	// Explicit MINI offline permits switching back to TUK.
	offline(mini, now.Add(7*time.Millisecond))
	loc.RecordedAt = now.Add(8 * time.Millisecond)
	save()
	// Ineligible vehicles stay out of the available index.
	loc.Vehicle.MatchingEligible = false
	loc.RecordedAt = now.Add(9 * time.Millisecond)
	save()
	if client.ZScore(ctx, cellIndexKey(cell), id).Err() == nil {
		t.Fatal("ineligible driver indexed")
	}
	offline(tuk, now.Add(10*time.Millisecond))
	// Availability-first switch must clear coordinates belonging to TUK.
	if err := repo.SetAvailability(ctx, id, domain.DriverAvailable, now.Add(11*time.Millisecond), mini); err != nil {
		t.Fatal(err)
	}
	if client.HExists(ctx, key, "lat").Val() || client.ZScore(ctx, cellIndexKey(cell), id).Err() == nil {
		t.Fatal("previous vehicle coordinates reused")
	}
	loc.Vehicle = mini
	loc.RecordedAt = now.Add(12 * time.Millisecond)
	save()
	offline(mini, now.Add(13*time.Millisecond))
	client.PExpire(ctx, key, time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for client.Exists(ctx, key).Val() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("hash did not expire")
		}
		time.Sleep(time.Millisecond)
	}
	loc.RecordedAt = now.Add(14 * time.Millisecond)
	save()
}
