package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestIdleWebSocketSurvivesMultipleHeartbeats(t *testing.T) {
	a := newFeatureAPI(t)
	owner := a.bootstrap()
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, strings.Replace(a.server.URL, "http://", "ws://", 1)+"/api/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + owner}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if _, _, err = c.Read(ctx); err != nil {
		t.Fatal("hello:", err)
	}
	peer := c.CloseRead(ctx)
	select {
	case <-peer.Done():
		t.Fatal("idle socket disconnected before two heartbeats:", peer.Err())
	case <-time.After(65 * time.Second):
	}
	probe, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if err = c.Ping(probe); err != nil {
		t.Fatal("server did not consume ping/pong frames:", err)
	}
}
