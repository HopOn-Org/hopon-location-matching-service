package ports

import (
	"context"
	"time"

	"hopon-location-matching-service/internal/domain"
)

type DriverStateRepository interface {
	Save(ctx context.Context, location domain.DriverLocation) error
	SetAvailability(ctx context.Context, driverID string, status domain.DriverAvailability, eventAt time.Time, vehicle ...domain.Vehicle) error
}
