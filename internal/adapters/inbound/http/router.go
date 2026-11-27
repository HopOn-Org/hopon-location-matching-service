package http

import (
	"net/http"

	"hopon-location-matching-service/internal/adapters/inbound/http/handlers"
	"hopon-location-matching-service/internal/adapters/inbound/http/middleware"
	"hopon-location-matching-service/internal/platform/auth"
)

func NewRouter(
	locationHandler *handlers.LocationHandler,
	healthHandler *handlers.HealthHandler,
	validator *auth.Validator,
) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc(
		"GET /health",
		healthHandler.Health,
	)

	mux.HandleFunc(
		"GET /ready",
		healthHandler.Ready,
	)

	protectedNearby := middleware.Authenticate(validator)(
		middleware.RequireRole("PASSENGER")(
			http.HandlerFunc(
				locationHandler.GetNearbyDrivers,
			),
		),
	)

	mux.Handle(
		"GET /api/v1/drivers/nearby",
		protectedNearby,
	)

	return mux
}
