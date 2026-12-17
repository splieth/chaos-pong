package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetServer() {
	server = Server{}
}

// --- randSeq tests ---

func TestRandSeq_Length(t *testing.T) {
	// given
	length := 10

	// when
	result := randSeq(length)

	// then
	assert.Equal(t, length, len(result))
}

func TestRandSeq_OnlyLetters(t *testing.T) {
	// given / when
	result := randSeq(100)

	// then
	for _, r := range result {
		assert.Contains(t, string(letters), string(r))
	}
}

func TestRandSeq_Unique(t *testing.T) {
	// given / when
	a := randSeq(20)
	b := randSeq(20)

	// then
	assert.NotEqual(t, a, b)
}

// --- assignSide tests ---

func TestAssignSide_FirstClient(t *testing.T) {
	// given / when
	s := assignSide(0)

	// then
	assert.Equal(t, sim.Left, s)
}

func TestAssignSide_SecondClient(t *testing.T) {
	// given / when
	s := assignSide(1)

	// then
	assert.Equal(t, sim.Right, s)
}

func TestAssignSide_ThirdClient(t *testing.T) {
	// given / when
	s := assignSide(2)

	// then
	assert.Empty(t, s)
}

// --- createClient tests ---

func TestCreateClient_FirstClient(t *testing.T) {
	// given
	resetServer()

	// when
	client := createClient()

	// then
	assert.Equal(t, sim.Left, client.Side)
	assert.Equal(t, 5, len(client.ID))
	assert.NotNil(t, client.Ingress)
	assert.NotNil(t, client.Egress)
}

func TestCreateClient_SecondClient(t *testing.T) {
	// given
	resetServer()
	server.Clients = append(server.Clients, createClient())

	// when
	client := createClient()

	// then
	assert.Equal(t, sim.Right, client.Side)
}

func TestCreateClient_UniqueIDs(t *testing.T) {
	// given
	resetServer()

	// when
	a := createClient()
	b := createClient()

	// then
	assert.NotEqual(t, a.ID, b.ID)
}

// --- deregisterClient tests ---

func TestDeregisterClient_RemovesClient(t *testing.T) {
	// given
	resetServer()
	client := createClient()
	server.Clients = append(server.Clients, client)
	assert.Equal(t, 1, len(server.Clients))

	// when
	deregisterClient(client.ID)

	// then
	assert.Equal(t, 0, len(server.Clients))
}

func TestDeregisterClient_KeepsOtherClients(t *testing.T) {
	// given
	resetServer()
	a := createClient()
	b := createClient()
	server.Clients = append(server.Clients, a, b)

	// when
	deregisterClient(a.ID)

	// then
	assert.Equal(t, 1, len(server.Clients))
	assert.Equal(t, b.ID, server.Clients[0].ID)
}

func TestDeregisterClient_NonexistentID(t *testing.T) {
	// given
	resetServer()
	client := createClient()
	server.Clients = append(server.Clients, client)

	// when
	deregisterClient("nonexistent")

	// then
	assert.Equal(t, 1, len(server.Clients))
}

// --- Connection tests ---

// connect runs handle on the server side and returns the client side.
func connect(t *testing.T, handle func(*websocket.Conn)) *websocket.Conn {
	t.Helper()
	done := make(chan struct{})
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		conn, err := upgrader.Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer conn.Close()
		handle(conn)
	}))
	t.Cleanup(web.Close)

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(web.URL, "http"), nil)
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	t.Cleanup(func() {
		conn.Close()
		<-done
	})
	return conn
}

func write(t *testing.T, conn *websocket.Conn, messages ...string) {
	t.Helper()
	for _, message := range messages {
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(message)))
	}
}

func TestWaitForRegister_SkipsEverythingElse(t *testing.T) {
	resetServer()
	conn := connect(t, func(conn *websocket.Conn) {
		client, err := waitForRegister(conn)
		if assert.NoError(t, err) {
			assert.NoError(t, send(conn, protocol.Registered{Side: client.Side}))
		}
	})

	write(t, conn, "r", "", `{"v":1,"type":"teleport","data":{}}`, `{"v":1,"type":"input","data":{"move":1}}`,
		`{"v":1,"type":"register","data":{}}`)

	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.JSONEq(t, `{"v":1,"type":"registered","data":{"side":"left"}}`, string(raw))
}

func TestWaitForRegister_OtherVersion(t *testing.T) {
	conn := connect(t, func(conn *websocket.Conn) {
		_, err := waitForRegister(conn)
		assert.ErrorIs(t, err, protocol.ErrVersion)
	})

	write(t, conn, `{"v":99,"type":"register","data":{}}`)

	_, _, err := conn.ReadMessage()
	assert.True(t, websocket.IsCloseError(err, websocket.ClosePolicyViolation), "%v", err)
	assert.ErrorContains(t, err, "protocol version mismatch: got 99, want 1")
}

func TestWaitForRegister_ClientLeaves(t *testing.T) {
	conn := connect(t, func(conn *websocket.Conn) {
		_, err := waitForRegister(conn)
		assert.Error(t, err)
	})

	conn.Close()
}

func TestReadMessages_SkipsWhatItCantRead(t *testing.T) {
	messages := make(chan protocol.Message, 10)
	conn := connect(t, func(conn *websocket.Conn) {
		readMessages(conn, messages)
		close(messages)
	})

	write(t, conn, "m abc 1", `{"v":1,"type":"teleport","data":{}}`, `{"v":1,"type":"input","data":{"move":-1}}`)
	conn.Close()

	var got []protocol.Message
	for message := range messages {
		got = append(got, message)
	}
	assert.Equal(t, []protocol.Message{protocol.Input{Move: sim.Up}}, got)
}

func TestHandleMessage_Unexpected(t *testing.T) {
	assert.NotPanics(t, func() {
		handleMessage(Client{}, protocol.State{})
	})
}
