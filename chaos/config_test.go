package chaos

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadConfig(t *testing.T) {
	yaml := `providers:
  aws:
    enabled: true
    region: "eu-central-1"
    profile: "default"
    actions:
      - ec2-instance-terminate
  gcp:
    enabled: false
    project: "my-project"
    zone: "us-central1-a"
    actions:
      - instance-terminate
`
	path := filepath.Join(t.TempDir(), "chaos.yaml")
	os.WriteFile(path, []byte(yaml), 0644)

	cfg, err := LoadConfig(path)
	assert.NoError(t, err)
	assert.Equal(t, 2, len(cfg.Providers))

	aws := cfg.Providers["aws"]
	assert.True(t, aws.Enabled)
	assert.Equal(t, "eu-central-1", aws.Options["region"])
	assert.Equal(t, "default", aws.Options["profile"])
	assert.Equal(t, []string{"ec2-instance-terminate"}, aws.Actions)

	gcp := cfg.Providers["gcp"]
	assert.False(t, gcp.Enabled)
	assert.Equal(t, "my-project", gcp.Options["project"])
	assert.Equal(t, "us-central1-a", gcp.Options["zone"])
}

func TestLoadConfig_FileNotFound(t *testing.T) {
	_, err := LoadConfig("/nonexistent/path.yaml")
	assert.Error(t, err)
}

func TestProviderConfig_HasAction(t *testing.T) {
	assert.True(t, ProviderConfig{}.HasAction("anything"))

	cfg := ProviderConfig{Actions: []string{"a"}}
	assert.True(t, cfg.HasAction("a"))
	assert.False(t, cfg.HasAction("b"))
}
