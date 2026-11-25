package ports

import "hopon-location-matching-service/internal/domain"

type GeoIndexer interface {
	CellForPoint(
		point domain.GeoPoint,
	) (domain.Cell, error)
}

type GeoCellCoverer interface {
	CoveringCells(
		center domain.GeoPoint,
		radiusMeters float64,
		maxCells int,
	) ([]domain.Cell, error)
}
