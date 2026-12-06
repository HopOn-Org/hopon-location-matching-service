package ports

import (
	"context"
	"hopon-location-matching-service/internal/domain"
)

type ReservationLifecycleRepository interface {
	Release(context.Context, domain.ReleaseReservationRequest) (domain.ReservationReleaseResult, error)
	RecoverExpired(ctx context.Context, limit int, maxGPSAgeMs int64) (domain.ReservationRecoveryStats, error)
}
