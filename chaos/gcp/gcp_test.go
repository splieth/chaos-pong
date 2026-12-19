package gcp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/chaos/chaostest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	ctx    = context.Background()
	live   = chaos.Env{Player: "mario"}
	dryRun = chaos.Env{Player: "mario", DryRun: true}
	marios = map[string]string{chaos.StageTag: "true", chaos.PlayerTag: "mario"}
)

func TestProvider_KeepsToTheRules(t *testing.T) {
	chaostest.TestInfo(t, provider{})
	chaostest.TestCloud(t, func(t *testing.T) chaostest.Cloud { return newFake(t) })
}

// terminate runs the only action of a new stage.
func terminate(t *testing.T, fake *fakeGCP, env chaos.Env) chaos.Result {
	t.Helper()
	stage, err := fake.Open(env)
	require.NoError(t, err)
	defer stage.Close()
	assert.Equal(t, []string{instanceTerminateName}, stage.Actions())
	return stage.Execute(ctx, instanceTerminateName)
}

func TestInstanceTerminate(t *testing.T) {
	fake := newFake(t)
	instance := fake.add(running, marios)

	assert.Equal(t, chaos.Succeeded(instance.Name, "Would delete GCP instance"), terminate(t, fake, dryRun))
	assert.Equal(t, 1, fake.checks)
	assert.Equal(t, []string{instance.Name}, fake.Alive())

	assert.Equal(t, chaos.Succeeded(instance.Name, "Deleted GCP instance"), terminate(t, fake, live))
	assert.Empty(t, fake.Alive())
}

func TestInstanceTerminate_DryRunWithoutPermission(t *testing.T) {
	fake := newFake(t)
	instance := fake.add(running, marios)
	fake.forbidden = true

	result := terminate(t, fake, dryRun)

	assert.Equal(t, chaos.Failed(instance.Name, "the permission compute.instances.delete is missing"), result)
}

func TestInstanceTerminate_OnlyRunningInstances(t *testing.T) {
	fake := newFake(t)
	fake.add("TERMINATED", marios)
	fake.add("STOPPING", marios)

	stage, err := fake.Open(live)

	require.NoError(t, err)
	assert.Zero(t, stage.Total())
	assert.Equal(t,
		chaos.Failed("", "no running instances labeled chaos-engine=true and chaos-engine-player=mario"),
		stage.Execute(ctx, instanceTerminateName))
}

func TestInstanceTerminate_Failures(t *testing.T) {
	tests := map[string]struct {
		operation string
		env       chaos.Env
		target    bool
		want      string
	}{
		"list":        {"list", live, false, "listing instances: "},
		"delete":      {"delete", live, true, "deleting instance: "},
		"permissions": {"testIamPermissions", dryRun, true, "checking permissions: "},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fake := newFake(t)
			instance := fake.add(running, marios)
			stage, err := fake.Open(tt.env)
			require.NoError(t, err)
			fake.fail[tt.operation] = true

			result := stage.Execute(ctx, instanceTerminateName)

			assert.False(t, result.Success)
			assert.Equal(t, tt.target, result.Target == instance.Name, result.Target)
			assert.Contains(t, result.Message, tt.want)
			assert.Contains(t, result.Message, "denied")
			assert.Equal(t, []string{instance.Name}, fake.Alive())
		})
	}
}

// closer counts how often the connections of a client were closed.
type closer struct {
	http.RoundTripper
	closed int
}

func (c *closer) CloseIdleConnections() { c.closed++ }

func TestClose_LetsGoOfTheConnections(t *testing.T) {
	fake := newFake(t)
	fake.add(running, marios)
	connections := &closer{RoundTripper: http.DefaultTransport}
	newClient = func() (*compute, error) {
		return &compute{http: &http.Client{Transport: connections}, endpoint: fake.url}, nil
	}
	stage, err := fake.Open(live)
	require.NoError(t, err)

	require.NoError(t, stage.Close())

	assert.Equal(t, 1, connections.closed)
}

func TestOpen_Errors(t *testing.T) {
	fake := newFake(t)
	fake.add(running, marios)

	_, err := provider{}.Open(ctx, live, chaos.ProviderConfig{Options: map[string]string{"project": fakeProject, "zone": "mars-1"}})
	assert.ErrorContains(t, err, "listing instances")

	fake.fail["list"] = true
	_, err = fake.Open(live)
	assert.ErrorContains(t, err, "denied")

	noCredentials := errors.New("no credentials")
	newClient = func() (*compute, error) { return nil, noCredentials }
	_, err = fake.Open(live)
	assert.ErrorIs(t, err, noCredentials)
}
