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
	liveHandlers ...http.Handler,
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
	if len(liveHandlers) > 0 {
		mux.Handle("GET /api/v1/drivers/live", middleware.Authenticate(validator)(
			middleware.RequireRole("PASSENGER")(liveHandlers[0]),
		))
	}

	if len(liveHandlers) > 1 && liveHandlers[1] != nil {
		mux.Handle("GET /ws/v1/driver/offers", liveHandlers[1])
	}
	return mux
}
