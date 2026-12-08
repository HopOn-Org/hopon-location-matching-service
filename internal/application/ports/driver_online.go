package ports

import (
	"context"
	"hopon-location-matching-service/internal/domain"
	"time"
)

type DriverEligibility interface {
	EligibleVehicle(context.Context, string, string, string) (domain.Vehicle, error)
}
type DriverOnlineStore interface {
	Online(context.Context, string, domain.Vehicle, string, time.Duration) (domain.DriverOnlineSession, error)
	Renew(context.Context, string, string, time.Duration) (domain.DriverOnlineSession, error)
	Session(context.Context, string) (*domain.DriverOnlineSession, error)
	Offline(context.Context, string, string) error
}
type SessionAvailabilityRepository interface {
	SetSessionAvailability(context.Context, string, domain.DriverAvailability, time.Time, string, domain.Vehicle) error
}
