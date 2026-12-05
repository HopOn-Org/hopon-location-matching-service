package redis

import (
	"context"
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	"os"
	"testing"
	"time"

	"hopon-location-matching-service/internal/domain"
)

func TestMatchingCandidateMetadata(t *testing.T) {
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
	id := fmt.Sprintf("matching-metadata-%d", time.Now().UnixNano())
	cell := domain.Cell{ID: id, Resolution: 9}
	key := "driver:" + id + ":state"
	t.Cleanup(func() { client.Del(ctx, key, cellIndexKey(cell)) })
	now := time.Now().Add(-time.Second)
	if err := client.HSet(ctx, key, map[string]interface{}{
		"vehicle_id": "9e40d5ab-32cb-4f8b-a97b-00d1d6064c3e", "vehicle_type": "MINI",
		"availability": "AVAILABLE", "lat": "6.9271", "lng": "79.8612",
		"updated_at": now.UnixMilli(), "h3_cell": cell.ID, "h3_resolution": cell.Resolution,
	}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.ZAdd(ctx, cellIndexKey(cell), goredis.Z{Score: float64(now.UnixMilli()), Member: id}).Err(); err != nil {
		t.Fatal(err)
	}
	reader := NewNearbyDriverReader(client)
	for _, value := range []string{"true", "missing", "invalid", "false"} {
		if value == "missing" {
			err = client.HDel(ctx, key, "matching_eligible").Err()
		} else {
			err = client.HSet(ctx, key, "matching_eligible", value).Err()
		}
		if err != nil {
			t.Fatal(err)
		}
		states, err := reader.FindCandidates(ctx, []domain.Cell{cell}, now.Add(-time.Second), 10)
		if err != nil {
			t.Fatal(err)
		}
		if value == "false" {
			if len(states) != 0 {
				t.Fatal("ineligible state returned")
			}
			continue
		}
		if len(states) != 1 || states[0].VehicleID != "9e40d5ab-32cb-4f8b-a97b-00d1d6064c3e" || states[0].MatchingEligible != (value == "true") {
			t.Fatalf("%s: %+v", value, states)
		}
	}
}
