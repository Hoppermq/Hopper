package main

// LoadConfig reads the embedded TOML for the current APP_ENV, so these tests
// set that variable and cannot run in parallel with each other.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	for _, env := range []string{"dev", ""} {
		t.Run("APP_ENV="+env, func(t *testing.T) {
			t.Setenv("APP_ENV", env)

			cfg, err := LoadConfig()
			require.NoError(t, err)

			require.Equal(t, "Hopper", cfg.Service.Name)
			require.Equal(t, "v0.0.1", cfg.Service.Version)

			require.Equal(t, uint16(1024), cfg.EventBus.MaxBuffer)

			require.Equal(t, "tcp-handler", cfg.TCP.ServiceName)
			require.Equal(t, "0.0.0.0", cfg.TCP.Host)
			require.Equal(t, uint16(5672), cfg.TCP.Port)

			require.Equal(t, "hopper-http-server", cfg.HTTP.ServiceName)
			require.Equal(t, 8082, cfg.HTTP.HTTPServer.Port)
			require.Equal(t, 10*time.Second, cfg.HTTP.HTTPServer.WriteTimeout)

			require.Equal(t, "hopper-ui", cfg.UI.ServiceName)
			require.Equal(t, 9092, cfg.UI.HTTPServer.Port)
			require.Negative(t, cfg.UI.HTTPServer.WriteTimeout,
				"the /ping stream must not be cut by a write timeout")
		})
	}
}

func TestLoadConfig_EnvironmentOverridesTheFile(t *testing.T) {
	t.Setenv("APP_ENV", "dev")
	t.Setenv("TCP_PORT", "6000")

	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.Equal(t, uint16(6000), cfg.TCP.Port)
}

func TestLoadConfig_UnknownEnvironment(t *testing.T) {
	t.Setenv("APP_ENV", "prod")

	cfg, err := LoadConfig()
	require.ErrorContains(t, err, "load config")
	require.Nil(t, cfg)
}
