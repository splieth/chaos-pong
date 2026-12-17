package main

import (
	"errors"
	"log"
	"math/rand"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
)

// maxMessageSize is plenty for anything a client has to say, in bytes.
const maxMessageSize = 1024

// Server manages connected clients and tracks whether the game has started.
type Server struct {
	Clients []Client
	Started bool
}

// Client represents a connected player with message channels for
// bidirectional WebSocket communication.
type Client struct {
	ID      string
	Side    sim.Side // empty if both sides are taken
	Egress  chan protocol.Message
	Ingress chan protocol.Message
}

var server Server
var upgrader = websocket.Upgrader{}
var letters = []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")

// randSeq generates a random alphabetic string of length n.
func randSeq(n int) string {
	b := make([]rune, n)
	for i := range b {
		b[i] = letters[rand.Intn(len(letters))]
	}
	return string(b)
}

// assignSide returns the side for the next client based on how many
// clients are already connected.
func assignSide(clientCount int) sim.Side {
	switch clientCount {
	case 0:
		return sim.Left
	case 1:
		return sim.Right
	default:
		return ""
	}
}

// createClient builds a new client with a random ID and assigns it
// a side based on the current number of connected clients.
func createClient() Client {
	return Client{
		ID:      randSeq(5),
		Side:    assignSide(len(server.Clients)),
		Ingress: make(chan protocol.Message),
		Egress:  make(chan protocol.Message),
	}
}

// deregisterClient removes a client from the server by ID.
func deregisterClient(clientID string) {
	var remaining []Client
	for _, c := range server.Clients {
		if c.ID != clientID {
			remaining = append(remaining, c)
		}
	}
	server.Clients = remaining
}

// readMessages forwards everything the client sends to its ingress channel and
// skips what it can't read. It returns when the connection breaks.
func readMessages(conn *websocket.Conn, ch chan protocol.Message) {
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			log.Println("read:", err)
			return
		}
		message, err := protocol.Decode(raw)
		if err != nil {
			log.Println("skipped:", err)
			continue
		}
		ch <- message
	}
}

// handleMessage processes an inbound message from a client.
func handleMessage(client Client, message protocol.Message) {
	switch message := message.(type) {
	case protocol.Input:
		log.Printf("%s (%s) moved: %d", client.ID, client.Side, message.Move)
	default:
		log.Printf("%s sent an unexpected %T", client.ID, message)
	}
}

// register handles the /register WebSocket endpoint. It upgrades the
// HTTP connection, waits for a registration message, assigns the client
// a side, and then processes messages in a loop.
func register(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Print("upgrade:", err)
		return
	}
	defer conn.Close()
	conn.SetReadLimit(maxMessageSize)

	client, err := waitForRegister(conn)
	if err != nil {
		log.Println("register:", err)
		return
	}
	server.Clients = append(server.Clients, client)
	defer deregisterClient(client.ID)

	go sendRegistrationMessage(client)
	go readMessages(conn, client.Ingress)

	for {
		select {
		case msg := <-client.Ingress:
			handleMessage(client, msg)
		case msg := <-client.Egress:
			if err := send(conn, msg); err != nil {
				log.Println("write:", err)
				return
			}
		}
	}
}

func send(conn *websocket.Conn, message protocol.Message) error {
	raw, err := protocol.Encode(message)
	if err != nil {
		return err
	}
	return conn.WriteMessage(websocket.TextMessage, raw)
}

// sendRegistrationMessage tells the client which side it plays.
func sendRegistrationMessage(client Client) {
	client.Egress <- protocol.Registered{Side: client.Side}
}

// waitForRegister blocks until the client registers and skips everything else.
// A client with another protocol version is told why it can't play.
func waitForRegister(conn *websocket.Conn) (Client, error) {
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return Client{}, err
		}
		message, err := protocol.Decode(raw)
		if errors.Is(err, protocol.ErrVersion) {
			reason := websocket.FormatCloseMessage(websocket.ClosePolicyViolation, err.Error())
			_ = conn.WriteControl(websocket.CloseMessage, reason, time.Now().Add(time.Second))
			return Client{}, err
		}
		if err != nil {
			log.Println("skipped:", err)
			continue
		}
		if _, ok := message.(protocol.Register); ok {
			log.Println("Received register")
			return createClient(), nil
		}
	}
}

func main() {
	http.HandleFunc("/register", register)

	// Wait for two clients to connect, then broadcast the start signal.
	go func() {
		for {
			if !server.Started && len(server.Clients) == 2 {
				log.Println("Clients are ready, time to start ze game!")
				server.Started = true
				for _, c := range server.Clients {
					log.Println("Sending start message to", c.ID)
					c.Egress <- protocol.Start{}
				}
			}
		}
	}()

	log.Fatal(http.ListenAndServe(":4321", nil))
}
