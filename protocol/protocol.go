// Package protocol defines what client and server send each other. Every
// message is a JSON object with the version, the type and the data:
//
//	{"v":2,"type":"input","data":{"move":-1}}
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Version goes up whenever older clients or servers would misread a message.
// New fields are fine without it, the other side ignores them.
const Version = 2

// ErrVersion means that the other side speaks another version.
var ErrVersion = errors.New("protocol version mismatch")

type envelope struct {
	Version int             `json:"v"`
	Type    string          `json:"type"`
	Data    json.RawMessage `json:"data"`
}

// decoders has an entry for every message type.
var decoders = map[string]func(json.RawMessage) (Message, error){
	Register{}.name():   decode[Register],
	Input{}.name():      decode[Input],
	Registered{}.name(): decode[Registered],
	Start{}.name():      decode[Start],
	State{}.name():      decode[State],
	Hit{}.name():        decode[Hit],
	End{}.name():        decode[End],
	Rematch{}.name():    decode[Rematch],
}

func decode[M Message](data json.RawMessage) (Message, error) {
	var message M
	err := json.Unmarshal(data, &message)
	return message, err
}

// Encode turns a message into its wire format.
func Encode(message Message) ([]byte, error) {
	data, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encoding %s message: %w", message.name(), err)
	}
	return json.Marshal(envelope{Version: Version, Type: message.name(), Data: data})
}

// Decode reads a message from the other side. After an error it is safe to skip
// the message and go on, but with ErrVersion the next one won't work either.
func Decode(raw []byte) (Message, error) {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("malformed message: %w", err)
	}
	if env.Version != Version {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrVersion, env.Version, Version)
	}
	decode, ok := decoders[env.Type]
	if !ok {
		return nil, fmt.Errorf("unknown message type %q", env.Type)
	}
	message, err := decode(env.Data)
	if err != nil {
		return nil, fmt.Errorf("malformed %s message: %w", env.Type, err)
	}
	return message, nil
}
