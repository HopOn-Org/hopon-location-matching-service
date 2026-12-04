package mqtt

import (
	"testing"
)

func TestVehicleMetadata(t *testing.T) {
	for _, id := range []string{`456`, `"456"`} {
		payload := []byte(`{"latitude":6.9,"longitude":79.8,"recorded_at_ms":123,"vehicle_id":` + id + `,"vehicle_type":"MINI","matching_eligible":false}`)
		input, err := ParseLocationMessage("hopon/drivers/123/location", payload)
		if err != nil || input.Vehicle.VehicleID != "456" || input.Vehicle.VehicleType != "MINI" || input.Vehicle.MatchingEligible {
			t.Fatalf("metadata not parsed: %+v %v", input, err)
		}
	}
	for _, fields := range []string{``, `,"vehicle_id":456,"vehicle_type":"MINI"`, `,"vehicle_id":456,"vehicle_type":"mini","matching_eligible":true`} {
		if _, err := ParseLocationMessage("hopon/drivers/123/location", []byte(`{"latitude":6.9,"longitude":79.8,"recorded_at_ms":123`+fields+`}`)); err == nil {
			t.Fatal("invalid vehicle metadata accepted")
		}
	}
	input, err := parseAvailabilityMessage("hopon/drivers/123/availability", []byte(`{"status":"OFFLINE","event_at_ms":123,"vehicle_id":456,"vehicle_type":"TUK","matching_eligible":true}`))
	if err != nil || input.Vehicle.VehicleType != "TUK" {
		t.Fatalf("availability metadata missing: %+v %v", input, err)
	}
}
