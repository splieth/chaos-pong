package chaos

import "context"

// Provider is a source of chaos actions.
type Provider struct {
	// Simulated providers never touch anything real. Simulation mode uses
	// only these, the other modes use only the rest. They are enabled unless
	// the config mentions them without enabling them.
	Simulated bool
	// Actions lists the action names allowed in the config.
	Actions []string
	// New prepares the stage for one scope. It must not change any resources.
	New func(env Env, cfg ProviderConfig) (Stage, error)
}

// Env tells a provider what its actions may do.
type Env struct {
	// Scope names the infrastructure to hit. It is the name of a player, or
	// "shared" if all players use the same one.
	Scope string
	// DryRun actions check what they would do and leave everything alone.
	DryRun bool
}

// Stage is the part of a provider's infrastructure that belongs to one scope.
// Everything in it has to be safe for concurrent use.
type Stage struct {
	Actions []Action
	// Resources counts what is left. Providers that can't tell leave it nil.
	Resources func(ctx context.Context) (Resources, error)
}

// Resources counts the things chaos can destroy. Total stays the same during
// a match and is 0 if no provider can tell.
type Resources struct {
	Total, Remaining int
}

// Health is the remaining share from 0 to 1. It is unknown without a Total.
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
