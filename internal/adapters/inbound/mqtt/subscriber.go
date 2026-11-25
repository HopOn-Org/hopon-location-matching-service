package mqtt

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

type Options struct {
	BrokerURL         string
	ClientID          string
	Username          string
	Password          string
	LocationTopic     string
	AvailabilityTopic string
}

type Subscriber struct {
	options             Options
	logger              *slog.Logger
	locationHandler     *LocationHandler
	availabilityHandler *AvailabilityHandler
}

func NewSubscriber(
	options Options,
	logger *slog.Logger,
	locationHandler *LocationHandler,
	availabilityHandler *AvailabilityHandler,
) *Subscriber {
	return &Subscriber{
		options:             options,
		logger:              logger,
		locationHandler:     locationHandler,
		availabilityHandler: availabilityHandler,
	}
}

func (s *Subscriber) Run(ctx context.Context) error {
	opts := paho.NewClientOptions()

	opts.AddBroker(s.options.BrokerURL)
	opts.SetClientID(s.options.ClientID)
	opts.SetUsername(s.options.Username)
	opts.SetPassword(s.options.Password)

	opts.SetAutoReconnect(true)
	opts.SetCleanSession(true)
	opts.SetOrderMatters(false)
	opts.SetConnectTimeout(5 * time.Second)
	opts.SetMaxReconnectInterval(10 * time.Second)
	opts.SetKeepAlive(30 * time.Second)

	opts.SetOnConnectHandler(func(client paho.Client) {
		s.logger.Info("MQTT connected")

		topics := map[string]byte{
			s.options.LocationTopic:     1,
			s.options.AvailabilityTopic: 1,
		}

		token := client.SubscribeMultiple(
			topics,
			func(_ paho.Client, msg paho.Message) {
				// Retained location/status messages must not
				// restore old state after a subscription.
				if msg.Retained() {
					s.logger.Warn(
						"Ignoring retained MQTT event",
						"topic", msg.Topic(),
					)
					return
				}

				switch {
				case strings.HasSuffix(
					msg.Topic(), "/location",
				):
					s.locationHandler.Handle(
						ctx,
						msg.Topic(),
						msg.Payload(),
					)

				case strings.HasSuffix(
					msg.Topic(), "/availability",
				):
					s.availabilityHandler.Handle(
						ctx,
						msg.Topic(),
						msg.Payload(),
					)
				}
			},
		)

		if !token.WaitTimeout(10 * time.Second) {
			s.logger.Error("MQTT subscription timeout")
			return
		}

		if err := token.Error(); err != nil {
			s.logger.Error(
				"MQTT subscription failed",
				"error", err,
			)
			return
		}

		s.logger.Info(
			"MQTT subscriptions active",
			"location_topic", s.options.LocationTopic,
			"availability_topic", s.options.AvailabilityTopic,
		)
	})

	opts.SetConnectionLostHandler(
		func(_ paho.Client, err error) {
			s.logger.Warn(
				"MQTT connection lost",
				"error", err,
			)
		},
	)

	client := paho.NewClient(opts)
	token := client.Connect()

	if !token.WaitTimeout(10 * time.Second) {
		client.Disconnect(250)
		return fmt.Errorf("MQTT connection timeout")
	}

	if err := token.Error(); err != nil {
		client.Disconnect(250)
		return fmt.Errorf("MQTT connection failed: %w", err)
	}

	<-ctx.Done()

	s.logger.Info("Disconnecting MQTT worker")
	client.Disconnect(1000)

	return nil
}
