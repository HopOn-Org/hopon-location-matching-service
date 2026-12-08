package domain

import (
	"errors"
	"time"
)

var (
	ErrOnlineInvalid     = errors.New("invalid driver online request")
	ErrOnlineForbidden   = errors.New("driver or vehicle is not eligible")
	ErrOnlineConflict    = errors.New("driver online session changed")
	ErrOnlineUnavailable = errors.New("online authorization unavailable")
)

// DriverOnlineSession contains authorization, never passenger-visible data.
type DriverOnlineSession struct {
	DriverID    string             `json:"driver_id"`
	VehicleID   string             `json:"vehicle_id"`
	VehicleType string             `json:"vehicle_type"`
	SessionID   string             `json:"online_session_id"`
	Status      DriverAvailability `json:"status"`
	ExpiresAt   time.Time          `json:"-"`
}
type DriverOnlineResponse struct {
	DriverOnlineSession
	MQTT DriverMQTTCredentials `json:"mqtt"`
}
type DriverMQTTCredentials struct {
	URL       string    `json:"url"`
	ClientID  string    `json:"client_id"`
	Username  string    `json:"username"`
	Password  string    `json:"password"`
	ExpiresAt time.Time `json:"expires_at"`
}
