package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const aapURL = "https://aap.example.com/api/controller/v2/"

func parse(t *testing.T, args ...string) *Config {
	t.Helper()
	c, err := Parse(append([]string{"--aap.url=" + aapURL, "--aap.token=t"}, args...), "test")
	require.NoError(t, err)
	return c
}

func TestParse_Defaults(t *testing.T) {
	c := parse(t)
	assert.Equal(t, "t", c.Client.Token)
	assert.Equal(t, "aap.example.com", c.OTLP.Cluster)
	assert.Equal(t, "grpc", c.OTLP.Protocol)
	assert.Equal(t, "test", c.OTLP.Version)
	assert.Equal(t, map[string]time.Duration{
		"jobs": 5 * time.Minute, "queue": time.Minute, "platform": 15 * time.Minute, "instances": time.Minute,
	}, c.Collectors)
	assert.True(t, c.Jobs.Templates.Match("anything"))
}

func TestParse_Collectors(t *testing.T) {
	c := parse(t, "--collectors.enabled=jobs, queue", "--collector.jobs.interval=10m",
		"--collector.jobs.include-orgs=Ops", "--collector.platform.exclude-orgs=Dev")
	assert.Equal(t, map[string]time.Duration{"jobs": 10 * time.Minute, "queue": time.Minute}, c.Collectors)
	assert.False(t, c.Jobs.Orgs.Match("Dev"))
	assert.False(t, c.PlatformOrgs.Match("Dev"))
}

func TestParse_TokenFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(f, []byte("from-file\n"), 0o600))
	c, err := Parse([]string{"--aap.url=" + aapURL, "--aap.token-file=" + f}, "test")
	require.NoError(t, err)
	assert.Equal(t, "from-file", c.Client.Token)
}

func TestParse_ProtocolEnvironment(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	assert.Equal(t, "http/protobuf", parse(t).OTLP.Protocol)
	assert.Equal(t, "grpc", parse(t, "--otlp.protocol=grpc").OTLP.Protocol)
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "grpc")
	assert.Equal(t, "grpc", parse(t).OTLP.Protocol)
}

func TestParse_Errors(t *testing.T) {
	base := []string{"--aap.url=" + aapURL, "--aap.token=t"}
	for name, args := range map[string][]string{
		"no token":          {"--aap.url=" + aapURL},
		"unknown collector": append(base, "--collectors.enabled=job"),
		"no collector":      append(base, "--collectors.enabled="),
		"short interval":    append(base, "--collector.queue.interval=1s"),
		"bad regexp":        append(base, "--collector.jobs.include-templates=("),
		"bad log level":     append(base, "--log.level=loud"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(args, "test")
			assert.Error(t, err)
		})
	}
}
