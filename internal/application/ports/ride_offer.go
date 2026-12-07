package ports

import (
	"context"
	"hopon-location-matching-service/internal/domain"
	"time"
)

type RideOfferStore interface {
	Create(context.Context, domain.DriverReservation, domain.GeoPoint) (domain.RideOffer, error)
	Current(context.Context, string) (*domain.StoredRideOffer, error)
	Accept(ctx context.Context, driverID, rideID, offerID string) (domain.PendingAssignment, error)
	Confirm(context.Context, domain.PendingAssignment) error
	Pending(context.Context, int) ([]domain.PendingAssignment, error)
	RetryLater(context.Context, string, time.Duration) error
	AssignmentForDriver(context.Context, string) (*domain.PendingAssignment, error)
}

type RideAssignmentClient interface {
	AssignDriver(ctx context.Context, rideID, driverID, vehicleID string) error
}

type DriverOfferEvents interface {
	Subscribe(context.Context, string) (<-chan string, func(), error)
}
