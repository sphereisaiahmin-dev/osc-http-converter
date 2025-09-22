package main

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the root configuration for the OSC to HTTP bridge.
type Config struct {
	OSC     OSCConfig     `yaml:"osc"`
	HTTP    HTTPConfig    `yaml:"http"`
	Logging LoggingConfig `yaml:"logging"`
	Routes  []RouteConfig `yaml:"routes"`
}

// OSCConfig contains the OSC server options.
type OSCConfig struct {
	ListenAddress string `yaml:"listen_address"`
}

// HTTPConfig contains the HTTP client configuration used to talk to VLC.
type HTTPConfig struct {
	BaseURL  string        `yaml:"base_url"`
	Username string        `yaml:"username"`
	Password string        `yaml:"password"`
	Timeout  time.Duration `yaml:"timeout"`
}

// LoggingConfig controls how structured bridge events are recorded.
type LoggingConfig struct {
	Destination  string `yaml:"destination"`
	FilePath     string `yaml:"file_path"`
	DatabasePath string `yaml:"database_path"`
}

// RouteConfig maps OSC addresses to HTTP requests.
type RouteConfig struct {
	Address     string            `yaml:"address"`
	Method      string            `yaml:"method"`
	Path        string            `yaml:"path"`
	Query       map[string]string `yaml:"query"`
	Body        string            `yaml:"body"`
	Headers     map[string]string `yaml:"headers"`
	Description string            `yaml:"description"`
}

// LoadConfig loads configuration from the provided YAML file path.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	applyDefaults(&cfg)

	return &cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.OSC.ListenAddress == "" {
		cfg.OSC.ListenAddress = ":9000"
	}
	if cfg.HTTP.Timeout == 0 {
		cfg.HTTP.Timeout = 5 * time.Second
	}
	if cfg.HTTP.BaseURL == "" {
		cfg.HTTP.BaseURL = "http://localhost:8080"
	}
	if cfg.Logging.Destination == "" {
		cfg.Logging.Destination = loggingDestConsole
	}
	for i := range cfg.Routes {
		if cfg.Routes[i].Method == "" {
			cfg.Routes[i].Method = httpMethodGet
		}
	}
}
