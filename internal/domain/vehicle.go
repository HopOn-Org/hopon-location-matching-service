package domain

import (
	"fmt"
	"regexp"
)

type Vehicle struct {
	VehicleID        string `json:"vehicle_id"`
	VehicleType      string `json:"vehicle_type"`
	MatchingEligible bool   `json:"matching_eligible"`
}

var vehicleIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var vehicleTypePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}$`)

func (v Vehicle) Validate() error {
	if !vehicleIDPattern.MatchString(v.VehicleID) || !vehicleTypePattern.MatchString(v.VehicleType) {
		return fmt.Errorf("vehicle_id and uppercase vehicle_type are required")
	}
	return nil
}
