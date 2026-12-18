package chaos

import (
	"context"
	"strings"
)

const (
	// StageTag marks a resource as fair game. Its value has to be "true".
	StageTag = "chaos-engine"
	// PlayerTag names the player a resource belongs to. A shared stage
	// ignores it.
	PlayerTag = "chaos-engine-player"
)

// Provider is a source of chaos. Apart from the Stage, everything that goes
// into it or comes out of it is plain data, so a provider can also live in
// another process.
type Provider interface {
	// Info describes the provider. It is always the same.
	Info() Info
	// Check looks at the option values of a config without touching the
	// network. The engine checks the names itself.
	Check(cfg ProviderConfig) error
	// Open prepares the stage for one player or for all of them. It may look
	// at the resources but must not change them.
	Open(ctx context.Context, env Env, cfg ProviderConfig) (Stage, error)
}

// Info is what a provider says about itself.
type Info struct {
	// Simulated providers never touch anything real. Simulation mode uses
	// only these, the other modes use only the rest. They are enabled unless
	// the config mentions them without enabling them.
	Simulated bool
	// Actions lists the action names allowed in the config.
	Actions []string
	// Options lists the option names allowed in the config, Required the
	// ones that can't be left out.
	Options  []string
	Required []string
}

// Env tells a provider what its actions may do.
type Env struct {
	// Player owns the infrastructure to hit. It is empty if all players
	// share one.
	Player string
	// DryRun actions check what they would do and leave everything alone.
	DryRun bool
}

// Tag is a tag or label on a cloud resource.
type Tag struct {
	Key, Value string
}

// Tags returns what a resource needs to be fair game. Cloud providers must
// not touch anything else.
func (e Env) Tags() []Tag {
	tags := []Tag{{StageTag, "true"}}
	if e.Player != "" {
		tags = append(tags, Tag{PlayerTag, e.Player})
	}
	return tags
}

// Selector spells out the tags for messages.
func (e Env) Selector() string {
	var parts []string
	for _, tag := range e.Tags() {
		parts = append(parts, tag.Key+"="+tag.Value)
	}
	return strings.Join(parts, " and ")
}

// Stage is the part of a provider's infrastructure that belongs to one
// player, or to all of them. It has to be safe for concurrent use.
type Stage interface {
	// Actions names what the stage can do. The config may leave some out.
	Actions() []string
	// Execute runs one of the actions.
	Execute(ctx context.Context, action string) Result
	// Total is the number of resources at the start of the match. Count only
	// what the actions can destroy, or the health never reaches zero.
	Total() int
	// Remaining counts what is left of them.
	Remaining(ctx context.Context) (int, error)
	// Close ends the match for the stage. The resources stay as they are.
	Close() error
}

// Resources counts the things chaos can destroy. Total stays the same during
// a match.
type Resources struct {
	Total, Remaining int
}

// Health is the remaining share from 0 to 1. It is unknown if there was
// nothing to begin with.
func (r Resources) Health() (health float64, known bool) {
	if r.Total == 0 {
		return 0, false
	}
	return float64(r.Remaining) / float64(r.Total), true
}

var providers = map[string]Provider{}

// RegisterProvider makes a provider available under name. Call it from init().
func RegisterProvider(name string, provider Provider) {
	providers[name] = provider
}
