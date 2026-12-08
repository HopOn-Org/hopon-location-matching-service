package scheduler

import (
	"context"
	"errors"
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/application/usecase"
	"hopon-location-matching-service/internal/domain"
	"log/slog"
	"strings"
	"time"
)

const (
	dispatchWorkerStream = "hopon:dispatch:events"
	dispatchWorkerGroup  = "hopon-dispatch-workers"
)

type DispatchWorker struct {
	Redis      *goredis.Client
	Store      ports.DispatchStore
	Dispatch   *usecase.DispatchRides
	Logger     *slog.Logger
	ConsumerID string
}

func NewDispatchWorker(c *goredis.Client, s ports.DispatchStore, u *usecase.DispatchRides, l *slog.Logger, id string) *DispatchWorker {
	if l == nil {
		l = slog.Default()
	}
	return &DispatchWorker{c, s, u, l, id}
}

var acknowledgeDispatch = goredis.NewScript(`redis.call("XACK",KEYS[1],ARGV[1],ARGV[2]);return redis.call("XDEL",KEYS[1],ARGV[2])`)

func (w *DispatchWorker) process(ctx context.Context, id string) error {
	token, ok, err := w.Store.Acquire(ctx, id, 45*time.Second)
	if err != nil || !ok {
		return err
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := w.Store.Unlock(c, id, token); err != nil {
			w.Logger.Error("dispatch unlock failed", "error", err)
		}
	}()
	run, cancel := context.WithTimeout(ports.WithDispatchLease(ctx, id, token), 25*time.Second)
	defer cancel()
	if err := w.Dispatch.Process(run, id); err != nil {
		w.Logger.Error("dispatch reconciliation failed", "ride_id", id, "error", err)
		c, stop := context.WithTimeout(ports.WithDispatchLease(context.WithoutCancel(ctx), id, token), 3*time.Second)
		defer stop()
		return w.Store.ScheduleAfter(c, id, 3*time.Second)
	}
	return nil
}
func (w *DispatchWorker) message(ctx context.Context, m goredis.XMessage) {
	id, ok := m.Values["ride_id"].(string)
	if !ok || !domain.ValidInternalUUID(id) {
		// Retain poison messages for inspection without blocking all future work.
		if err := w.Redis.XAdd(ctx, &goredis.XAddArgs{Stream: "hopon:dispatch:dead-letter", MaxLen: 1000, Approx: true, Values: map[string]any{"message_id": m.ID, "reason": "invalid ride_id"}}).Err(); err != nil {
			return
		}
	} else if err := w.process(ctx, id); err != nil {
		return
	}
	if err := acknowledgeDispatch.Run(ctx, w.Redis, []string{dispatchWorkerStream}, dispatchWorkerGroup, m.ID).Err(); err != nil {
		w.Logger.Error("dispatch acknowledgment failed", "error", err)
	}
}
func (w *DispatchWorker) Run(ctx context.Context) error {
	if w == nil || w.Redis == nil || w.Store == nil || w.Dispatch == nil || w.ConsumerID == "" {
		return fmt.Errorf("dispatch worker not configured")
	}
	if err := w.Redis.XGroupCreateMkStream(ctx, dispatchWorkerStream, dispatchWorkerGroup, "0").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	cursor := "0-0"
	nextClaim := time.Time{}
	for ctx.Err() == nil {
		ids, err := w.Store.Due(ctx, 20)
		if err != nil {
			w.Logger.Error("read due dispatches", "error", err)
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return nil
			}
			if err := w.process(ctx, id); err != nil {
				w.Logger.Error("process due dispatch", "error", err)
			}
		}
		if !time.Now().Before(nextClaim) {
			messages, next, err := w.Redis.XAutoClaim(ctx, &goredis.XAutoClaimArgs{Stream: dispatchWorkerStream, Group: dispatchWorkerGroup, Consumer: w.ConsumerID, MinIdle: 45 * time.Second, Start: cursor, Count: 20}).Result()
			if err == nil {
				cursor = next
				if cursor == "" {
					cursor = "0-0"
				}
				for _, m := range messages {
					w.message(ctx, m)
				}
			} else {
				w.Logger.Error("reclaim dispatch events", "error", err)
			}
			nextClaim = time.Now().Add(10 * time.Second)
		}
		streams, err := w.Redis.XReadGroup(ctx, &goredis.XReadGroupArgs{Group: dispatchWorkerGroup, Consumer: w.ConsumerID, Streams: []string{dispatchWorkerStream, ">"}, Count: 10, Block: time.Second}).Result()
		if errors.Is(err, goredis.Nil) {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.Logger.Error("read dispatch events", "error", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
			continue
		}
		for _, s := range streams {
			for _, m := range s.Messages {
				w.message(ctx, m)
			}
		}
	}
	return nil
}
