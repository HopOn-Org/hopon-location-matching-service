package ports

import (
	"context"
	"hopon-location-matching-service/internal/domain"
)

type DriverReservationRepository interface {
	TryReserve(context.Context, domain.ReserveDriverRequest) (domain.DriverReservation, error)
}
