package protocol

import (
	"math"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// examples pins the wire format. If one of these has to change, think about
// Version.
var examples = map[string]struct {
	message Message
	wire    string
}{
	"register": {Register{}, `{"v":2,"type":"register","data":{}}`},
	"input":    {Input{Move: sim.Up}, `{"v":2,"type":"input","data":{"move":-1}}`},
	"rematch":  {Rematch{}, `{"v":2,"type":"rematch","data":{}}`},
	"registered": {
		Registered{Side: sim.Left, Mode: chaos.Simulation, Infrastructure: chaos.Shared},
		`{"v":2,"type":"registered","data":{"side":"left","mode":"simulation","infrastructure":"shared"}}`,
	},
	"start": {
		Start{Resources: map[sim.Side]Resources{sim.Left: {Total: 10, Remaining: 10}}},
		`{"v":2,"type":"start","data":{"resources":{"left":{"total":10,"remaining":10}}}}`,
	},
	"start, health unknown": {Start{}, `{"v":2,"type":"start","data":{}}`},
	"state": {
		State{
			Tick:  42,
			Ball:  Point{X: 1.5, Y: 2},
			Left:  Point{Y: 3},
			Right: Point{X: 1155, Y: 4},
			Score: Score{Left: 5, Right: 6},
			Level: 2,
		},
		`{"v":2,"type":"state","data":{"tick":42,"ball":{"x":1.5,"y":2},"left":{"x":0,"y":3},
			"right":{"x":1155,"y":4},"score":{"left":5,"right":6},"level":2}}`,
	},
	"hit": {
		Hit{
			Player:    sim.Right,
			Success:   true,
			Target:    "i-1",
			Message:   "Terminated instance",
			Repeated:  true,
			Resources: map[sim.Side]Resources{sim.Right: {Total: 10, Remaining: 9}},
		},
		`{"v":2,"type":"hit","data":{"player":"right","success":true,"target":"i-1",
			"message":"Terminated instance","repeated":true,"resources":{"right":{"total":10,"remaining":9}}}}`,
	},
	"failed hit": {
		Hit{Player: sim.Left, Message: "timeout"},
		`{"v":2,"type":"hit","data":{"player":"left","success":false,"message":"timeout"}}`,
	},
	"end": {
		End{Winner: sim.Right, Reason: "Left has no infrastructure left"},
		`{"v":2,"type":"end","data":{"winner":"right","reason":"Left has no infrastructure left"}}`,
	},
	"abandoned": {End{}, `{"v":2,"type":"end","data":{}}`},
}

func TestEncode(t *testing.T) {
	for name, tt := range examples {
		t.Run(name, func(t *testing.T) {
			raw, err := Encode(tt.message)

			require.NoError(t, err)
			assert.JSONEq(t, tt.wire, string(raw))
		})
	}
}

func TestEncode_NotANumber(t *testing.T) {
	_, err := Encode(State{Ball: Point{X: math.NaN()}})

	assert.ErrorContains(t, err, "encoding state message")
}

func TestDecode(t *testing.T) {
	for name, tt := range examples {
		t.Run(name, func(t *testing.T) {
			message, err := Decode([]byte(tt.wire))

			require.NoError(t, err)
			assert.Equal(t, tt.message, message)
		})
	}
}

func TestDecode_EveryTypeHasAnExample(t *testing.T) {
	seen := map[string]bool{}
	for _, tt := range examples {
		seen[tt.message.name()] = true
	}
	for name := range decoders {
		assert.True(t, seen[name], name)
	}
}

func TestDecode_IgnoresUnknownFields(t *testing.T) {
	message, err := Decode([]byte(`{"v":2,"type":"input","data":{"move":1,"turbo":true},"new":1}`))

	require.NoError(t, err)
	assert.Equal(t, Input{Move: sim.Down}, message)
}

func TestDecode_Invalid(t *testing.T) {
	tests := map[string]struct {
		raw, want string
	}{
		"empty":             {"", "malformed message"},
		"old protocol":      {"m abc 1", "malformed message"},
		"cut off":           {`{"v":2,"type":"inp`, "malformed message"},
		"not an object":     {`[1]`, "malformed message"},
		"two messages":      {`{"v":2,"type":"register","data":{}}{}`, "malformed message"},
		"unknown type":      {`{"v":2,"type":"teleport","data":{}}`, `unknown message type "teleport"`},
		"no type":           {`{"v":2,"data":{}}`, `unknown message type ""`},
		"no data":           {`{"v":2,"type":"input"}`, "malformed input message"},
		"wrong type inside": {`{"v":2,"type":"input","data":{"move":"up"}}`, "malformed input message"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			message, err := Decode([]byte(tt.raw))

			assert.Nil(t, message)
			assert.ErrorContains(t, err, tt.want)
			assert.NotErrorIs(t, err, ErrVersion)
		})
	}
}

func TestDecode_OtherVersion(t *testing.T) {
	for _, raw := range []string{
		`{"v":1,"type":"input","data":{"move":1}}`,
		`{"v":3,"type":"teleport"}`,
		`{"type":"input","data":{"move":1}}`,
	} {
		message, err := Decode([]byte(raw))

		assert.Nil(t, message)
		assert.ErrorIs(t, err, ErrVersion, raw)
	}
}

// Whatever comes in, Decode doesn't panic and only returns usable messages.
func FuzzDecode(f *testing.F) {
	for _, tt := range examples {
		f.Add([]byte(tt.wire))
	}
	f.Add([]byte(`null`))
	f.Add([]byte(`{"v":2,"type":"state","data":null}`))

	f.Fuzz(func(t *testing.T, raw []byte) {
		message, err := Decode(raw)
		if err != nil {
			assert.Nil(t, message)
			return
		}
		_, err = Encode(message)
		assert.NoError(t, err)
	})
}
