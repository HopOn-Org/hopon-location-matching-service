package websocket

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"time"

	ws "github.com/gorilla/websocket"
)

func readSubscriptions(ctx context.Context, cancel context.CancelFunc, conn *ws.Conn, requests chan<- subscription) {
	defer cancel()
	conn.SetReadLimit(1024)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(60 * time.Second)) })
	last := time.Time{}
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != ws.TextMessage || time.Since(last) < time.Second {
			return
		}

		last = time.Now()
		var s subscription
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&s) != nil || decoder.Decode(new(any)) != io.EOF {
			return
		}

		select {
			case requests <- s:
			case <-ctx.Done():
			return
		}
	}
}
