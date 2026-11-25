package usecase

import (
	"context"
	"time"

	"hopon-location-matching-service/internal/application/ports"
)

type CleanupStaleDrivers struct {
	spatialRepo ports.SpatialIndexRepository
	ttl         time.Duration
	batchSize   int64
}

func NewCleanupStaleDrivers(
	spatialRepo ports.SpatialIndexRepository,
	ttl time.Duration,
	batchSize int64,
) *CleanupStaleDrivers {
	return &CleanupStaleDrivers{
		spatialRepo: spatialRepo,
		ttl:         ttl,
		batchSize:   batchSize,
	}
}

func (u *CleanupStaleDrivers) Execute(
	ctx context.Context,
	cursor uint64,
) (uint64, int64, error) {
	cutoff := time.Now().UTC().Add(-u.ttl)

	return u.spatialRepo.PruneStale(
		ctx,
		cutoff,
		cursor,
		u.batchSize,
	)
}
