package protocol

import (
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/sim"
)

// Message is one of the types in this file.
type Message interface {
	name() string // the type on the wire
}

// --- From the client ---

// Register asks for a place in the match. It has to be the first message.
type Register struct{}

// Input is the new move of a player. It counts until the next Input, so clients
// only send changes.
type Input struct {
	Move sim.Move `json:"move"`
}

// Rematch asks for another match after the End of one with a winner. The
// server starts it once both players have asked.
type Rematch struct{}

// --- From the server ---

// Registered answers Register. Without a free side, the server hangs up.
type Registered struct {
	Side           sim.Side             `json:"side"`
	Mode           chaos.Mode           `json:"mode"`
	Infrastructure chaos.Infrastructure `json:"infrastructure"`
}

// Start begins the match.
type Start struct {
	Resources map[sim.Side]Resources `json:"resources,omitempty"` // what is at stake
}

// State is everything that moves, plus the score and the level. Tick counts
// the steps of the simulation since the start.
type State struct {
	Tick  uint64 `json:"tick"`
	Ball  Point  `json:"ball"`
	Left  Point  `json:"left"`
	Right Point  `json:"right"`
	Score Score  `json:"score"`
	Level int    `json:"level"`
}

// Hit is the chaos after a missed ball.
type Hit struct {
	Player    sim.Side               `json:"player"`
	Success   bool                   `json:"success"`
	Target    string                 `json:"target,omitempty"`
	Message   string                 `json:"message"`
	Repeated  bool                   `json:"repeated,omitempty"`  // the target was gone already
	Resources map[sim.Side]Resources `json:"resources,omitempty"` // after the hit
}

// End finishes the match. The next Start begins a new one. Hits of earlier
// misses may still follow.
type End struct {
	Winner sim.Side `json:"winner,omitempty"` // empty if the match was called off
	Reason string   `json:"reason,omitempty"` // why the other one lost
}

// --- Parts of messages ---

// Point is the top left corner of something on the field.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Score counts the points of each player.
type Score struct {
	Left  int `json:"left"`
	Right int `json:"right"`
}

// Resources is what a player has left to lose. Total is 0 if nobody knows.
type Resources struct {
	Total     int `json:"total"`
	Remaining int `json:"remaining"`
}

func (Register) name() string   { return "register" }
func (Input) name() string      { return "input" }
func (Registered) name() string { return "registered" }
func (Start) name() string      { return "start" }
func (State) name() string      { return "state" }
func (Hit) name() string        { return "hit" }
func (End) name() string        { return "end" }
func (Rematch) name() string    { return "rematch" }
