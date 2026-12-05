package chat

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"
)

// Hint is the notification pushed over the socket.
//
// It deliberately carries no message body: the socket tells a client *that*
// something changed, and the client fetches the change over HTTPS where it is
// applied in the same transactional way as everything else. A dropped socket
// therefore loses nothing.
type Hint struct {
	Type          string `json:"type"`
	EventID       int64  `json:"event_id"`
	EntityType    string `json:"entity_type"`
	EntityID      string `json:"entity_id"`
	EntityVersion int    `json:"entity_version"`
	Action        string `json:"action"`
	Seq           int64  `json:"seq,omitempty"`
	OccurredAt    string `json:"occurred_at"`
}

// Hub tracks connected clients and broadcasts hints to them.
//
// Delivery is best-effort by design: a subscriber with a full buffer loses the
// hint rather than blocking the sender, because the client will recover the
// change from the event log on its next poll or reconnect.
type Hub struct {
	mu       sync.RWMutex
	spaces   map[string]map[*subscriber]struct{}
	// sessionIndex lets a revoked session be disconnected immediately instead of
	// waiting for its next request.
	bySession map[string]*subscriber
}

type subscriber struct {
	spaceID   string
	userID    string
	sessionID string
	ch        chan Hint
	once      sync.Once
}

// bufferSize is how many hints a slow client may fall behind by.
const bufferSize = 32

// NewHub builds an empty hub.
func NewHub() *Hub {
	return &Hub{
		spaces:    map[string]map[*subscriber]struct{}{},
		bySession: map[string]*subscriber{},
	}
}

// Subscribe registers a client and returns its hint channel.
func (h *Hub) Subscribe(spaceID, userID, sessionID string) (<-chan Hint, func()) {
	sub := &subscriber{
		spaceID:   spaceID,
		userID:    userID,
		sessionID: sessionID,
		ch:        make(chan Hint, bufferSize),
	}
	h.mu.Lock()
	if h.spaces[spaceID] == nil {
		h.spaces[spaceID] = map[*subscriber]struct{}{}
	}
	h.spaces[spaceID][sub] = struct{}{}
	h.bySession[sessionID] = sub
	h.mu.Unlock()

	cancel := func() {
		h.mu.Lock()
		delete(h.spaces[spaceID], sub)
		if len(h.spaces[spaceID]) == 0 {
			delete(h.spaces, spaceID)
		}
		if h.bySession[sessionID] == sub {
			delete(h.bySession, sessionID)
		}
		h.mu.Unlock()
		sub.once.Do(func() { close(sub.ch) })
	}
	return sub.ch, cancel
}

// Broadcast delivers a hint to every client in a space.
//
// A full buffer is dropped for that one subscriber: the alternative is blocking
// the writer's transaction on a slow phone, which would stall everyone.
func (h *Hub) Broadcast(spaceID string, hint Hint) {
	if hint.OccurredAt == "" {
		hint.OccurredAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	}
	h.mu.RLock()
	subs := make([]*subscriber, 0, len(h.spaces[spaceID]))
	for s := range h.spaces[spaceID] {
		subs = append(subs, s)
	}
	h.mu.RUnlock()

	for _, s := range subs {
		select {
		case s.ch <- hint:
		default:
			// Dropped on purpose; the client will catch up from the log.
		}
	}
}

// DisconnectSession closes one session's connection.
//
// Used when a session is revoked or a member is disabled, so access stops at
// once rather than at the next token expiry.
func (h *Hub) DisconnectSession(sessionID string) bool {
	h.mu.Lock()
	sub, ok := h.bySession[sessionID]
	if ok {
		delete(h.bySession, sessionID)
		delete(h.spaces[sub.spaceID], sub)
	}
	h.mu.Unlock()
	if !ok {
		return false
	}
	sub.once.Do(func() { close(sub.ch) })
	return true
}

// DisconnectUser closes every connection belonging to a user.
func (h *Hub) DisconnectUser(userID string) int {
	h.mu.Lock()
	var victims []*subscriber
	for _, s := range h.spaces {
		for sub := range s {
			if sub.userID == userID {
				victims = append(victims, sub)
			}
		}
	}
	for _, sub := range victims {
		delete(h.spaces[sub.spaceID], sub)
		if h.bySession[sub.sessionID] == sub {
			delete(h.bySession, sub.sessionID)
		}
	}
	h.mu.Unlock()

	for _, sub := range victims {
		sub.once.Do(func() { close(sub.ch) })
	}
	return len(victims)
}

// Stats reports connection counts, for the owner-facing status view.
func (h *Hub) Stats() map[string]int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := map[string]int{}
	for spaceID, subs := range h.spaces {
		out[spaceID] = len(subs)
	}
	return out
}

// Publish reads the event log after a cursor and pushes a hint per event.
//
// Running this after the transaction commits means a crash in between leaves
// committed events unannounced — which is safe, because clients also poll and
// will find them.
func Publish(ctx context.Context, hub *Hub, events []broadcastable) {
	_ = ctx
	for _, e := range events {
		var payload struct {
			Seq int64 `json:"seq"`
		}
		_ = json.Unmarshal(e.Payload, &payload)
		hub.Broadcast(e.SpaceID, Hint{
			Type:          "event_hint",
			EventID:       e.EventID,
			EntityType:    e.EntityType,
			EntityID:      e.EntityID,
			EntityVersion: e.EntityVersion,
			Action:        e.Action,
			Seq:           payload.Seq,
		})
	}
}

// broadcastable is the minimum a caller must supply to publish a hint.
type broadcastable struct {
	SpaceID       string
	EventID       int64
	EntityType    string
	EntityID      string
	EntityVersion int
	Action        string
	Payload       json.RawMessage
}

// Notify is a convenience for the common single-event case.
func (h *Hub) Notify(spaceID, entityType, entityID, action string, version int, seq int64) {
	h.Broadcast(spaceID, Hint{
		Type:          "event_hint",
		EntityType:    entityType,
		EntityID:      entityID,
		EntityVersion: version,
		Action:        action,
		Seq:           seq,
	})
}

// LogDrop records a dropped hint at debug level.
func LogDrop(spaceID, entityID string) {
	log.Printf("hint dropped (slow client) space=%s entity=%s", spaceID, entityID)
}
