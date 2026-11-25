package h3

import (
	"testing"

	"hopon-location-matching-service/internal/domain"
)

func TestCoveringCellsIncludesNearbyPoints(t *testing.T) {
	indexer, err := NewIndexer(9)
	if err != nil {
		t.Fatal(err)
	}

	passenger := domain.GeoPoint{
		Latitude:  6.9271,
		Longitude: 79.8612,
	}

	nearbyPoints := []domain.GeoPoint{
		{Latitude: 6.9271, Longitude: 79.8612},
		{Latitude: 6.9290, Longitude: 79.8612},
		{Latitude: 6.9271, Longitude: 79.8630},
		{Latitude: 6.9250, Longitude: 79.8600},
	}

	cells, err := indexer.CoveringCells(
		passenger,
		1000,
		2000,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(cells) == 0 {
		t.Fatal("expected H3 search cells")
	}

	cellIDs := make(map[string]bool)

	for _, cell := range cells {
		cellIDs[cell.ID] = true
	}

	for _, point := range nearbyPoints {
		if domain.DistanceMeters(passenger, point) > 1000 {
			t.Fatal("invalid test point outside radius")
		}

		cell, err := indexer.CellForPoint(point)
		if err != nil {
			t.Fatal(err)
		}

		if !cellIDs[cell.ID] {
			t.Fatalf(
				"nearby cell %s missing from search coverage",
				cell.ID,
			)
		}
	}
}
