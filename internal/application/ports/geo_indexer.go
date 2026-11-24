package ports

import "hopon-location-matching-service/internal/domain"

type GeoIndexer interface {
	CellForPoint(point domain.GeoPoint) (domain.Cell, error)
}
