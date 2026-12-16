package chaos

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAction struct {
	name   string
	result Result
	calls  *int
}

func (f fakeAction) Name() string { return f.name }

func (f fakeAction) Execute(context.Context) Result {
	if f.calls != nil {
		*f.calls++
	}
	return f.result
}

// withProvider swaps the registry for one holding only this factory.
func withProvider(t *testing.T, name string, factory ProviderFactory) {
	t.Helper()
	old := providers
	providers = map[string]ProviderFactory{}
	t.Cleanup(func() { providers = old })
	RegisterProvider(name, factory)
}

func configFor(name string, cfg ProviderConfig) *Config {
	return &Config{Providers: map[string]ProviderConfig{name: cfg}}
}

func TestNewEngine_PassesScopeAndConfigToFactory(t *testing.T) {
	cfg := ProviderConfig{Enabled: true, Options: map[string]string{"region": "us-east-1"}}
	var gotScope string
	var gotCfg ProviderConfig
	withProvider(t, "fake", func(scope string, cfg ProviderConfig) ([]Action, error) {
		gotScope, gotCfg = scope, cfg
		return nil, nil
	})

	_, err := NewEngine("left", configFor("fake", cfg))

	require.NoError(t, err)
	assert.Equal(t, "left", gotScope)
	assert.Equal(t, cfg, gotCfg)
}

func TestNewEngine_SkipsDisabledProvider(t *testing.T) {
	withProvider(t, "fake", func(string, ProviderConfig) ([]Action, error) {
		t.Fatal("factory of a disabled provider was called")
		return nil, nil
	})

	_, err := NewEngine("left", configFor("fake", ProviderConfig{Enabled: false}))

	assert.NoError(t, err)
}

func TestNewEngine_UnknownProvider(t *testing.T) {
	_, err := NewEngine("left", configFor("nope", ProviderConfig{Enabled: true}))
	assert.ErrorContains(t, err, "unknown chaos provider: nope")
}

func TestNewEngine_FactoryError(t *testing.T) {
	broken := errors.New("no credentials")
	withProvider(t, "fake", func(string, ProviderConfig) ([]Action, error) {
		return nil, broken
	})

	_, err := NewEngine("left", configFor("fake", ProviderConfig{Enabled: true}))

	assert.ErrorIs(t, err, broken)
}

func TestEngine_KeepsScopesApart(t *testing.T) {
	withProvider(t, "fake", func(scope string, _ ProviderConfig) ([]Action, error) {
		return []Action{fakeAction{name: "boom", result: Succeeded(scope+"-server", "")}}, nil
	})
	cfg := configFor("fake", ProviderConfig{Enabled: true})

	left, err := NewEngine("left", cfg)
	require.NoError(t, err)
	right, err := NewEngine("right", cfg)
	require.NoError(t, err)

	assert.Equal(t, "left-server", left.Random(context.Background()).Target)
	assert.Equal(t, "right-server", right.Random(context.Background()).Target)
}

func TestEngine_Random_CompletesResult(t *testing.T) {
	for _, outcome := range []Result{Succeeded("i-1", "gone"), Failed("i-1", "still there")} {
		engine := &Engine{actions: []providerAction{
			{provider: "fake", action: fakeAction{name: "boom", result: outcome}},
		}}
		before := time.Now()

		result := engine.Random(context.Background())

		assert.Equal(t, "fake", result.Provider)
		assert.Equal(t, "boom", result.Action)
		assert.Equal(t, outcome.Target, result.Target)
		assert.Equal(t, outcome.Success, result.Success)
		assert.Equal(t, outcome.Message, result.Message)
		assert.False(t, result.Timestamp.Before(before))
		assert.GreaterOrEqual(t, result.Duration, time.Duration(0))
	}
}

func TestEngine_Random_WithoutActions(t *testing.T) {
	result := (&Engine{}).Random(context.Background())

	assert.False(t, result.Success)
	assert.Equal(t, "no chaos actions available", result.Message)
	assert.False(t, result.Timestamp.IsZero())
}

func TestEngine_Random_CancelledContextSkipsAction(t *testing.T) {
	calls := 0
	engine := &Engine{actions: []providerAction{
		{provider: "fake", action: fakeAction{name: "boom", calls: &calls}},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result := engine.Random(ctx)

	assert.Zero(t, calls)
	assert.False(t, result.Success)
	assert.Equal(t, "boom", result.Action)
	assert.Equal(t, context.Canceled.Error(), result.Message)
}
