package config_test

import (
	"testing"
	"time"

	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/stretchr/testify/require"
)

// A key that does not match its koanf tag is ignored silently, so the loaded values
// are checked rather than the absence of an error.
func TestLoadConfig(t *testing.T) {
	t.Setenv("APP_ENV", "dev")

	cfg, err := config.LoadConfig()
	require.NoError(t, err)

	require.Equal(t, 3, cfg.Client.MaxRetries)
	require.Equal(t, config.TransportConfig{
		Host:                "localhost",
		Port:                5672,
		ReconnectInterval:   5 * time.Second,
		HealthCheckInterval: 30 * time.Second,
		CircuitFailures:     5,
		CircuitTimeout:      time.Minute,
	}, cfg.Transport)
	require.NoError(t, cfg.Transport.Validate())
}
