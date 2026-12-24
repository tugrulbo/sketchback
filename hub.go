package main

// Hub: sends events to the windows over SSE and asks an open window for the screen picture
// Claude wants (a picture is made only when asked for).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type Client struct {
	ID    string
	Board string
	ch    chan []byte
}

type Hub struct {
	mu      sync.Mutex
	clients map[*Client]struct{}
	pending map[string]chan []byte
}

var ErrNoBrowser error = phraseError("no Sketchback window is open")

func NewHub() *Hub {
	return &Hub{clients: map[*Client]struct{}{}, pending: map[string]chan []byte{}}
}

func sseData(ev any) []byte {
	return append(append([]byte("data: "), jsonBytes(ev)...), '\n', '\n')
}

// Broadcast: to everyone if board is empty, else to the clients that have that board open.
// A client whose queue fills up is cut off; the window connects again and loads the board from the start.
func (h *Hub) Broadcast(board string, ev any) {
	data := sseData(ev)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if board != "" && c.Board != board {
			continue
		}
		select {
		case c.ch <- data:
		default:
			delete(h.clients, c)
			close(c.ch)
		}
	}
}

// CloseWindows asks the windows of Sketchback (native/) to close and waits until they have saved their last edits.
// A window with unsaved code stays open, so the wait has an end.
func (h *Hub) CloseWindows(most time.Duration) {
	h.Broadcast("", Op{"type": "quit"})
	for end := time.Now().Add(most); time.Now().Before(end) && h.windows() > 0; {
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *Hub) windows() (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if strings.HasPrefix(c.ID, "native-") {
			n++
		}
	}
	return
}

func (h *Hub) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// OpenBoards are the boards open in the user's window.
func (h *Hub) OpenBoards() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for c := range h.clients {
		if c.Board != "" && !slices.Contains(out, c.Board) {
			out = append(out, c.Board)
		}
	}
	return out
}

func (h *Hub) ServeSSE(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 1500\n\n")
	fl.Flush()

	q := r.URL.Query()
	c := &Client{ID: q.Get("client"), Board: q.Get("board"), ch: make(chan []byte, 256)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
	}()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case d, ok := <-c.ch:
			if !ok {
				return
			}
			if _, err := w.Write(d); err != nil {
				return
			}
			fl.Flush()
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// RequestSnapshot asks a window for a PNG picture of the board and waits.
// extra: fields added to the request (e.g. region, size).
func (h *Hub) RequestSnapshot(ctx context.Context, board string, timeout time.Duration, extra Op) ([]byte, error) {
	h.mu.Lock()
	var target *Client
	for c := range h.clients {
		if c.Board == board {
			target = c
			break
		}
		if target == nil {
			target = c
		}
	}
	if target == nil {
		h.mu.Unlock()
		return nil, ErrNoBrowser
	}
	req := newID()
	ch := make(chan []byte, 1)
	h.pending[req] = ch
	msg := Op{"type": "snapshot", "board": board, "req": req}
	for k, v := range extra {
		msg[k] = v
	}
	select {
	case target.ch <- sseData(msg):
	default:
	}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.pending, req)
		h.mu.Unlock()
	}()
	select {
	case png := <-ch:
		return png, nil
	case <-time.After(timeout):
		return nil, errors.New("the window did not send the picture in time")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (h *Hub) Deliver(req string, png []byte) bool {
	h.mu.Lock()
	ch := h.pending[req]
	h.mu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- png:
	default:
	}
	return true
}
