package bootstrap

import (
	"context"
	"fmt"
	wsadapter "hopon-location-matching-service/internal/adapters/inbound/websocket"
	"net"

	httpadapter "hopon-location-matching-service/internal/adapters/inbound/http"
	"hopon-location-matching-service/internal/adapters/inbound/http/handlers"
	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/platform/auth"
	"hopon-location-matching-service/internal/platform/config"
	"hopon-location-matching-service/internal/platform/logger"
	"hopon-location-matching-service/internal/platform/server"
)

func RunAPI(ctx context.Context) error {
	cfg, err := config.LoadAPI()
	if err != nil {
		return fmt.Errorf("load API config: %w", err)
	}

	log := logger.New()

	// 1. Connect to Redis.
	redisClient, err := redisadapter.NewClient(
		ctx,
		cfg.RedisURL,
	)
	if err != nil {
		return fmt.Errorf("connect Redis: %w", err)
	}
	defer redisClient.Close()

	log.Info("Redis connected")

	// 2. Initialize H3.
	geoIndexer, err := h3adapter.NewIndexer(
		cfg.H3Resolution,
	)
	if err != nil {
		return fmt.Errorf("initialize H3: %w", err)
	}

	// 3. Initialize Redis query adapter.
	nearbyReader := redisadapter.NewNearbyDriverReader(
		redisClient,
	)

	// 4. Initialize existing application use case.
	findNearby := usecase.NewFindNearbyDrivers(
		geoIndexer,
		nearbyReader,
		usecase.NearbySearchConfig{
			MaxRadiusMeters: cfg.SearchMaxRadiusMeters,
			MaxCells:        cfg.SearchMaxCells,
			MaxCandidates:   cfg.SearchMaxCandidates,
			MaxResults:      cfg.SearchMaxResults,
			Freshness:       cfg.SearchFreshness,
			QueryTimeout:    cfg.SearchTimeout,
		},
	)

	// 5. Initialize Keycloak JWT validator.
	jwksCtx, stopJWKS := context.WithCancel(ctx)
	defer stopJWKS()

	validator, err := auth.NewValidator(
		jwksCtx,
		cfg.KeycloakIssuer,
		cfg.KeycloakJWKSURL,
		cfg.KeycloakAudience,
		cfg.KeycloakClientID,
	)
	if err != nil {
		return fmt.Errorf(
			"initialize Keycloak JWT validator: %w",
			err,
		)
	}

	log.Info("Keycloak JWT validator initialized")

	// 6. Initialize HTTP handlers.
	locationHandler := handlers.NewLocationHandler(
		findNearby,
		log,
		cfg.MarkerSecret,
		cfg.SearchMaxRadiusMeters,
		cfg.SearchMaxResults,
	)

	healthHandler := handlers.NewHealthHandler(
		redisClient,
	)

	// 7. Register routes and middleware.
	liveCtx, stopLive := context.WithCancel(ctx)
	defer stopLive()
	changes := redisClient.Subscribe(liveCtx, "hopon:driver:changes")
	defer changes.Close()
	if _, err := changes.Receive(liveCtx); err != nil {
		return fmt.Errorf("subscribe driver changes: %w", err)
	}
	hub := wsadapter.NewHub()
	go hub.Run(liveCtx, changes)
	liveHandler := wsadapter.NewHandler(liveCtx, hub, findNearby, geoIndexer,
		cfg.MarkerSecret, cfg.SearchMaxRadiusMeters, cfg.SearchMaxCells, cfg.SearchMaxResults)
	router := httpadapter.NewRouter(
		locationHandler,
		healthHandler,
		validator,
		liveHandler,
	)

	// 8. Create and start the HTTP server.
	address := net.JoinHostPort("", cfg.Port)

	httpServer := server.NewHTTPServer(
		address,
		router,
	)

	log.Info(
		"Starting HopOn Location API",
		"address", address,
	)

	return runHTTPServer(
		ctx,
		httpServer,
		cfg.ShutdownTimeout,
	)
}
