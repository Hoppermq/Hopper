// Package config represent the configuration package.
package config

import (
	"embed"
	"fmt"

	"github.com/zixyos/goloader/config"
)

//go:embed *.toml
var configFs embed.FS

// ClientConfig identifies the client.
type ClientConfig struct {
	Environment string `koanf:"environment"`
	Name        string `koanf:"name"`
	Version     string `koanf:"version"`
	MaxRetries  int    `koanf:"maxRetries"`
	Timeout     int    `koanf:"timeout"`
}

// TransportConfig holds the settings used to reach the broker.
type TransportConfig struct {
	Protocol  string `koanf:"protocol"`
	Host      string `koanf:"host"`
	Port      int    `koanf:"port"`
	Keepalive string `koanf:"keepalive"`
	Heartbeat string `koanf:"heartbeat"`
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

// LoadConfig reads the embedded configuration for the current APP_ENV.
func LoadConfig() (*ClientConfiguration, error) {
	var cfg ClientConfiguration

	if err := config.Load(&cfg, config.WithFs(configFs)); err != nil {
		return nil, fmt.Errorf("load client config: %w", err)
	}

	return &cfg, nil
}
