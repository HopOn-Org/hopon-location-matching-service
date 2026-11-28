package websocket

import (
	"context"
	"encoding/json"
	"hopon-location-matching-service/internal/domain"
	"sync"

	goredis "github.com/redis/go-redis/v9"
)

type Hub struct {
	mu      sync.Mutex
	clients map[chan struct{}]map[string]bool
}

func NewHub() *Hub { return &Hub{clients: make(map[chan struct{}]map[string]bool)} }

func (h *Hub) subscribe(ch chan struct{}, cells []domain.Cell) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := make(map[string]bool, len(cells))
	for _, cell := range cells {
		set[cell.ID] = true
	}
	h.clients[ch] = set
}

func (h *Hub) remove(ch chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, ch)
}

func (h *Hub) notify(cell, previous string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, cells := range h.clients {
		if cells[cell] || cells[previous] {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

func (h *Hub) Run(ctx context.Context, sub *goredis.PubSub) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-sub.Channel():
			if !ok {
				return
			}
			var event struct {
				Cell     string `json:"h3_cell"`
				Previous string `json:"previous_h3_cell"`
			}
			if json.Unmarshal([]byte(msg.Payload), &event) == nil {
				h.notify(event.Cell, event.Previous)
			}
		}
	}
}
