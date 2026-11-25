package usecase

import (
	"fmt"
	"time"

	"hopon-location-matching-service/internal/domain"
)

func validateEventTime(eventAt time.Time, maxAge time.Duration, maxFutureSkew time.Duration) error {
	if eventAt.IsZero() {
		return fmt.Errorf("event timestamp is required")
	}

	now := time.Now().UTC()

	if eventAt.Before(now.Add(-maxAge)) {
		return fmt.Errorf(
			"%w: event is too old",
			domain.ErrStaleEvent,
		)
	}

	if eventAt.After(now.Add(maxFutureSkew)) {
		return fmt.Errorf(
			"event timestamp is too far in the future",
		)
	}

	return nil
}
