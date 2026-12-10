package redis

import (
	"context"
	"encoding/json"
	"errors"
	"hopon-location-matching-service/internal/domain"
	"testing"
	"time"
)

func TestAssignedDriverLocationPublication(t *testing.T) {
	c := reservationIntegrationClient(t)
	ctx := context.Background()
	driver := reservationIntegrationUUID(t)
	vehicle := reservationIntegrationUUID(t)
	repo := NewDriverStateRepository(c, time.Minute, 30*time.Second)
	cell := domain.Cell{ID: "step6-events", Resolution: 9}
	t.Cleanup(func() { c.Del(ctx, "driver:"+driver+":state"); c.ZRem(ctx, cellIndexKey(cell), driver) })
	p := c.Subscribe(ctx, "hopon:driver:"+driver+":location")
	defer p.Close()
	if _, err := p.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	messages := p.Channel()
	now := time.Now().UTC().Truncate(time.Millisecond)
	loc := domain.DriverLocation{DriverID: driver, Vehicle: domain.Vehicle{VehicleID: vehicle, VehicleType: "MINI", MatchingEligible: true}, Point: domain.GeoPoint{Latitude: 6.9, Longitude: 79.8}, Cell: cell, RecordedAt: now, UpdatedAt: now}
	if err := repo.Save(ctx, loc); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-messages:
		var e struct {
			Driver   string `json:"driver_id"`
			Vehicle  string `json:"vehicle_id"`
			Recorded int64  `json:"recorded_at_ms"`
			Updated  int64  `json:"updated_at_ms"`
		}
		if json.Unmarshal([]byte(message.Payload), &e) != nil || e.Driver != driver || e.Vehicle != vehicle || e.Recorded != now.UnixMilli() || e.Updated != now.UnixMilli() {
			t.Fatal("incorrect stored GPS event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no GPS publication")
	}
	if err := repo.Save(ctx, loc); !errors.Is(err, domain.ErrStaleEvent) {
		t.Fatal("duplicate not rejected", err)
	}
	select {
	case <-messages:
		t.Fatal("duplicate GPS published")
	case <-time.After(100 * time.Millisecond):
	}
	// BUSY drivers still publish GPS without reentering the available-driver index.
	if err := c.HSet(ctx, "driver:"+driver+":state", "availability", "BUSY").Err(); err != nil {
		t.Fatal(err)
	}
	loc.RecordedAt = now.Add(time.Millisecond)
	loc.UpdatedAt = loc.RecordedAt
	if err := repo.Save(ctx, loc); err != nil {
		t.Fatal(err)
	}
	select {
	case <-messages:
	case <-time.After(2 * time.Second):
		t.Fatal("BUSY driver GPS missing")
	}
	if _, err := c.ZScore(ctx, cellIndexKey(cell), driver).Result(); err == nil {
		t.Fatal("busy driver reentered index")
	}
}
