package usecase

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

var validDriverID = regexp.MustCompile(
	`^[A-Za-z0-9_-]{1,64}$`,
)

type UpdateLocationInput struct {
	DriverID string
	Point    domain.GeoPoint
}

type UpdateDriverLocation struct {
	geoIndexer ports.GeoIndexer
	stateRepo  ports.DriverStateRepository
}

func NewUpdateDriverLocation(geoIndexer ports.GeoIndexer, stateRepo ports.DriverStateRepository) *UpdateDriverLocation {
	return &UpdateDriverLocation{
		geoIndexer: geoIndexer,
		stateRepo:  stateRepo,
	}
}

func (u *UpdateDriverLocation) Execute(ctx context.Context, input UpdateLocationInput) (domain.DriverLocation, error) {

	if err := ctx.Err(); err != nil {
		return domain.DriverLocation{}, err
	}

	if !validDriverID.MatchString(input.DriverID) {
		return domain.DriverLocation{},
			fmt.Errorf("invalid driver ID")
	}

	if err := input.Point.Validate(); err != nil {
		return domain.DriverLocation{}, err
	}

	cell, err := u.geoIndexer.CellForPoint(
		input.Point,
	)
	if err != nil {
		return domain.DriverLocation{},
			fmt.Errorf(
				"calculate H3 cell: %w",
				err,
			)
	}

	location := domain.DriverLocation{
		DriverID:  input.DriverID,
		Point:     input.Point,
		Cell:      cell,
		UpdatedAt: time.Now().UTC(),
	}

	saveCtx, cancel := context.WithTimeout(
		ctx,
		3*time.Second,
	)
	defer cancel()

	if err := u.stateRepo.Save(saveCtx, location); err != nil {
		return domain.DriverLocation{},
			fmt.Errorf(
				"persist driver location: %w",
				err,
			)
	}

	return location, nil
}
