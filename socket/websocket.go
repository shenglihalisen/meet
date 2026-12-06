package socket

import (
	"time"

	"github.com/gorilla/websocket"
)

// Type WebSocket adapts a gorilla connection to Socket.  Its behaviour is
// exactly what the code did before the interface existed, so the existing
// transport keeps working unchanged.
type WebSocket struct {
	conn *websocket.Conn
}

func NewWebSocket(conn *websocket.Conn) *WebSocket {
	return &WebSocket{conn: conn}
}

func (w *WebSocket) ReadMessage() (MessageType, []byte, error) {
	t, b, err := w.conn.ReadMessage()
	return MessageType(t), b, err
}

func (w *WebSocket) ReadJSON(v any) error {
	return w.conn.ReadJSON(v)
}

func (w *WebSocket) WriteMessage(t MessageType, data []byte) error {
	return w.conn.WriteMessage(int(t), data)
}

func (w *WebSocket) WriteJSON(v any) error {
	return w.conn.WriteJSON(v)
}

func (w *WebSocket) SetReadDeadline(t time.Time) error {
	return w.conn.SetReadDeadline(t)
}

func (w *WebSocket) SetWriteDeadline(t time.Time) error {
	return w.conn.SetWriteDeadline(t)
}

func (w *WebSocket) SetReadLimit(n int64) {
	w.conn.SetReadLimit(n)
}

func (w *WebSocket) Close() error {
	return w.conn.Close()
}

func (w *WebSocket) RemoteAddr() string {
	if w.conn == nil || w.conn.RemoteAddr() == nil {
		return ""
	}
	return w.conn.RemoteAddr().String()
}
