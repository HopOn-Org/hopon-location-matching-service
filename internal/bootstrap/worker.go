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

	cfg, err := config.LoadWorker()
	if err != nil {
		return fmt.Errorf("load worker configuration: %w", err)
	}

	log := logger.New()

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

	geoIndexer, err := h3adapter.NewIndexer(
		cfg.H3Resolution,
	)
	if err != nil {
		return fmt.Errorf("initialize H3 indexer: %w", err)
	}

	stateRepo := redisadapter.NewDriverStateRepository(
		redisClient,
		cfg.RedisDriverTTL,
		cfg.GPSMaxAge, cfg.Offers.Enabled,
	)

	spatialRepo := redisadapter.NewSpatialIndexRepository(
		redisClient,
	)

	updateLocation := usecase.NewUpdateDriverLocation(
		geoIndexer,
		stateRepo,
		cfg.GPSMaxAge,
		cfg.GPSMaxFutureSkew,
	)

	setAvailability := usecase.NewSetDriverAvailability(
		stateRepo,
		cfg.GPSMaxAge,
		cfg.GPSMaxFutureSkew,
	)

	cleanupStale := usecase.NewCleanupStaleDrivers(
		spatialRepo,
		cfg.RedisDriverTTL,
		cfg.CleanupScanCount,
	)

	locationHandler := mqttadapter.NewLocationHandler(
		log,
		updateLocation,
	)

	availabilityHandler := mqttadapter.NewAvailabilityHandler(
		log,
		setAvailability,
	)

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

	cleanupWorker := scheduleradapter.NewCleanupWorker(
		log,
		cleanupStale,
		cfg.CleanupInterval,
	)

	workerCtx, stop := context.WithCancel(ctx)
	recoveryWorker := scheduleradapter.NewReservationRecoveryWorker(
		usecase.NewRecoverExpiredReservations(redisadapter.NewReservationRepository(redisClient), cfg.ReservationRecoveryBatchSize, cfg.ReservationMaxGPSAge),
		log, cfg.ReservationRecoveryInterval,
	)

	var dispatchErr error
	var wg sync.WaitGroup
	if cfg.Dispatch.Enabled {
		dw, e := dispatchWorker(redisClient, cfg.Offers, cfg.Dispatch, cfg.H3Resolution, log)
		if e != nil {
			stop()
			return e
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			dispatchErr = dw.Run(workerCtx)
			if dispatchErr != nil {
				log.Error("dispatch worker stopped", "error", dispatchErr)
				stop()
			}
		}()
	}
	wg.Add(2)
	if cfg.Offers.Enabled {
		offers, _ := newDriverOffers(redisClient, cfg.Offers)
		confirmationWorker := scheduleradapter.NewAssignmentConfirmationWorker(offers, log, cfg.Offers.RetryInterval)
		wg.Add(1)
		go func() { defer wg.Done(); confirmationWorker.Run(workerCtx) }()
	}

	go func() {
		defer wg.Done()
		cleanupWorker.Run(workerCtx)
	}()
	go func() {
		defer wg.Done()
		recoveryWorker.Run(workerCtx)
	}()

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

	subscriberErr := subscriber.Run(workerCtx)
	stop()
	wg.Wait()
	if dispatchErr != nil {
		return dispatchErr
	}
	return subscriberErr
}
