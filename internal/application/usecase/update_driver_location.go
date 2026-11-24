package usecase

import (
	"context"
	"fmt"
	"strings"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

type UpdateLocationInput struct {
	DriverID string
	Point    domain.GeoPoint
}

type IndexedLocation struct {
	DriverID string
	Point    domain.GeoPoint
	Cell     domain.Cell
}

type UpdateDriverLocation struct {
	geoIndexer ports.GeoIndexer
}

func NewUpdateDriverLocation(
	geoIndexer ports.GeoIndexer,
) *UpdateDriverLocation {
	return &UpdateDriverLocation{
		geoIndexer: geoIndexer,
	}
}

func (u *UpdateDriverLocation) Execute(
	ctx context.Context,
	input UpdateLocationInput,
) (IndexedLocation, error) {

	if err := ctx.Err(); err != nil {
		return IndexedLocation{}, err
	}

	if strings.TrimSpace(input.DriverID) == "" {
		return IndexedLocation{}, fmt.Errorf(
			"driver ID is required",
		)
	}

	if err := input.Point.Validate(); err != nil {
		return IndexedLocation{}, err
	}

	cell, err := u.geoIndexer.CellForPoint(input.Point)
	if err != nil {
		return IndexedLocation{}, fmt.Errorf(
			"calculate driver H3 cell: %w",
			err,
		)
	}

	return IndexedLocation{
		DriverID: input.DriverID,
		Point:    input.Point,
		Cell:     cell,
	}, nil
}
