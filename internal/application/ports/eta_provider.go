package ports

import (
	"context"
	"hopon-location-matching-service/internal/domain"
)

type PickupRoute struct {
	Available       bool
	DurationSeconds int64
	DistanceMeters  int64
}

type ETAProvider interface {
	ComputePickupETAs(context.Context, []domain.GeoPoint, domain.GeoPoint) ([]PickupRoute, error)
}
