package domain

import "errors"

var (
	ErrStaleEvent   = errors.New("stale or duplicate event")
	ErrDriverOnRide = errors.New("driver availability is managed by an active ride")
)
