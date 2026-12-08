package identity

import (
	"context"
	"encoding/json"
	"hopon-location-matching-service/internal/domain"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDriverEligibilityUsesIdentityOwnershipAndApprovedVehicle(t *testing.T) {
	const driver = "11111111-1111-4111-8111-111111111111"
	const vehicle = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	allowed := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/drivers/me" || r.Header.Get("Authorization") != "Bearer driver-jwt" {
			t.Error("incorrect identity request")
		}
		json.NewEncoder(w).Encode(map[string]any{"driver": map[string]string{"id": driver}, "eligibility": map[string]any{"can_accept_rides": allowed, "eligible_vehicle_ids": []string{vehicle}}, "vehicles": []any{map[string]string{"id": vehicle, "driver_id": driver, "vehicle_type": "MINI"}}})
	}))
	defer server.Close()
	c := NewDriverEligibilityClient(server.URL)
	v, e := c.EligibleVehicle(context.Background(), "driver-jwt", driver, vehicle)
	if e != nil || !v.MatchingEligible || v.VehicleType != "MINI" {
		t.Fatal(e)
	}
	if _, e = c.EligibleVehicle(context.Background(), "driver-jwt", "other-driver", vehicle); e != domain.ErrOnlineForbidden {
		t.Fatal("other driver allowed")
	}
	if _, e = c.EligibleVehicle(context.Background(), "driver-jwt", driver, "other-vehicle"); e != domain.ErrOnlineForbidden {
		t.Fatal("other vehicle allowed")
	}
	allowed = false
	if _, e = c.EligibleVehicle(context.Background(), "driver-jwt", driver, vehicle); e != domain.ErrOnlineForbidden {
		t.Fatal("revoked approval allowed")
	}
}
