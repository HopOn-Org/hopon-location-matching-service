package h3

import (
	"testing"

	"hopon-location-matching-service/internal/domain"
)

func TestCellForPoint(t *testing.T) {
	indexer, err := NewIndexer(9)
	if err != nil {
		t.Fatal(err)
	}

	point := domain.GeoPoint{
		Latitude:  6.9271,
		Longitude: 79.8612,
	}

	cell1, err := indexer.CellForPoint(point)
	if err != nil {
		t.Fatal(err)
	}

	cell2, err := indexer.CellForPoint(point)
	if err != nil {
		t.Fatal(err)
	}

	if cell1.ID == "" {
		t.Fatal("expected nonempty H3 cell ID")
	}

	if cell1.Resolution != 9 {
		t.Fatalf(
			"expected resolution 9, got %d",
			cell1.Resolution,
		)
	}

	if cell1.ID != cell2.ID {
		t.Fatal("same coordinates must produce the same cell")
	}
}

func TestInvalidCoordinates(t *testing.T) {
	indexer, err := NewIndexer(9)
	if err != nil {
		t.Fatal(err)
	}

	_, err = indexer.CellForPoint(
		domain.GeoPoint{
			Latitude:  100,
			Longitude: 79.8612,
		},
	)

	if err == nil {
		t.Fatal("expected invalid latitude error")
	}
}
