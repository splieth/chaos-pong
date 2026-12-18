package aws

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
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
	chaostest.TestCloud(t, func(*testing.T) chaostest.Cloud { return &fakeEC2{} })
}

// useAWSConfig replaces the AWS setup of whoever runs the tests.
func useAWSConfig(t *testing.T, content string) {
	t.Helper()
	for _, env := range os.Environ() {
		if name, _, _ := strings.Cut(env, "="); strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "")
		}
	}
	path := filepath.Join(t.TempDir(), "config")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv("AWS_CONFIG_FILE", path)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", path)
}

func TestNewClient(t *testing.T) {
	useAWSConfig(t, "[profile chaos]\nregion = us-east-1\n")

	client, err := newClient(ctx, "eu-central-1", "")
	require.NoError(t, err)
	assert.Equal(t, "eu-central-1", client.Options().Region)

	client, err = newClient(ctx, "eu-central-1", "chaos")
	require.NoError(t, err)
	assert.Equal(t, "eu-central-1", client.Options().Region, "the region of the chaos config wins")
}

func TestNewClient_ProfileHasToExist(t *testing.T) {
	useAWSConfig(t, "[profile chaos]\nregion = us-east-1\n")

	_, err := newClient(ctx, "eu-central-1", "chaso")

	assert.ErrorContains(t, err, "chaso")
}

func TestOpenStage_CountsWhatItsActionsCanDestroy(t *testing.T) {
	tests := map[string]struct {
		configured, actions []string
		total               int
	}{
		"all":       {nil, []string{instanceTerminateName, ebsDestroyName}, 5},
		"instances": {[]string{instanceTerminateName}, []string{instanceTerminateName}, 2},
		"volumes":   {[]string{ebsDestroyName}, []string{ebsDestroyName}, 3},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			client := &fakeEC2{}
			client.addInstance(marios)
			client.addInstance(marios)
			client.addInstance(nil)
			client.addVolume(marios, false)
			client.addVolume(marios, false)
			client.addVolume(marios, false)

			stage, err := openStage(ctx, client, live, chaos.ProviderConfig{Actions: tt.configured})

			require.NoError(t, err)
			assert.Equal(t, tt.total, stage.Total())
			assert.Equal(t, tt.actions, stage.Actions())
		})
	}
}

func TestOpenStage_ListingFails(t *testing.T) {
	denied := errors.New("denied")
	for _, operation := range []string{"DescribeInstances", "DescribeVolumes"} {
		client := &fakeEC2{fail: map[string]error{operation: denied}}

		_, err := openStage(ctx, client, live, chaos.ProviderConfig{})

		assert.ErrorIs(t, err, denied, operation)
	}
}

func TestInstanceTerminate(t *testing.T) {
	for env, want := range map[chaos.Env]string{live: "Terminated EC2 instance", dryRun: "Would terminate EC2 instance"} {
		client := &fakeEC2{}
		instance := client.addInstance(marios)

		result := instanceTerminate{client, env}.Execute(ctx)

		assert.Equal(t, chaos.Succeeded(instance.id, want), result)
		assert.Equal(t, env.DryRun, instance.running)
		assert.Equal(t, env.DryRun, client.dryRuns == 1)
	}
}

func TestEBSDestroy(t *testing.T) {
	for env, want := range map[chaos.Env]string{live: "Destroyed EBS volume", dryRun: "Would destroy EBS volume"} {
		client := &fakeEC2{host: &fakeInstance{id: "i-host"}}
		volume := client.addVolume(marios, true)

		result := ebsDestroy{client, env}.Execute(ctx)

		assert.Equal(t, chaos.Succeeded(volume.id, want), result)
		if env.DryRun {
			assert.Equal(t, []*fakeVolume{volume}, client.volumes)
			assert.True(t, volume.attached)
			assert.Equal(t, 2, client.dryRuns, "detach and delete")
		} else {
			assert.Empty(t, client.volumes)
		}
		require.Len(t, client.detachs, 1)
		assert.Equal(t, "i-host", aws.ToString(client.detachs[0].InstanceId))
		assert.Equal(t, fakeDevice, aws.ToString(client.detachs[0].Device))
		assert.True(t, aws.ToBool(client.detachs[0].Force))
	}
}

func TestEBSDestroy_WaitsForTheDetach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeEC2{host: &fakeInstance{id: "i-host"}, slowDetach: 5}
		volume := client.addVolume(marios, true)
		start := time.Now()

		result := ebsDestroy{client, live}.Execute(t.Context())

		assert.Equal(t, chaos.Succeeded(volume.id, "Destroyed EBS volume"), result)
		assert.Empty(t, client.volumes)
		assert.GreaterOrEqual(t, time.Since(start), 4*time.Second)
	})
}

func TestEBSDestroy_PicksUpWhereATimeoutLeftOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeEC2{host: &fakeInstance{id: "i-host"}, slowDetach: 20}
		volume := client.addVolume(marios, true)
		impatient, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		result := ebsDestroy{client, live}.Execute(impatient)

		assert.False(t, result.Success)
		assert.Equal(t, volume.id, result.Target, "the volume is on its way out")
		assert.Contains(t, result.Message, "waiting for the detach")
		assert.Len(t, client.volumes, 1)

		result = ebsDestroy{client, live}.Execute(t.Context())

		assert.Equal(t, chaos.Succeeded(volume.id, "Destroyed EBS volume"), result)
		assert.Empty(t, client.volumes)
		assert.Len(t, client.detachs, 1, "it was detaching already")
	})
}

func TestEBSDestroy_DetachedVolumesGoToo(t *testing.T) {
	client := &fakeEC2{}
	volume := client.addVolume(marios, false)

	result := ebsDestroy{client, live}.Execute(ctx)

	assert.Equal(t, chaos.Succeeded(volume.id, "Destroyed EBS volume"), result)
	assert.Empty(t, client.detachs)
	assert.Empty(t, client.volumes)
}

func TestActions_Failures(t *testing.T) {
	denied := errors.New("denied")
	tests := map[string]struct {
		operation string
		action    func(api, chaos.Env) action
		want      chaos.Result
	}{
		"list instances": {"DescribeInstances", newTerminate, chaos.Failed("", "listing instances: denied")},
		"terminate":      {"TerminateInstances", newTerminate, chaos.Failed("i-1", "terminating instance: denied")},
		"list volumes":   {"DescribeVolumes", newDestroy, chaos.Failed("", "listing volumes: denied")},
		"detach":         {"DetachVolume", newDestroy, chaos.Failed("vol-2", "detaching volume: denied")},
		"delete":         {"DeleteVolume", newDestroy, chaos.Failed("vol-2", "deleting volume: denied")},
	}
	for name, tt := range tests {
		for _, env := range []chaos.Env{live, dryRun} {
			t.Run(name, func(t *testing.T) {
				client := &fakeEC2{host: &fakeInstance{id: "i-host"}, fail: map[string]error{tt.operation: denied}}
				instance := client.addInstance(marios)
				client.addVolume(marios, true)

				assert.Equal(t, tt.want, tt.action(client, env).Execute(ctx))
				assert.True(t, instance.running)
				assert.Len(t, client.volumes, 1)
			})
		}
	}
}

func TestActions_NothingThere(t *testing.T) {
	client := &fakeEC2{}
	client.addInstance(map[string]string{chaos.StageTag: "true", chaos.PlayerTag: "luigi"})

	assert.Equal(t,
		chaos.Failed("", "no running instances tagged chaos-engine=true and chaos-engine-player=mario"),
		newTerminate(client, live).Execute(ctx))
	assert.Equal(t,
		chaos.Failed("", "no EBS volumes tagged chaos-engine=true and chaos-engine-player=mario"),
		newDestroy(client, live).Execute(ctx))
}

func newTerminate(client api, env chaos.Env) action {
	return instanceTerminate{client, env}
}

func newDestroy(client api, env chaos.Env) action {
	return ebsDestroy{client, env}
}
