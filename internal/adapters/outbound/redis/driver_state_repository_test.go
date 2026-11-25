package redis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

func TestDriverAvailabilityAndCellMovement(t *testing.T) {
	if os.Getenv("RUN_REDIS_INTEGRATION") != "1" {
		t.Skip("set RUN_REDIS_INTEGRATION=1")
	}

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379/0"
	}

	ctx := context.Background()

	client, err := NewClient(ctx, redisURL)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	repo := NewDriverStateRepository(
		client,
		time.Minute,
		30*time.Second,
	)

	id := fmt.Sprintf(
		"step5-test-%d",
		time.Now().UnixNano(),
	)

	cellA := domain.Cell{ID: "test-cell-A", Resolution: 9}
	cellB := domain.Cell{ID: "test-cell-B", Resolution: 9}

	stateKey := fmt.Sprintf("driver:%s:state", id)

	t.Cleanup(func() {
		client.Del(ctx, stateKey)
		client.ZRem(ctx, cellIndexKey(cellA), id)
		client.ZRem(ctx, cellIndexKey(cellB), id)
	})

	now := time.Now().UTC().Truncate(time.Millisecond)

	location := domain.DriverLocation{
		DriverID: id,
		Point: domain.GeoPoint{
			Latitude:  6.9271,
			Longitude: 79.8612,
		},
		Cell:       cellA,
		RecordedAt: now,
		UpdatedAt:  now,
	}

	// 1. GPS alone must not make driver available.
	if err := repo.Save(ctx, location); err != nil {
		t.Fatal(err)
	}

	err = client.ZScore(ctx, cellIndexKey(cellA), id).Err()
	if !errors.Is(err, goredis.Nil) {
		t.Fatalf("offline driver was indexed: %v", err)
	}

	// 2. Driver becomes available.
	err = repo.SetAvailability(
		ctx,
		id,
		domain.DriverAvailable,
		now.Add(time.Millisecond),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := client.ZScore(
		ctx, cellIndexKey(cellA), id,
	).Err(); err != nil {
		t.Fatalf("available driver not indexed: %v", err)
	}

	// 3. Driver moves from cell A to cell B.
	location.Cell = cellB
	location.Point = domain.GeoPoint{
		Latitude:  7.2906,
		Longitude: 80.6337,
	}
	location.RecordedAt = now.Add(2 * time.Millisecond)
	location.UpdatedAt = time.Now().UTC()

	if err := repo.Save(ctx, location); err != nil {
		t.Fatal(err)
	}

	err = client.ZScore(ctx, cellIndexKey(cellA), id).Err()
	if !errors.Is(err, goredis.Nil) {
		t.Fatalf("driver remains in old cell: %v", err)
	}

	if err := client.ZScore(
		ctx, cellIndexKey(cellB), id,
	).Err(); err != nil {
		t.Fatalf("driver missing from new cell: %v", err)
	}

	// 4. Older GPS event must be rejected.
	oldLocation := location
	oldLocation.RecordedAt = now

	err = repo.Save(ctx, oldLocation)
	if !errors.Is(err, domain.ErrStaleEvent) {
		t.Fatalf("expected stale event error, got %v", err)
	}

	// 5. Going offline immediately removes membership.
	err = repo.SetAvailability(
		ctx,
		id,
		domain.DriverOffline,
		now.Add(3*time.Millisecond),
	)
	if err != nil {
		t.Fatal(err)
	}

	err = client.ZScore(ctx, cellIndexKey(cellB), id).Err()
	if !errors.Is(err, goredis.Nil) {
		t.Fatalf("offline driver remains indexed: %v", err)
	}

	// 6. GPS while offline updates state but not index.
	location.RecordedAt = now.Add(4 * time.Millisecond)
	location.UpdatedAt = time.Now().UTC()
	location.Point.Latitude = 7.3

	if err := repo.Save(ctx, location); err != nil {
		t.Fatal(err)
	}

	err = client.ZScore(ctx, cellIndexKey(cellB), id).Err()
	if !errors.Is(err, goredis.Nil) {
		t.Fatalf("offline GPS reindexed driver: %v", err)
	}

	state, err := client.HGetAll(ctx, stateKey).Result()
	if err != nil {
		t.Fatal(err)
	}

	if state["availability"] != "OFFLINE" ||
		state["lat"] != "7.3" {
		t.Fatalf("incorrect offline state: %#v", state)
	}

	// 7. Old availability events cannot override OFFLINE.
	err = repo.SetAvailability(
		ctx,
		id,
		domain.DriverAvailable,
		now.Add(time.Millisecond),
	)

	if !errors.Is(err, domain.ErrStaleEvent) {
		t.Fatalf("expected stale status event, got %v", err)
	}
}
