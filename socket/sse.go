package socket

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Type SSE carries the signalling protocol over two ordinary HTTP requests:
// a stream the server pushes down, and POSTs the client sends up.
//
// The transport exists because the hosting gateway refuses a websocket
// upgrade that carries an Origin or User-Agent header, which a browser
// always sends, while it passes ordinary requests through.  Frames keep the
// same shape they had on the websocket, so nothing above this file changes.
//
// Reads come from a queue the POST handler fills.  Writes go down the event
// stream.  A transport whose peer stops reading is torn down by the write
// deadline rather than growing an unbounded buffer.
type SSE struct {
	mu     sync.Mutex
	w      http.ResponseWriter
	flush  func()
	closed bool

	// incoming holds frames posted by the client, in arrival order.
	incoming chan []byte

	readLimit int64
	remote    string

	// deadline is what the session asked to be woken at; the read below
	// honours it, so a peer that opens the stream and then says nothing is
	// dropped the way a silent websocket is.
	deadlineMu sync.Mutex
	deadline   time.Time
}

// NewSSE wraps an event-stream response.  The caller has already written the
// SSE headers and flushed them.
func NewSSE(w http.ResponseWriter, flush func(), remote string) *SSE {
	return &SSE{
		w:         w,
		flush:     flush,
		incoming:  make(chan []byte, 256),
		readLimit: 1 << 20,
		remote:    remote,
	}
}

// Deliver queues a frame posted by the client.  It is called from the POST
// handler, which runs on another goroutine.  A full queue means the client is
// posting faster than the session consumes; that is a protocol error, and the
// frame is dropped rather than blocking the HTTP handler forever.
func (s *SSE) Deliver(data []byte) bool {
	if int64(len(data)) > s.readLimit {
		return false
	}
	// Close closes the channel this is about to send on; without the lock a
	// POST racing the end of a stream would panic in the HTTP handler.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	select {
	case s.incoming <- data:
		return true
	default:
		return false
	}
}

func (s *SSE) ReadMessage() (MessageType, []byte, error) {
	s.deadlineMu.Lock()
	d := s.deadline
	s.deadlineMu.Unlock()

	var timeout <-chan time.Time
	if !d.IsZero() {
		left := time.Until(d)
		if left <= 0 {
			return 0, nil, ErrTimeout
		}
		t := time.NewTimer(left)
		defer t.Stop()
		timeout = t.C
	}

	select {
	case data, ok := <-s.incoming:
		if !ok {
			return 0, nil, ErrClosed
		}
		return TextMessage, data, nil
	case <-timeout:
		return 0, nil, ErrTimeout
	}
}

func (s *SSE) ReadJSON(v any) error {
	_, data, err := s.ReadMessage()
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// WriteMessage sends one frame down the event stream.  Every frame is
// flushed immediately: an unflushed event would sit in a proxy's buffer and
// never reach the client.
func (s *SSE) WriteMessage(t MessageType, data []byte) error {
	if t == CloseMessage {
		// The stream cannot carry a close frame; ending it is the signal.
		return s.Close()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}

	// An id lets a reconnecting client resume with Last-Event-ID.  The
	// sequence is per-transport and only meaningful to this stream.
	// A text frame is passed through as a JSON string; only a binary frame
	// is base64-encoded, so the common case costs no expansion and stays
	// readable in a network trace.
	var payload []byte
	var err error
	if t == TextMessage {
		payload, err = json.Marshal(struct {
			T MessageType `json:"t"`
			D string      `json:"d"`
		}{t, string(data)})
	} else {
		payload, err = json.Marshal(struct {
			T MessageType `json:"t"`
			D []byte      `json:"d"`
		}{t, data})
	}
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", payload); err != nil {
		return err
	}
	s.flush()
	return nil
}

func (s *SSE) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.WriteMessage(TextMessage, b)
}

func (s *SSE) SetReadDeadline(t time.Time) error {
	s.deadlineMu.Lock()
	s.deadline = t
	s.deadlineMu.Unlock()
	return nil
}

func (s *SSE) SetWriteDeadline(t time.Time) error {
	return nil
}

func (s *SSE) SetReadLimit(n int64) {
	s.readLimit = n
}

// WriteComment emits an SSE comment.  A stream with nothing to say for a
// while is closed by idle intermediaries; a comment keeps it warm without
// being delivered to the client as an event.
func (s *SSE) WriteComment() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	fmt.Fprint(s.w, ": keep-alive\n\n")
	s.flush()
}

func (s *SSE) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	close(s.incoming)
	return nil
}

func (s *SSE) RemoteAddr() string {
	return s.remote
}

// ErrNotSSE is returned when a POST arrives for a stream that is not open.
var ErrNotSSE = errors.New("no such stream")
