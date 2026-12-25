package main

import (
	"embed"
	"fmt"

	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/internal/mq/transport/tcp"
	"github.com/zixyos/giniservice/http"
	goconfig "github.com/zixyos/goloader/config"
)

// _configFiles holds the per-environment TOML files, compiled into the binary
// so the service has no runtime dependency on its working directory.
//
//go:embed *.toml
var _configFiles embed.FS

// ServiceConfig identifies the running service.
type ServiceConfig struct {
	Name    string `koanf:"name"`
	Version string `koanf:"version"`
}

// Config is the whole application configuration. Each section is the
// configuration type of the component it is injected into, so no component
// depends on this struct.
type Config struct {
	Service  ServiceConfig `koanf:"service"`
	EventBus events.Config `koanf:"eventbus"`
	TCP      tcp.Config    `koanf:"tcp"`
	HTTP     http.Config   `koanf:"http"`
	UI       http.Config   `koanf:"ui"`
}

// LoadConfig reads the configuration for the current APP_ENV from the embedded
// TOML files, with environment variables taking precedence.
func LoadConfig() (*Config, error) {
	var config Config
	if err := goconfig.Load(&config, goconfig.WithFs(_configFiles)); err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	return &config, nil
}
