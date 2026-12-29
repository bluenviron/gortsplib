package wsreadwriter_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/internal/wsreadwriter"
)

// pair returns the two ends of a WebSocket connection.
func pair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()

	serverConnCh := make(chan *websocket.Conn, 1)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wc, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		require.NoError(t, err)
		serverConnCh <- wc
	}))
	t.Cleanup(ts.Close)

	clientConn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil) //nolint:bodyclose
	require.NoError(t, err)
	t.Cleanup(func() { clientConn.Close() }) //nolint:errcheck

	serverConn := <-serverConnCh
	t.Cleanup(func() { serverConn.Close() }) //nolint:errcheck

	return clientConn, serverConn
}

func TestReadWriterRead(t *testing.T) {
	t.Run("message split over multiple reads", func(t *testing.T) {
		a, b := pair(t)

		require.NoError(t, a.WriteMessage(websocket.BinaryMessage, []byte("0123456789")))

		r := &wsreadwriter.ReadWriter{Conn: b}

		buf := make([]byte, 4)
		n, err := r.Read(buf)
		require.NoError(t, err)
		require.Equal(t, []byte("0123"), buf[:n])

		n, err = r.Read(buf)
		require.NoError(t, err)
		require.Equal(t, []byte("4567"), buf[:n])

		n, err = r.Read(buf)
		require.NoError(t, err)
		require.Equal(t, []byte("89"), buf[:n])
	})

	t.Run("multiple messages", func(t *testing.T) {
		a, b := pair(t)

		require.NoError(t, a.WriteMessage(websocket.BinaryMessage, []byte("abc")))
		require.NoError(t, a.WriteMessage(websocket.BinaryMessage, []byte("def")))

		r := &wsreadwriter.ReadWriter{Conn: b}

		buf := make([]byte, 16)
		n, err := r.Read(buf)
		require.NoError(t, err)
		require.Equal(t, []byte("abc"), buf[:n])

		n, err = r.Read(buf)
		require.NoError(t, err)
		require.Equal(t, []byte("def"), buf[:n])
	})

	t.Run("text message", func(t *testing.T) {
		a, b := pair(t)

		require.NoError(t, a.WriteMessage(websocket.TextMessage, []byte("abc")))

		r := &wsreadwriter.ReadWriter{Conn: b}

		n, err := r.Read(make([]byte, 16))
		require.EqualError(t, err, "unexpected message type 1")
		require.Equal(t, 0, n)
	})

	t.Run("connection closed", func(t *testing.T) {
		a, b := pair(t)

		require.NoError(t, a.Close())

		r := &wsreadwriter.ReadWriter{Conn: b}

		n, err := r.Read(make([]byte, 16))
		require.Error(t, err)
		require.Equal(t, 0, n)
	})
}

func TestReadWriterWrite(t *testing.T) {
	t.Run("one message per write", func(t *testing.T) {
		a, b := pair(t)

		w := &wsreadwriter.ReadWriter{Conn: a}

		for _, payload := range []string{"abc", "defgh"} {
			n, err := w.Write([]byte(payload))
			require.NoError(t, err)
			require.Equal(t, len(payload), n)

			msgType, msg, err := b.ReadMessage()
			require.NoError(t, err)
			require.Equal(t, websocket.BinaryMessage, msgType)
			require.Equal(t, []byte(payload), msg)
		}
	})

	t.Run("write error", func(t *testing.T) {
		a, _ := pair(t)

		require.NoError(t, a.Close())

		w := &wsreadwriter.ReadWriter{Conn: a}

		n, err := w.Write([]byte("abc"))
		require.Error(t, err)
		require.Equal(t, 0, n)
	})

	t.Run("concurrent writes", func(t *testing.T) {
		a, b := pair(t)

		w := &wsreadwriter.ReadWriter{Conn: a}

		const count = 50

		var wg sync.WaitGroup
		wg.Add(count)

		for range count {
			go func() {
				defer wg.Done()
				_, err := w.Write([]byte("abc"))
				require.NoError(t, err)
			}()
		}

		for range count {
			msgType, msg, err := b.ReadMessage()
			require.NoError(t, err)
			require.Equal(t, websocket.BinaryMessage, msgType)
			require.Equal(t, []byte("abc"), msg)
		}

		wg.Wait()
	})
}

func TestReadWriterRoundtrip(t *testing.T) {
	a, b := pair(t)

	rwA := &wsreadwriter.ReadWriter{Conn: a}
	rwB := &wsreadwriter.ReadWriter{Conn: b}

	_, err := rwA.Write([]byte("hello "))
	require.NoError(t, err)
	_, err = rwA.Write([]byte("world"))
	require.NoError(t, err)

	buf := make([]byte, 11)
	_, err = io.ReadFull(rwB, buf)
	require.NoError(t, err)
	require.Equal(t, []byte("hello world"), buf)

	_, err = rwB.Write([]byte("reply"))
	require.NoError(t, err)

	buf = make([]byte, 5)
	_, err = io.ReadFull(rwA, buf)
	require.NoError(t, err)
	require.Equal(t, []byte("reply"), buf)
}
