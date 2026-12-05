package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// wsPingInterval keeps idle connections alive through the reverse proxy, whose
// read timeout would otherwise close them during quiet periods.
const wsPingInterval = 30 * time.Second

// handleWS upgrades an authenticated request to a WebSocket and streams hints.
//
// The token is taken from the Authorization header, never a query parameter:
// query strings are recorded in access logs and browser history.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// The client is a native app, not a browser page, so no origin is sent;
		// accepting without an origin check is correct here and the request is
		// already authenticated.
		InsecureSkipVerify: true,
	})
	if err != nil {
		logErr(r, err)
		return
	}
	defer conn.CloseNow()

	// Drain control frames so pongs resolve Ping and peer disconnects cancel
	// the loop. A write-only socket never processes incoming ping/pong frames.
	ctx := conn.CloseRead(r.Context())

	hints, cancel := s.hub.Subscribe(p.SpaceID, p.UserID, p.SessionID)
	defer cancel()

	// hello announces the protocol version and the current event watermark, so
	// a client knows from which cursor to catch up.
	room, rerr := s.chat.LoadRoom(ctx, p.SpaceID, p.UserID)
	var latestSeq int64
	if rerr == nil {
		latestSeq = room.LatestSeq
	}
	minCursor, _ := s.sync.MinCursor(ctx, p.SpaceID)
	if err := writeWSJSON(ctx, conn, map[string]any{
		"type":             "hello",
		"protocol_version": 1,
		"server_time":      time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"latest_seq":       latestSeq,
		"min_event_cursor": minCursor,
	}); err != nil {
		return
	}

	// Keepalive pings also prove the peer is still there: a half-open TCP
	// connection would otherwise hold a slot indefinitely.
	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go func() {
		ticker := time.NewTicker(wsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(pingCtx, 15*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					conn.Close(websocket.StatusGoingAway, "ping timeout")
					return
				}
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case hint, open := <-hints:
			if !open {
				// The hub closed us, which happens when the session is revoked.
				conn.Close(websocket.StatusPolicyViolation, "session ended")
				return
			}
			if err := writeWSJSON(ctx, conn, hint); err != nil {
				return
			}
		}
	}
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	blob, err := json.Marshal(v)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, blob)
}

// This channel sends hints only; application writes use the HTTPS endpoints.
