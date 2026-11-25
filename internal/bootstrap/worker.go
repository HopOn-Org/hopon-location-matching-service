package bootstrap

import (
	"context"
	"fmt"
	"sync"

	mqttadapter "hopon-location-matching-service/internal/adapters/inbound/mqtt"
	scheduleradapter "hopon-location-matching-service/internal/adapters/inbound/scheduler"
	h3adapter "hopon-location-matching-service/internal/adapters/outbound/h3"
	redisadapter "hopon-location-matching-service/internal/adapters/outbound/redis"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/platform/config"
	"hopon-location-matching-service/internal/platform/logger"
)

func RunWorker(ctx context.Context) error {

	// Load configuration.
	cfg, err := config.LoadWorker()
	if err != nil {
		return fmt.Errorf("load worker configuration: %w", err)
	}

	log := logger.New()

	// Initialize Redis connection.
	redisClient, err := redisadapter.NewClient(
		ctx,
		cfg.RedisURL,
	)
	if err != nil {
		return fmt.Errorf("initialize Redis: %w", err)
	}

	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Warn(
				"Failed to close Redis client",
				"error", err,
			)
		}
	}()

	log.Info("Redis connected successfully")

	// Initialize H3 adapter.
	geoIndexer, err := h3adapter.NewIndexer(
		cfg.H3Resolution,
	)
	if err != nil {
		return fmt.Errorf("initialize H3 indexer: %w", err)
	}

	// Initialize driver state repository.
	stateRepo := redisadapter.NewDriverStateRepository(
		redisClient,
		cfg.RedisDriverTTL,
		cfg.GPSMaxAge,
	)

	// Initialize spatial index repository.
	spatialRepo := redisadapter.NewSpatialIndexRepository(
		redisClient,
	)

	// Initialize location update use case.
	updateLocation := usecase.NewUpdateDriverLocation(
		geoIndexer,
		stateRepo,
		cfg.GPSMaxAge,
		cfg.GPSMaxFutureSkew,
	)

	// Initialize availability use case.
	setAvailability := usecase.NewSetDriverAvailability(
		stateRepo,
		cfg.GPSMaxAge,
		cfg.GPSMaxFutureSkew,
	)

	// Initialize stale driver cleanup use case.
	cleanupStale := usecase.NewCleanupStaleDrivers(
		spatialRepo,
		cfg.RedisDriverTTL,
		cfg.CleanupScanCount,
	)

	// Initialize MQTT location handler.
	locationHandler := mqttadapter.NewLocationHandler(
		log,
		updateLocation,
	)

	// Initialize MQTT availability handler.
	availabilityHandler := mqttadapter.NewAvailabilityHandler(
		log,
		setAvailability,
	)

	// Initialize MQTT subscriber.
	subscriber := mqttadapter.NewSubscriber(
		mqttadapter.Options{
			BrokerURL:         cfg.MQTTBrokerURL,
			ClientID:          cfg.MQTTClientID,
			Username:          cfg.MQTTUsername,
			Password:          cfg.MQTTPassword,
			LocationTopic:     cfg.MQTTLocationTopic,
			AvailabilityTopic: cfg.MQTTAvailabilityTopic,
		},
		log,
		locationHandler,
		availabilityHandler,
	)

	// Initialize cleanup worker.
	cleanupWorker := scheduleradapter.NewCleanupWorker(
		log,
		cleanupStale,
		cfg.CleanupInterval,
	)

	// Create a shared worker context.
	workerCtx, stop := context.WithCancel(ctx)

	var wg sync.WaitGroup
	wg.Add(1)

	// Run cleanup worker in the background.
	go func() {
		defer wg.Done()
		cleanupWorker.Run(workerCtx)
	}()

	// Stop cleanup worker before closing Redis.
	defer func() {
		stop()
		wg.Wait()
	}()

	log.Info(
		"Starting HopOn location worker",
		"h3_resolution", cfg.H3Resolution,
		"redis_driver_ttl", cfg.RedisDriverTTL.String(),
		"gps_max_age", cfg.GPSMaxAge.String(),
		"gps_max_future_skew", cfg.GPSMaxFutureSkew.String(),
		"cleanup_interval", cfg.CleanupInterval.String(),
		"cleanup_scan_count", cfg.CleanupScanCount,
	)

	// Start MQTT subscriber.
	return subscriber.Run(workerCtx)
}
