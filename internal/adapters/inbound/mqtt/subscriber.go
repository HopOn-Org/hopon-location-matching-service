package mqtt

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

type Options struct {
	BrokerURL string
	ClientID  string
	Username  string
	Password  string
	Topic     string
}

type Subscriber struct {
	options Options
	logger  *slog.Logger
	handler *LocationHandler
}

func NewSubscriber(
	options Options,
	logger *slog.Logger,
	handler *LocationHandler,
) *Subscriber {
	return &Subscriber{
		options: options,
		logger:  logger,
		handler: handler,
	}
}

func (s *Subscriber) Run(ctx context.Context) error {
	opts := paho.NewClientOptions()

	opts.AddBroker(s.options.BrokerURL)
	opts.SetClientID(s.options.ClientID)
	opts.SetUsername(s.options.Username)
	opts.SetPassword(s.options.Password)

	opts.SetAutoReconnect(true)
	opts.SetConnectTimeout(5 * time.Second)
	opts.SetMaxReconnectInterval(10 * time.Second)
	opts.SetKeepAlive(30 * time.Second)
	opts.SetOrderMatters(false)

	opts.SetOnConnectHandler(func(client paho.Client) {
		s.logger.Info("MQTT connected",
			"broker", s.options.BrokerURL,
		)

		token := client.Subscribe(
			s.options.Topic,
			1,
			func(_ paho.Client, msg paho.Message) {
				s.handler.Handle(
					ctx,
					msg.Topic(),
					msg.Payload(),
				)
			},
		)

		if !token.WaitTimeout(10 * time.Second) {
			s.logger.Error("MQTT subscription timeout")
			return
		}

		if err := token.Error(); err != nil {
			s.logger.Error("MQTT subscription failed",
				"error", err,
			)
			return
		}

		s.logger.Info("MQTT subscribed",
			"topic", s.options.Topic,
		)
	})

	opts.SetConnectionLostHandler(
		func(_ paho.Client, err error) {
			s.logger.Warn("MQTT connection lost",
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

	// Keep the worker running until shutdown.
	<-ctx.Done()

	s.logger.Info("Disconnecting MQTT client")
	client.Disconnect(1000)

	return nil
}
