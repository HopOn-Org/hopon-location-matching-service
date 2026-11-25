package mqtt

import (
	"context"
	"log/slog"

	"hopon-location-matching-service/internal/application/usecase"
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

	result, err := h.updateLocation.Execute(
		ctx,
		input,
	)
	if err != nil {
		h.logger.Error(
			"Failed to save driver location",
			"driver_id", input.DriverID,
			"error", err,
		)
		return
	}

	h.logger.Info(
		"Driver location stored in Redis",
		"driver_id", result.DriverID,
		"latitude", result.Point.Latitude,
		"longitude", result.Point.Longitude,
		"h3_cell", result.Cell.ID,
		"resolution", result.Cell.Resolution,
		"updated_at", result.UpdatedAt.UnixMilli(),
	)
}
