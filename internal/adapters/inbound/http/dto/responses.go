package dto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math"
	"time"

	"hopon-location-matching-service/internal/domain"
)

type DriverMarker struct {
	VehicleType    string  `json:"vehicle_type"`
	MarkerID       string  `json:"marker_id"`
	Latitude       float64 `json:"latitude"`
	Longitude      float64 `json:"longitude"`
	DistanceMeters float64 `json:"distance_meters"`
}

type NearbyDriversResponse struct {
	Drivers []DriverMarker `json:"drivers"`
	Count   int            `json:"count"`
}

func NewNearbyDriversResponse(
	drivers []domain.NearbyDriver,
	secret string,
	now time.Time,
) NearbyDriversResponse {
	markers := make([]DriverMarker, 0, len(drivers))

	for _, driver := range drivers {
		markers = append(markers, DriverMarker{
			MarkerID: markerID(
				secret,
				driver.DriverID,
				now,
			),
			VehicleType: driver.VehicleType,
			Latitude:    driver.Point.Latitude,
			Longitude:   driver.Point.Longitude,
			DistanceMeters: math.Round(
				driver.DistanceMeters*10,
			) / 10,
		})
	}

	return NearbyDriversResponse{
		Drivers: markers,
		Count:   len(markers),
	}
}

func markerID(
	secret string,
	driverID string,
	now time.Time,
) string {
	// Rotate public marker identifiers every 15 minutes.
	bucket := now.Unix() / int64((15 * time.Minute).Seconds())

	mac := hmac.New(
		sha256.New,
		[]byte(secret),
	)

	_, _ = fmt.Fprintf(mac, "%d:%s", bucket, driverID)

	digest := mac.Sum(nil)

	return base64.RawURLEncoding.EncodeToString(
		digest[:12],
	)
}
