package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

type SpatialIndexRepository struct {
	client *goredis.Client
}

var _ ports.SpatialIndexRepository = (*SpatialIndexRepository)(nil)

func NewSpatialIndexRepository(
	client *goredis.Client,
) *SpatialIndexRepository {
	return &SpatialIndexRepository{
		client: client,
	}
}

func cellIndexKey(cell domain.Cell) string {
	return fmt.Sprintf(
		"h3:%d:%s:available",
		cell.Resolution,
		cell.ID,
	)
}

func (r *SpatialIndexRepository) PruneStale(
	ctx context.Context,
	cutoff time.Time,
	cursor uint64,
	count int64,
) (uint64, int64, error) {

	// Scan a bounded batch of H3 cell keys.
	keys, nextCursor, err := r.client.Scan(
		ctx,
		cursor,
		"h3:*:available",
		count,
	).Result()

	if err != nil {
		return cursor, 0, fmt.Errorf(
			"scan H3 indexes: %w",
			err,
		)
	}

	var removed int64

	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return cursor, removed, err
		}

		deleted, err := r.client.ZRemRangeByScore(
			ctx,
			key,
			"-inf",
			strconv.FormatInt(
				cutoff.UnixMilli(), 10,
			),
		).Result()

		if err != nil {
			return cursor, removed, fmt.Errorf(
				"prune H3 cell %s: %w",
				key, err,
			)
		}

		removed += deleted
	}

	return nextCursor, removed, nil
}
