package websocket

import (
	"context"
	"hopon-location-matching-service/internal/adapters/inbound/http/dto"
	"hopon-location-matching-service/internal/adapters/inbound/http/handlers"
	"hopon-location-matching-service/internal/adapters/inbound/http/middleware"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/application/usecase"
	"math"
	"net/http"
	"time"

	ws "github.com/gorilla/websocket"
)

type Handler struct {
	ctx                  context.Context
	hub                  *Hub
	search               handlers.NearbySearcher
	cover                ports.GeoCellCoverer
	secret               string
	maxRadius            float64
	maxCells, maxResults int
	slots                chan struct{}
}

func NewHandler(ctx context.Context, hub *Hub, search handlers.NearbySearcher, cover ports.GeoCellCoverer, secret string, radius float64, cells, results int) *Handler {
	return &Handler{ctx: ctx, hub: hub, search: search, cover: cover, secret: secret, maxRadius: radius, maxCells: cells, maxResults: results, slots: make(chan struct{}, 1000)}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := middleware.ClaimsFromContext(r.Context())
	if !ok || claims.ExpiresAt == nil || time.Until(claims.ExpiresAt.Time) <= 0 {
		http.Error(w, "unauthorized", 401)
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		http.Error(w, "live connections full", 503)
		return
	}

	upgrader := ws.Upgrader{HandshakeTimeout: 5 * time.Second}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithDeadline(h.ctx, claims.ExpiresAt.Time)
	defer cancel()

	go func() { <-ctx.Done(); conn.Close() }()
	requests := make(chan subscription, 1)

	go readSubscriptions(ctx, cancel, conn, requests)
	changed := make(chan struct{}, 1)
	defer h.hub.remove(changed)

	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	var current *subscription
	markers := map[string]dto.DriverMarker{}
	dirty := false
	lastRefresh := time.Time{}
	write := func(v any) error {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteJSON(v)
	}

	refresh := func(snapshot bool) error {
		result, err := h.search.Execute(ctx, usecase.FindNearbyDriversInput{Point: current.point(), RadiusMeters: current.Radius, Limit: h.maxResults})
		if err != nil {
			_ = write(map[string]string{"type": "error", "message": "nearby search temporarily unavailable"})
			return err
		}
		response := dto.NewNearbyDriversResponse(result.Drivers, h.secret, time.Now().UTC())
		next := make(map[string]dto.DriverMarker, len(response.Drivers))
		for _, m := range response.Drivers {
			next[m.MarkerID] = m
		}
		if snapshot {
			if err := write(struct {
				Type    string             `json:"type"`
				Drivers []dto.DriverMarker `json:"drivers"`
			}{"subscribed", response.Drivers}); err != nil {
				return err
			}
		} else {
			for id := range markers {
				if _, ok := next[id]; !ok {
					if err := write(map[string]string{"type": "driver_removed", "marker_id": id}); err != nil {
						return err
					}
				}
			}
			for id, m := range next {
				old, exists := markers[id]
				if !exists || old.Latitude != m.Latitude || old.Longitude != m.Longitude || old.VehicleType != m.VehicleType {
					if err := write(struct {
						Type        string  `json:"type"`
						MarkerID    string  `json:"marker_id"`
						VehicleType string  `json:"vehicle_type"`
						Latitude    float64 `json:"latitude"`
						Longitude   float64 `json:"longitude"`
					}{"driver_location_updated", id, m.VehicleType, m.Latitude, m.Longitude}); err != nil {
						return err
					}
				}
			}
		}
		markers = next
		return nil
	}

	for {
		select {
		case <-ctx.Done():
			return
		case s := <-requests:
			if s.Type != "subscribe" || s.Latitude == nil || s.Longitude == nil || s.point().Validate() != nil || math.IsNaN(s.Radius) || math.IsInf(s.Radius, 0) || s.Radius <= 0 || s.Radius > h.maxRadius {
				if write(map[string]string{"type": "error", "message": "invalid subscription"}) != nil {
					return
				}
				continue
			}
			cells, err := h.cover.CoveringCells(s.point(), s.Radius, h.maxCells)
			if err != nil {
				if write(map[string]string{"type": "error", "message": "invalid subscription area"}) != nil {
					return
				}
				continue
			}
			h.hub.subscribe(changed, cells)
			current = &s
			if refresh(true) != nil {
				return
			}
			lastRefresh = time.Now()
			dirty = false
		case <-changed:
			dirty = true
		case now := <-tick.C:
			if current != nil && (dirty || now.Sub(lastRefresh) >= 5*time.Second) {
				if refresh(false) != nil {
					return
				}
				lastRefresh = now
				dirty = false
			}
		case <-ping.C:
			if conn.WriteControl(ws.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		}
	}
}
