// Package wsreadwriter contains an io.ReadWriter on top of a WebSocket connection.
package wsreadwriter

import (
	"fmt"
	"sync"

	"github.com/gorilla/websocket"
)

// ReadWriter reads and writes a byte stream over a WebSocket connection.
// Each Write call produces one binary message; only binary messages can be read.
type ReadWriter struct {
	Conn *websocket.Conn

	readBuf    []byte
	writeMutex sync.Mutex
}

// Read implements io.Reader.
func (rw *ReadWriter) Read(p []byte) (int, error) {
	if len(rw.readBuf) == 0 {
		msgType, msg, err := rw.Conn.ReadMessage()
		if err != nil {
			return 0, err
		}

		if msgType != websocket.BinaryMessage {
			return 0, fmt.Errorf("unexpected message type %v", msgType)
		}

		rw.readBuf = msg
	}

	n := copy(p, rw.readBuf)
	rw.readBuf = rw.readBuf[n:]

	return n, nil
}

// Write implements io.Writer.
func (rw *ReadWriter) Write(p []byte) (int, error) {
	rw.writeMutex.Lock()
	defer rw.writeMutex.Unlock()

	err := rw.Conn.WriteMessage(websocket.BinaryMessage, p)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}
