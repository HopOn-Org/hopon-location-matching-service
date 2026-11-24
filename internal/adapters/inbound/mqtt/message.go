package mqtt

import (
	"encoding/json"
	"fmt"
	"strings"

	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
)

type LocationMessage struct {
	DriverID  string   `json:"driver_id"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
	Heading   *float64 `json:"heading,omitempty"`
}

func ParseLocationMessage(
	topic string,
	payload []byte,
) (usecase.UpdateLocationInput, error) {

	parts := strings.Split(topic, "/")

	if len(parts) != 4 ||
		parts[0] != "hopon" ||
		parts[1] != "drivers" ||
		parts[3] != "location" ||
		strings.TrimSpace(parts[2]) == "" {
		return usecase.UpdateLocationInput{},
			fmt.Errorf("invalid MQTT topic: %s", topic)
	}

	driverID := parts[2]

	var message LocationMessage

	if err := json.Unmarshal(payload, &message); err != nil {
		return usecase.UpdateLocationInput{},
			fmt.Errorf("invalid location JSON: %w", err)
	}

	if message.Latitude == nil || message.Longitude == nil {
		return usecase.UpdateLocationInput{},
			fmt.Errorf("latitude and longitude are required")
	}

	if message.DriverID != "" && message.DriverID != driverID {
		return usecase.UpdateLocationInput{},
			fmt.Errorf("driver ID does not match MQTT topic")
	}

	return usecase.UpdateLocationInput{
		DriverID: driverID,
		Point: domain.GeoPoint{
			Latitude:  *message.Latitude,
			Longitude: *message.Longitude,
		},
	}, nil
}
