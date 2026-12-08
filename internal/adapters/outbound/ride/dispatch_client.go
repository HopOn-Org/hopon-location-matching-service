package ride

import (
	"context"
	"fmt"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
	"io"
	"net/http"
	"net/url"
)

var _ ports.DispatchRideClient = (*AssignmentClient)(nil)

func (c *AssignmentClient) dispatchRequest(ctx context.Context, method, id, suffix string, result any) error {
	if c == nil || c.HTTP == nil || !safeServiceURL(c.BaseURL) || !safeServiceURL(c.TokenURL) || c.ClientID == "" || c.ClientSecret == "" || !domain.ValidInternalUUID(id) {
		return ErrAssignmentHTTP
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.token(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+"/internal/v1/rides/"+url.PathEscape(id)+suffix, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", id)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return fmt.Errorf(
				"dispatch request failed: method=%s path=%s error=%v: %w",
				method,
				suffix,
				err,
				ErrAssignmentHTTP,
			)
		}

		if resp.StatusCode == 401 && attempt == 0 {
			resp.Body.Close()
			c.mu.Lock()
			if c.accessToken == token {
				c.accessToken = ""
			}
			c.mu.Unlock()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("dispatch callback HTTP %d: %w", resp.StatusCode, ErrAssignmentHTTP)
		}

		if result != nil {
			err = decodeBody(resp.Body, result, 65536)
		} else {
			_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 65536))
		}

		if err != nil {
			err = fmt.Errorf(
				"dispatch response processing failed: method=%s path=%s status=%d: %w",
				method,
				suffix,
				resp.StatusCode,
				err,
			)
		}

		resp.Body.Close()
		return err
	}
	return ErrAssignmentHTTP
}

func (c *AssignmentClient) GetRideState(
	ctx context.Context,
	id string,
) (ports.DispatchRideState, error) {

	var s ports.DispatchRideState

	err := c.dispatchRequest(
		ctx,
		http.MethodGet,
		id,
		"/dispatch-state",
		&s,
	)

	if err != nil {
		return s, fmt.Errorf(
			"GetRideState failed for ride %s: %w",
			id,
			err,
		)
	}

	switch s.Status {

	case "SEARCHING", "CANCELLED", "NO_DRIVER_FOUND":
		return s, nil

	case "DRIVER_ASSIGNED", "DRIVER_ARRIVED",
		"IN_PROGRESS", "COMPLETED":

		if !domain.ValidInternalUUID(s.DriverID) {
			return s, fmt.Errorf(
				"GetRideState: invalid driver ID for ride %s: %w",
				id,
				ErrAssignmentHTTP,
			)
		}

		if !domain.ValidInternalUUID(s.VehicleID) {
			return s, fmt.Errorf(
				"GetRideState: invalid vehicle ID for ride %s: %w",
				id,
				ErrAssignmentHTTP,
			)
		}

		return s, nil

	default:
		return s, fmt.Errorf(
			"GetRideState: unexpected status %q for ride %s: %w",
			s.Status,
			id,
			ErrAssignmentHTTP,
		)
	}
}

func (c *AssignmentClient) MarkNoDriver(ctx context.Context, id string) error {
	var s struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := c.dispatchRequest(ctx, http.MethodPost, id, "/no-driver", &s); err != nil {
		return err
	}
	if s.ID != id || s.Status != "NO_DRIVER_FOUND" {
		return ErrAssignmentHTTP
	}
	return nil
}
