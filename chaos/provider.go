package chaos

// ProviderFactory builds the actions for one scope. A scope names the
// infrastructure they may hit: "left", "right" or "shared".
type ProviderFactory func(scope string, cfg ProviderConfig) ([]Action, error)

var providers = map[string]ProviderFactory{}

// RegisterProvider makes a provider available under name. Call it from init().
func RegisterProvider(name string, factory ProviderFactory) {
	providers[name] = factory
}
