package h3

import (
	"fmt"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	h3lib "github.com/uber/h3-go/v4"
)

type Indexer struct {
	resolution int
}

var _ ports.GeoIndexer = (*Indexer)(nil)

func NewIndexer(resolution int) (*Indexer, error) {
	if resolution < 0 || resolution > 15 {
		return nil, fmt.Errorf(
			"invalid H3 resolution: %d",
			resolution,
		)
	}

	return &Indexer{
		resolution: resolution,
	}, nil
}

func (i *Indexer) CellForPoint(
	point domain.GeoPoint,
) (domain.Cell, error) {

	if err := point.Validate(); err != nil {
		return domain.Cell{}, err
	}

	coordinates := h3lib.LatLng{
		Lat: point.Latitude,
		Lng: point.Longitude,
	}

	cell, err := h3lib.LatLngToCell(
		coordinates,
		i.resolution,
	)
	if err != nil {
		return domain.Cell{}, fmt.Errorf(
			"H3 cell calculation failed: %w",
			err,
		)
	}

	return domain.Cell{
		ID:         cell.String(),
		Resolution: i.resolution,
	}, nil
}
