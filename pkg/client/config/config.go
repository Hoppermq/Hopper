// Package config represent the configuration package.
package config

import (
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/zixyos/goloader/config"
)

//go:embed config.toml
var configFs embed.FS

// ClientConfig identifies the client.
type ClientConfig struct {
	Environment string `koanf:"environment"`
	Name        string `koanf:"name"`
	Version     string `koanf:"version"`
}

// TransportConfig holds the settings used to reach the broker.
type TransportConfig struct {
	Host string `koanf:"host"`
	Port int    `koanf:"port"`

	// ReconnectInterval is how often a lost connection is retried.
	ReconnectInterval time.Duration `koanf:"reconnect_interval"`
	// HealthCheckInterval is how often an idle connection is probed, with TCP
	// keep-alives.
	HealthCheckInterval time.Duration `koanf:"health_check_interval"`
	// CircuitFailures is how many failures in a row pause the reconnections.
	CircuitFailures int `koanf:"circuit_failures"`
	// CircuitTimeout is how long the reconnections stay paused.
	CircuitTimeout time.Duration `koanf:"circuit_timeout"`
}

// Validate reports the first setting the transport cannot run with.
func (c *TransportConfig) Validate() error {
	switch {
	case c.Host == "":
		return errors.New("transport.host is required")
	case c.Port < 1 || c.Port > 65535:
		return fmt.Errorf("transport.port must be between 1 and 65535, got %d", c.Port)
	case c.ReconnectInterval <= 0:
		return errors.New("transport.reconnect_interval must be positive")
	case c.HealthCheckInterval <= 0:
		return errors.New("transport.health_check_interval must be positive")
	case c.CircuitFailures <= 0:
		return errors.New("transport.circuit_failures must be positive")
	case c.CircuitTimeout <= 0:
		return errors.New("transport.circuit_timeout must be positive")
	}

	return nil
}

// SecurityConfig is a placeholder for the TLS settings.
type SecurityConfig struct{}

// AuthConfig is a placeholder for the credentials.
type AuthConfig struct{}

// ClientConfiguration is the whole client configuration.
type ClientConfiguration struct {
	Client    ClientConfig    `koanf:"client"`
	Transport TransportConfig `koanf:"transport"`
	Auth      AuthConfig      `koanf:"auth"`
	Security  SecurityConfig  `koanf:"security"`
}

// Option modifies a ClientConfiguration.
type Option func(*ClientConfiguration)

// PostLoad runs once the configuration is loaded.
func (c *ClientConfiguration) PostLoad() error {
	return nil
}

// LoadConfig returns the SDK defaults, with environment variables such as
// TRANSPORT_HOST and TRANSPORT_PORT taking precedence. The result can be modified
// before it is given to the client.
func LoadConfig() (*ClientConfiguration, error) {
	var cfg ClientConfiguration

	err := config.Load(&cfg, config.WithFs(configFs), config.WithFName("config.toml"))
	if err != nil {
		return nil, fmt.Errorf("load client config: %w", err)
	}

	return &cfg, nil
}
