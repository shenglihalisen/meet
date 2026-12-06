package socket

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A stream that is closed while a POST is arriving must refuse the frame, not
// panic.  The two happen on different goroutines: the handler that ends the
// session calls Close, the HTTP handler calls Deliver.
func TestDeliverAfterCloseDoesNotPanic(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSE(rec, func() {}, "127.0.0.1:1234")

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if s.Deliver([]byte("late")) {
		t.Errorf("Deliver accepted a frame for a closed stream")
	}

	// Racing the two is what used to panic; run it enough times to catch it
	// if the lock ever goes away.
	for i := 0; i < 100; i++ {
		rec := httptest.NewRecorder()
		c := NewSSE(rec, func() {}, "127.0.0.1:1234")
		done := make(chan struct{})
		go func() {
			for j := 0; j < 50; j++ {
				c.Deliver([]byte("x"))
			}
			close(done)
		}()
		c.Close()
		<-done
	}
}

// The session loop asks for a read deadline before every read.  Over the event
// stream there is no socket to carry that deadline, so the read itself has to
// honour it -- otherwise a client that opens a stream and says nothing is
// never dropped, and holding connections open costs it nothing.
func TestReadMessageHonoursDeadline(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSE(rec, func() {}, "127.0.0.1:1234")
	defer s.Close()

	if err := s.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	start := time.Now()
	_, _, err := s.ReadMessage()
	if err != ErrTimeout {
		t.Fatalf("ReadMessage: got %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Errorf("returned after %v, before the deadline", elapsed)
	}

	// A frame that does arrive before the deadline is delivered normally.
	if err := s.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	if !s.Deliver([]byte("hello")) {
		t.Fatalf("Deliver refused a frame")
	}
	typ, data, err := s.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if typ != TextMessage || string(data) != "hello" {
		t.Errorf("got type %v data %q", typ, data)
	}

	// Clearing the deadline makes the read wait again rather than time out.
	if err := s.SetReadDeadline(time.Time{}); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	time.AfterFunc(40*time.Millisecond, func() { s.Deliver([]byte("later")) })
	_, data, err = s.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage after clearing the deadline: %v", err)
	}
	if string(data) != "later" {
		t.Errorf("got %q", data)
	}
}

// A closed stream reports the same error a closed websocket does.
func TestReadMessageAfterClose(t *testing.T) {
	rec := httptest.NewRecorder()
	s := NewSSE(rec, func() {}, "")
	s.Close()

	if _, _, err := s.ReadMessage(); err != ErrClosed {
		t.Errorf("got %v, want ErrClosed", err)
	}
}

// Guard the interface the session loop actually depends on.
var _ http.ResponseWriter = (*httptest.ResponseRecorder)(nil)
