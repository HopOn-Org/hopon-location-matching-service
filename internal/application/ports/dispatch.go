package ports

import (
	"context"
	"hopon-location-matching-service/internal/domain"
	"time"
)

type DispatchStore interface {
	Enqueue(context.Context, domain.MatchDispatchRequest, time.Duration) (bool, error)
	Cancel(context.Context, string) error
	Get(context.Context, string) (domain.DispatchState, error)
	AttachOffer(context.Context, string, domain.DriverReservation) (bool, error)
	ClearOffer(context.Context, string, string, string) (bool, error)
	Schedule(context.Context, string, time.Time) error
	ScheduleAfter(context.Context, string, time.Duration) error
	Wake(context.Context, string) error
	Due(context.Context, int) ([]string, error)
	Now(context.Context) (time.Time, error)
	MarkNoDriverPending(context.Context, string) (bool, error)
	MarkFinished(context.Context, string, domain.DispatchStatus) error
	Acquire(context.Context, string, time.Duration) (string, bool, error)
	Unlock(context.Context, string, string) error
}

type DispatchRideState struct {
	Status    string `json:"status"`
	DriverID  string `json:"driver_id"`
	VehicleID string `json:"vehicle_id"`
}

type DispatchRideClient interface {
	GetRideState(context.Context, string) (DispatchRideState, error)
	MarkNoDriver(context.Context, string) error
}

type DispatchConfirmationReader interface {
	Confirmation(context.Context, string) (*domain.PendingAssignment, error)
	FinishRide(context.Context, domain.PendingAssignment, string) error
}

type dispatchLeaseKey struct{}
type DispatchLease struct{ RideID, Token string }

func WithDispatchLease(ctx context.Context, ride, token string) context.Context {
	return context.WithValue(ctx, dispatchLeaseKey{}, DispatchLease{ride, token})
}

func DispatchLeaseFromContext(ctx context.Context) DispatchLease {
	lease, _ := ctx.Value(dispatchLeaseKey{}).(DispatchLease)
	return lease
}
