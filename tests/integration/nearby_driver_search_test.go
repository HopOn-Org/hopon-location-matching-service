package integration

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

func TestNearbyDriverSearch(t *testing.T) {
	if os.Getenv("RUN_REDIS_INTEGRATION") != "1" {
		t.Skip("set RUN_REDIS_INTEGRATION=1")
	}

	ctx := context.Background()

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379/0"
	}

	client, err := redisadapter.NewClient(ctx, redisURL)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	indexer, err := h3adapter.NewIndexer(9)
	if err != nil {
		t.Fatal(err)
	}

	stateRepo := redisadapter.NewDriverStateRepository(
		client,
		60*time.Second,
		30*time.Second,
	)

	reader := redisadapter.NewNearbyDriverReader(client)

	search := usecase.NewFindNearbyDrivers(
		indexer,
		reader,
		usecase.NearbySearchConfig{
			MaxRadiusMeters: 5000,
			MaxCells:        2000,
			MaxCandidates:   2000,
			MaxResults:      50,
			Freshness:       30 * time.Second,
			QueryTimeout:    5 * time.Second,
		},
	)

	now := time.Now().UTC().Truncate(time.Millisecond)
	prefix := fmt.Sprintf("searchtest-%d", time.Now().UnixNano())

	passenger := domain.GeoPoint{
		Latitude:  6.9271,
		Longitude: 79.8612,
	}

	type seededDriver struct {
		ID    string
		Point domain.GeoPoint
		Cell  domain.Cell
	}

	seeded := make([]seededDriver, 0)

	t.Cleanup(func() {
		for _, driver := range seeded {
			stateKey := fmt.Sprintf(
				"driver:%s:state", driver.ID,
			)
			cellKey := fmt.Sprintf(
				"h3:%d:%s:available",
				driver.Cell.Resolution,
				driver.Cell.ID,
			)
			client.Del(context.Background(), stateKey)
			client.ZRem(context.Background(), cellKey, driver.ID)
		}
	})

	seed := func(
		id string,
		point domain.GeoPoint,
		status domain.DriverAvailability,
	) domain.Cell {
		t.Helper()

		cell, err := indexer.CellForPoint(point)
		if err != nil {
			t.Fatal(err)
		}

		seeded = append(seeded, seededDriver{
			ID: id, Point: point, Cell: cell,
		})

		location := domain.DriverLocation{
			DriverID:   id,
			Point:      point,
			Cell:       cell,
			RecordedAt: now,
			UpdatedAt:  now,
		}

		if err := stateRepo.Save(ctx, location); err != nil {
			t.Fatal(err)
		}

		if err := stateRepo.SetAvailability(
			ctx,
			id,
			status,
			now.Add(time.Millisecond),
		); err != nil {
			t.Fatal(err)
		}

		return cell
	}

	nearID := prefix + "-near"
	farID := prefix + "-far"
	offlineID := prefix + "-offline"
	staleID := prefix + "-stale"

	seed(
		nearID,
		domain.GeoPoint{
			Latitude: 6.9290, Longitude: 79.8613,
		},
		domain.DriverAvailable,
	)

	seed(
		farID,
		domain.GeoPoint{
			Latitude: 6.9580, Longitude: 79.8612,
		},
		domain.DriverAvailable,
	)

	seed(
		offlineID,
		domain.GeoPoint{
			Latitude: 6.9272, Longitude: 79.8613,
		},
		domain.DriverOffline,
	)

	staleCell := seed(
		staleID,
		domain.GeoPoint{
			Latitude: 6.9273, Longitude: 79.8614,
		},
		domain.DriverAvailable,
	)

	// Simulate an old Sorted Set score.
	staleCellKey := fmt.Sprintf(
		"h3:9:%s:available",
		staleCell.ID,
	)

	if err := client.ZAdd(
		ctx,
		staleCellKey,
		goredis.Z{
			Score: float64(
				now.Add(-time.Minute).UnixMilli(),
			),
			Member: staleID,
		},
	).Err(); err != nil {
		t.Fatal(err)
	}

	result, err := search.Execute(
		ctx,
		usecase.FindNearbyDriversInput{
			Point:        passenger,
			RadiusMeters: 1000,
			Limit:        10,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("H3 cells searched: %d", result.CellsSearched)
	t.Logf("Candidates checked: %d", result.CandidatesChecked)

	for _, driver := range result.Drivers {
		t.Logf(
			"Driver: %s | Distance: %.1f m | Cell: %s",
			driver.DriverID,
			driver.DistanceMeters,
			driver.Cell.ID,
		)
	}

	if len(result.Drivers) != 1 {
		t.Fatalf(
			"expected 1 nearby driver, got %d",
			len(result.Drivers),
		)
	}

	if result.Drivers[0].DriverID != nearID {
		t.Fatalf(
			"expected %s, got %s",
			nearID,
			result.Drivers[0].DriverID,
		)
	}

	if result.Drivers[0].DistanceMeters > 1000 {
		t.Fatal("returned driver is outside radius")
	}
}
