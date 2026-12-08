package mqtt

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
)

type LocationMessage struct {
	OnlineSessionID  string    `json:"online_session_id"`
	VehicleID        vehicleID `json:"vehicle_id"`
	VehicleType      string    `json:"vehicle_type"`
	MatchingEligible *bool     `json:"matching_eligible"`
	DriverID         string    `json:"driver_id"`
	Latitude         *float64  `json:"latitude"`
	Longitude        *float64  `json:"longitude"`
	Heading          *float64  `json:"heading,omitempty"`
	RecordedAtMs     *int64    `json:"recorded_at_ms"`
}

func parseDriverID(topic, eventType string) (string, error) {
	parts := strings.Split(topic, "/")

	if len(parts) != 4 ||
		parts[0] != "hopon" ||
		parts[1] != "drivers" ||
		parts[3] != eventType ||
		!validTopicDriverID(parts[2]) {
		return "", fmt.Errorf("invalid MQTT topic: %s", topic)
	}

	return parts[2], nil
}

func validTopicDriverID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}

	for _, c := range id {
		if !((c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-') {
			return false
		}
	}

	return true
}

func ParseLocationMessage(
	topic string,
	payload []byte,
) (usecase.UpdateLocationInput, error) {

	driverID, err := parseDriverID(topic, "location")
	if err != nil {
		return usecase.UpdateLocationInput{}, err
	}

	var message LocationMessage

	if err := json.Unmarshal(payload, &message); err != nil {
		return usecase.UpdateLocationInput{},
			fmt.Errorf("invalid location JSON: %w", err)
	}

	if message.Latitude == nil ||
		message.Longitude == nil ||
		message.RecordedAtMs == nil {
		return usecase.UpdateLocationInput{},
			fmt.Errorf(
				"latitude, longitude and recorded_at_ms are required",
			)
	}

	if message.DriverID != "" && message.DriverID != driverID {
		return usecase.UpdateLocationInput{},
			fmt.Errorf("driver ID does not match MQTT topic")
	}

	vehicle, err := parseVehicle(string(message.VehicleID), message.VehicleType, message.MatchingEligible)
	if err != nil {
		return usecase.UpdateLocationInput{}, err
	}
	return usecase.UpdateLocationInput{
		Vehicle: vehicle, OnlineSessionID: message.OnlineSessionID,
		DriverID: driverID,
		Point: domain.GeoPoint{
			Latitude:  *message.Latitude,
			Longitude: *message.Longitude,
		},
		RecordedAt: time.UnixMilli(
			*message.RecordedAtMs,
		).UTC(),
	}, nil
}

func parseVehicle(id, kind string, eligible *bool) (domain.Vehicle, error) {
	if eligible == nil {
		return domain.Vehicle{}, fmt.Errorf("matching_eligible is required")
	}
	vehicle := domain.Vehicle{VehicleID: id, VehicleType: kind, MatchingEligible: *eligible}
	return vehicle, vehicle.Validate()
}

// Accept vehicle IDs as either JSON strings or integer numbers.
type vehicleID string

func (id *vehicleID) UnmarshalJSON(data []byte) error {
	var value string
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
	} else {
		for _, c := range data {
			if c < '0' || c > '9' {
				return fmt.Errorf("vehicle_id must be a string or positive integer")
			}
		}
		value = string(data)
	}
	*id = vehicleID(value)
	return nil
}
