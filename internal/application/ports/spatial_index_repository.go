package ports

import (
	"context"
	"time"
)

type SpatialIndexRepository interface {
	PruneStale(ctx context.Context, cutoff time.Time, cursor uint64, count int64) (nextCursor uint64, removed int64, err error)
}
