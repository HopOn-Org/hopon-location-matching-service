package h3

import (
	"fmt"
	"math"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	h3lib "github.com/uber/h3-go/v4"
)

type Indexer struct {
	resolution int
}

const searchEarthRadiusMeters = 6371008.8

var _ ports.GeoIndexer = (*Indexer)(nil)
var _ ports.GeoCellCoverer = (*Indexer)(nil)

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

func (i *Indexer) CoveringCells(
	center domain.GeoPoint,
	radiusMeters float64,
	maxCells int,
) ([]domain.Cell, error) {

	if err := center.Validate(); err != nil {
		return nil, err
	}

	if radiusMeters <= 0 ||
		math.IsNaN(radiusMeters) ||
		math.IsInf(radiusMeters, 0) {
		return nil, fmt.Errorf("invalid search radius")
	}

	if maxCells <= 0 {
		return nil, fmt.Errorf("maxCells must be positive")
	}

	angular := (radiusMeters * 1.01) /
		searchEarthRadiusMeters

	latDelta := angular * 180 / math.Pi

	minLat := center.Latitude - latDelta
	maxLat := center.Latitude + latDelta

	if minLat <= -80 || maxLat >= 80 {
		return nil, fmt.Errorf(
			"polar search regions are not supported",
		)
	}

	cosLat := math.Cos(
		center.Latitude * math.Pi / 180,
	)

	ratio := math.Sin(angular) / cosLat

	if ratio >= 1 {
		return nil, fmt.Errorf(
			"search region is too large",
		)
	}

	lngDelta := math.Asin(ratio) * 180 / math.Pi

	minLng := center.Longitude - lngDelta
	maxLng := center.Longitude + lngDelta

	if minLng <= -180 || maxLng >= 180 {
		return nil, fmt.Errorf(
			"antimeridian-crossing searches are not supported",
		)
	}

	polygon := h3lib.GeoPolygon{
		GeoLoop: h3lib.GeoLoop{
			{Lat: minLat, Lng: minLng},
			{Lat: minLat, Lng: maxLng},
			{Lat: maxLat, Lng: maxLng},
			{Lat: maxLat, Lng: minLng},
		},
	}

	cells, err := h3lib.PolygonToCellsExperimental(
		polygon,
		i.resolution,
		h3lib.ContainmentOverlapping,
		int64(maxCells),
	)
	if err != nil {
		return nil, fmt.Errorf(
			"calculate overlapping H3 cells: %w",
			err,
		)
	}

	if len(cells) > maxCells {
		return nil, fmt.Errorf(
			"search requires too many H3 cells",
		)
	}

	result := make([]domain.Cell, 0, len(cells))

	for _, cell := range cells {
		result = append(result, domain.Cell{
			ID:         cell.String(),
			Resolution: i.resolution,
		})
	}

	return result, nil
}
