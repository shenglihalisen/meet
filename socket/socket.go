// Package socket abstracts the transport a client talks over.
//
// The signalling connection used to be a websocket, and a websocket upgrade
// is exactly what the hosting gateway refuses when it carries an Origin or
// User-Agent header -- which a browser always sends.  An ordinary HTTP
// request is not refused, so the same signalling can be carried over an SSE
// stream (server to client) plus POST requests (client to server).
//
// Everything above this package works against Socket and does not know which
// transport is underneath.
package socket

import (
	"errors"
	"time"
)

var ErrClosed = errors.New("socket is closed")

// ErrTimeout means the read deadline passed before a frame arrived.  It is
// what a websocket reports for the same situation, so the session loop treats
// both transports alike.
var ErrTimeout = errors.New("read deadline exceeded")

// Type MessageType mirrors the two websocket frame kinds the protocol uses.
type MessageType int

const (
	TextMessage   MessageType = 1
	BinaryMessage MessageType = 2
	CloseMessage  MessageType = 8
)

// Type Socket is what the client loop needs from its transport.
type Socket interface {
	// ReadMessage blocks until a frame arrives or the deadline passes.
	ReadMessage() (MessageType, []byte, error)
	// ReadJSON decodes the next text frame into v.
	ReadJSON(v any) error
	// WriteMessage sends one frame.
	WriteMessage(t MessageType, data []byte) error
	// WriteJSON marshals v and sends it as one text frame.
	WriteJSON(v any) error
	// SetReadDeadline and SetWriteDeadline bound the next read or write.
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error
	// SetReadLimit caps an incoming frame, protecting against a hostile peer.
	SetReadLimit(n int64)
	// Close tears the transport down.  It must be safe to call twice.
	Close() error
	// RemoteAddr is the peer's address, for logging.
	RemoteAddr() string
}

// Close codes the protocol uses.  A transport that cannot carry a close frame
// (SSE) ignores the code and just ends the stream.
const (
	CloseNormal          = 1000
	CloseGoingAway       = 1001
	CloseProtocolError   = 1002
	CloseUnsupportedData = 1003
)

// FormatCloseMessage builds the payload of a close frame, matching what the
// websocket library produced so existing callers need no change.
func FormatCloseMessage(code int, text string) []byte {
	b := make([]byte, 0, 2+len(text))
	b = append(b, byte(code>>8), byte(code))
	return append(b, text...)
}
