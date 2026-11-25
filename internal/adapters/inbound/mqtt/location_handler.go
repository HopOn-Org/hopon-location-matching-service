package mqtt

import (
	"context"
	"errors"
	"log/slog"

	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
)

type LocationHandler struct {
	logger         *slog.Logger
	updateLocation *usecase.UpdateDriverLocation
}

func NewLocationHandler(
	logger *slog.Logger,
	updateLocation *usecase.UpdateDriverLocation,
) *LocationHandler {
	return &LocationHandler{
		logger:         logger,
		updateLocation: updateLocation,
	}
}

func (h *LocationHandler) Handle(
	ctx context.Context,
	topic string,
	payload []byte,
) {
	input, err := ParseLocationMessage(topic, payload)
	if err != nil {
		h.logger.Warn(
			"Invalid MQTT location event",
			"topic", topic,
			"error", err,
		)
		return
	}

	result, err := h.updateLocation.Execute(ctx, input)
	if err != nil {
		if errors.Is(err, domain.ErrStaleEvent) {
			h.logger.Debug(
				"Ignored stale GPS event",
				"driver_id", input.DriverID,
			)
			return
		}

		h.logger.Warn(
			"Failed to process driver GPS",
			"driver_id", input.DriverID,
			"error", err,
		)
		return
	}

	h.logger.Info(
		"Driver GPS processed",
		"driver_id", result.DriverID,
		"latitude", result.Point.Latitude,
		"longitude", result.Point.Longitude,
		"h3_cell", result.Cell.ID,
		"recorded_at", result.RecordedAt.UnixMilli(),
		"updated_at", result.UpdatedAt.UnixMilli(),
	)
}
