package chaos

// Provider is a source of chaos actions.
type Provider struct {
	// Simulated providers never touch anything real. Simulation mode uses
	// only these, the other modes use only the rest.
	Simulated bool
	// Actions lists the action names allowed in the config.
	Actions []string
	// New builds the configured actions. It must not change any resources.
	New func(env Env, cfg ProviderConfig) ([]Action, error)
}

// Env tells a provider what its actions may do.
type Env struct {
	// Scope names the infrastructure to hit: "left", "right" or "shared".
	Scope string
	// DryRun actions check what they would do and leave everything alone.
	DryRun bool
}

var providers = map[string]Provider{}

// RegisterProvider makes a provider available under name. Call it from init().
func RegisterProvider(name string, provider Provider) {
	providers[name] = provider
}
