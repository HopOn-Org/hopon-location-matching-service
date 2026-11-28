package websocket

import (
	"hopon-location-matching-service/internal/domain"
	"testing"
)

func TestHubRoutesOldAndNewCells(t *testing.T) {
	hub := NewHub()
	old, next, unrelated := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	hub.subscribe(old, []domain.Cell{{ID: "old"}})
	hub.subscribe(next, []domain.Cell{{ID: "next"}})
	hub.subscribe(unrelated, []domain.Cell{{ID: "elsewhere"}})
	hub.notify("next", "old")
	for _, ch := range []chan struct{}{old, next} {
		select {
		case <-ch:
		default:
			t.Fatal("interested subscriber missed update")
		}
	}
	select {
	case <-unrelated:
		t.Fatal("unrelated subscriber received update")
	default:
	}
	// Replacing a subscription removes its old geographic coverage.
	hub.subscribe(old, []domain.Cell{{ID: "elsewhere"}})
	hub.remove(next)
	hub.notify("next", "old")
	for _, ch := range []chan struct{}{old, next} {
		select {
		case <-ch:
			t.Fatal("removed subscription received update")
		default:
		}
	}
}

func TestHubCoalescesSlowSubscriber(t *testing.T) {
	hub := NewHub()
	slow, fast := make(chan struct{}, 1), make(chan struct{}, 1)
	hub.subscribe(slow, []domain.Cell{{ID: "cell"}})
	hub.subscribe(fast, []domain.Cell{{ID: "cell"}})
	for i := 0; i < 100; i++ {
		hub.notify("cell", "")
	}
	if len(slow) != 1 || len(fast) != 1 {
		t.Fatal("notifications should be coalesced without blocking")
	}
}
