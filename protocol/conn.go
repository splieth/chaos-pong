package protocol

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	pingInterval = 5 * time.Second
	readTimeout  = 3 * pingInterval // without any sign of life
	writeTimeout = 5 * time.Second
	queueSize    = 256 // messages waiting to be sent
)

// Conn exchanges messages over a WebSocket and notices when the other side is
// gone. Keep calling Read, it also answers the heartbeats. Everything else is
// safe for concurrent use.
type Conn struct {
	ws     *websocket.Conn
	logger *slog.Logger
	pings  chan string   // waiting for an answer
	done   chan struct{} // closed once the writer has stopped

	mu     sync.Mutex
	queue  chan Message
	closed bool
	reason string
}

// NewConn takes over ws. Close has to be called in any case, even after Read
// has failed.
func NewConn(ws *websocket.Conn, logger *slog.Logger) *Conn {
	c := &Conn{
		ws:     ws,
		logger: logger,
		pings:  make(chan string, 1),
		done:   make(chan struct{}),
		queue:  make(chan Message, queueSize),
	}
	c.stillAlive()
	ws.SetPongHandler(func(string) error {
		c.stillAlive()
		return nil
	})
	ws.SetPingHandler(func(data string) error {
		c.stillAlive()
		select {
		case c.pings <- data:
		default: // one answer is enough
		}
		return nil
	})
	go c.write()
	return c
}

func (c *Conn) stillAlive() {
	_ = c.ws.SetReadDeadline(time.Now().Add(readTimeout))
}

// Read waits for the next message and skips what it can't decode. After an
// error the connection is of no use anymore.
func (c *Conn) Read() (Message, error) {
	for {
		_, raw, err := c.ws.ReadMessage()
		if err != nil {
			return nil, err
		}
		c.stillAlive()

		message, err := Decode(raw)
		switch {
		case err == nil:
			return message, nil
		case errors.Is(err, ErrVersion):
			return nil, err
		}
		c.logger.Warn("skipped a message", "err", err)
	}
}

// Send queues a message and never blocks. If the other side can't keep up, the
// connection breaks and Read returns an error.
func (c *Conn) Send(message Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.queue <- message:
	default:
		c.logger.Warn("the other side is too slow, hanging up")
		_ = c.ws.Close()
	}
}

// Close sends what is still queued, says goodbye and waits until that is done.
// A reason tells the other side that it isn't welcome, 123 bytes at most.
func (c *Conn) Close(reason string) {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		c.reason = reason
		close(c.queue)
	}
	c.mu.Unlock()

	timeout := time.AfterFunc(writeTimeout, func() { _ = c.ws.Close() })
	defer timeout.Stop()
	<-c.done
}

// write is the only place that sends messages. It stops after Close or when the
// connection breaks, which also ends Read.
func (c *Conn) write() {
	defer close(c.done)
	defer c.ws.Close()
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()

	for {
		var err error
		select {
		case message, ok := <-c.queue:
			if !ok {
				_ = c.ws.WriteControl(websocket.CloseMessage, goodbye(c.reason), time.Now().Add(writeTimeout))
				return
			}
			err = c.writeMessage(message)
		case data := <-c.pings:
			err = c.ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(writeTimeout))
		case <-ping.C:
			err = c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout))
		}
		if errors.Is(err, websocket.ErrCloseSent) {
			return // Read has already reported that the other side hung up
		}
		if err != nil {
			c.logger.Debug("can't write", "err", err)
			return
		}
	}
}

func (c *Conn) writeMessage(message Message) error {
	raw, err := Encode(message)
	if err != nil {
		return err
	}
	if err := c.ws.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	return c.ws.WriteMessage(websocket.TextMessage, raw)
}

func goodbye(reason string) []byte {
	if reason == "" {
		return websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
	}
	return websocket.FormatCloseMessage(websocket.ClosePolicyViolation, reason)
}
