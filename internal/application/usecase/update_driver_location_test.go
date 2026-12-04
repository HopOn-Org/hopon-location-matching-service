package usecase

import (
	"context"
	"testing"
	"time"

	"hopon-location-matching-service/internal/domain"
)

type fakeGeoIndexer struct{}

func (f *fakeGeoIndexer) CellForPoint(
	point domain.GeoPoint,
) (domain.Cell, error) {
	return domain.Cell{
		ID:         "test-h3-cell",
		Resolution: 9,
	}, nil
}

type fakeDriverStateRepository struct {
	saved    domain.DriverLocation
	wasSaved bool
}

func (f *fakeDriverStateRepository) Save(
	ctx context.Context,
	location domain.DriverLocation,
) error {
	f.saved = location
	f.wasSaved = true
	return nil
}

func TestUpdateDriverLocationSavesState(t *testing.T) {
	indexer := &fakeGeoIndexer{}
	repository := &fakeDriverStateRepository{}

	uc := NewUpdateDriverLocation(
		indexer,
		repository,
		30*time.Second,
		5*time.Second,
	)

	before := time.Now().UTC()

	result, err := uc.Execute(
		context.Background(),
		UpdateLocationInput{
			RecordedAt: before,
			DriverID:   "123",
			Point: domain.GeoPoint{
				Latitude:  6.9271,
				Longitude: 79.8612,
			},
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if !repository.wasSaved {
		t.Fatal("driver location was not saved")
	}

	if result.Cell.ID != "test-h3-cell" {
		t.Fatalf("unexpected cell: %s", result.Cell.ID)
	}

	if repository.saved.DriverID != "123" {
		t.Fatal("incorrect driver ID saved")
	}

	if repository.saved.Point.Latitude != 6.9271 ||
		repository.saved.Point.Longitude != 79.8612 {
		t.Fatal("incorrect GPS coordinates saved")
	}

	if repository.saved.UpdatedAt.Before(before) ||
		repository.saved.UpdatedAt.After(time.Now().UTC()) {
		t.Fatal("invalid update timestamp")
	}
}

func (f *fakeDriverStateRepository) SetAvailability(
	ctx context.Context,
	driverID string,
	status domain.DriverAvailability,
	eventAt time.Time,
	vehicle ...domain.Vehicle,
) error {
	return nil
}
