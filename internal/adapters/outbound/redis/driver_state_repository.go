package redis

import (
	"context"
	"fmt"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

type DriverStateRepository struct {
	client *goredis.Client
	ttl    time.Duration
}

var _ ports.DriverStateRepository = (*DriverStateRepository)(nil)

func NewDriverStateRepository(client *goredis.Client, ttl time.Duration) *DriverStateRepository {
	return &DriverStateRepository{
		client: client,
		ttl:    ttl,
	}
}

func (r *DriverStateRepository) Save(ctx context.Context, location domain.DriverLocation) error {

	key := fmt.Sprintf(
		"driver:%s:state",
		location.DriverID,
	)

	fields := map[string]any{
		"lat":        location.Point.Latitude,
		"lng":        location.Point.Longitude,
		"h3_cell":    location.Cell.ID,
		"updated_at": location.UpdatedAt.UnixMilli(),
	}

	_, err := r.client.TxPipelined(
		ctx,
		func(pipe goredis.Pipeliner) error {
			pipe.HSet(ctx, key, fields)
			pipe.Expire(ctx, key, r.ttl)
			return nil
		},
	)

	if err != nil {
		return fmt.Errorf(
			"save driver state in Redis: %w",
			err,
		)
	}

	return nil
}
