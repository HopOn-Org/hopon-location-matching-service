package ports

import (
	"context"
	"time"

	"hopon-location-matching-service/internal/domain"
)

type NearbyDriverReader interface {
	FindCandidates(
		ctx context.Context,
		cells []domain.Cell,
		since time.Time,
		maxCandidates int,
	) ([]domain.DriverState, error)
}
