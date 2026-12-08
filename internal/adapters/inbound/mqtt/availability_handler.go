package mqtt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
)

type AvailabilityMessage struct {
	OnlineSessionID  string    `json:"online_session_id"`
	VehicleID        vehicleID `json:"vehicle_id"`
	VehicleType      string    `json:"vehicle_type"`
	MatchingEligible *bool     `json:"matching_eligible"`
	DriverID         string    `json:"driver_id"`
	Status           string    `json:"status"`
	EventAtMs        *int64    `json:"event_at_ms"`
}

type AvailabilityHandler struct {
	logger *slog.Logger
	uc     *usecase.SetDriverAvailability
}

func NewAvailabilityHandler(
	logger *slog.Logger,
	uc *usecase.SetDriverAvailability,
) *AvailabilityHandler {
	return &AvailabilityHandler{
		logger: logger,
		uc:     uc,
	}
}

func (h *AvailabilityHandler) Handle(
	ctx context.Context,
	topic string,
	payload []byte,
) {
	input, err := parseAvailabilityMessage(topic, payload)
	if err != nil {
		h.logger.Warn(
			"Invalid availability event",
			"error", err,
		)
		return
	}

	err = h.uc.Execute(ctx, input)
	if err != nil {
		if errors.Is(err, domain.ErrStaleEvent) {
			h.logger.Debug(
				"Ignored stale availability event",
				"driver_id", input.DriverID,
			)
			return
		}

		h.logger.Warn(
			"Failed to update driver availability",
			"driver_id", input.DriverID,
			"error", err,
		)
		return
	}

	h.logger.Info(
		"Driver availability updated",
		"driver_id", input.DriverID,
		"status", input.Status,
	)
}

func parseAvailabilityMessage(
	topic string,
	payload []byte,
) (usecase.SetAvailabilityInput, error) {
	driverID, err := parseDriverID(topic, "availability")
	if err != nil {
		return usecase.SetAvailabilityInput{}, err
	}

	var message AvailabilityMessage

	if err := json.Unmarshal(payload, &message); err != nil {
		return usecase.SetAvailabilityInput{},
			fmt.Errorf("invalid availability JSON: %w", err)
	}

	if message.DriverID != "" && message.DriverID != driverID {
		return usecase.SetAvailabilityInput{},
			fmt.Errorf("driver ID does not match topic")
	}

	if message.EventAtMs == nil {
		return usecase.SetAvailabilityInput{},
			fmt.Errorf("event_at_ms is required")
	}

	vehicle, err := parseVehicle(string(message.VehicleID), message.VehicleType, message.MatchingEligible)
	if err != nil {
		return usecase.SetAvailabilityInput{}, err
	}
	return usecase.SetAvailabilityInput{
		Vehicle: vehicle, OnlineSessionID: message.OnlineSessionID,
		DriverID: driverID,
		Status: domain.DriverAvailability(
			message.Status,
		),
		EventAt: time.UnixMilli(
			*message.EventAtMs,
		).UTC(),
	}, nil
}
