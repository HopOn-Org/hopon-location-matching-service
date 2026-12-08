package identity

import (
	"context"
	"encoding/json"
	"hopon-location-matching-service/internal/domain"
	"io"
	"net/http"
	"strings"
	"time"
)

type DriverEligibilityClient struct {
	BaseURL string
	HTTP    *http.Client
}

func NewDriverEligibilityClient(base string) *DriverEligibilityClient {
	return &DriverEligibilityClient{BaseURL: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *DriverEligibilityClient) EligibleVehicle(ctx context.Context, token, driver, vehicle string) (domain.Vehicle, error) {
	var empty domain.Vehicle
	if c == nil || c.HTTP == nil || token == "" {
		return empty, domain.ErrOnlineUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.BaseURL+"/api/v1/drivers/me", nil)
	if err != nil {
		return empty, domain.ErrOnlineUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return empty, domain.ErrOnlineUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return empty, domain.ErrOnlineForbidden
	}
	if resp.StatusCode != 200 {
		return empty, domain.ErrOnlineUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 262145))
	if err != nil || len(data) > 262144 {
		return empty, domain.ErrOnlineUnavailable
	}
	var p struct {
		Driver struct {
			ID string `json:"id"`
		} `json:"driver"`
		Eligibility struct {
			Can bool     `json:"can_accept_rides"`
			IDs []string `json:"eligible_vehicle_ids"`
		} `json:"eligibility"`
		Vehicles []struct {
			ID       string `json:"id"`
			DriverID string `json:"driver_id"`
			Type     string `json:"vehicle_type"`
		} `json:"vehicles"`
	}
	if json.Unmarshal(data, &p) != nil {
		return empty, domain.ErrOnlineUnavailable
	}
	if p.Driver.ID != driver || !p.Eligibility.Can {
		return empty, domain.ErrOnlineForbidden
	}
	eligible := false
	for _, id := range p.Eligibility.IDs {
		if id == vehicle {
			eligible = true
		}
	}
	if !eligible {
		return empty, domain.ErrOnlineForbidden
	}
	for _, v := range p.Vehicles {
		if v.ID == vehicle && v.DriverID == driver {
			result := domain.Vehicle{VehicleID: v.ID, VehicleType: v.Type, MatchingEligible: true}
			if result.Validate() != nil {
				return empty, domain.ErrOnlineUnavailable
			}
			return result, nil
		}
	}
	return empty, domain.ErrOnlineForbidden
}
