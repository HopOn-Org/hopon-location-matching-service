package ports

import (
	"context"

	"hopon-location-matching-service/internal/domain"
)

type DriverStateRepository interface {
	Save(ctx context.Context, location domain.DriverLocation) error
}
