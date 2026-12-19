package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
	"go.yaml.in/yaml/v4"
)

type rawMonitor struct {
	Name   string `yaml:"name"`
	RawURL string `yaml:"url"`
}

type rawConfig struct {
	Listen   string        `yaml:"listen"`
	Interval time.Duration `yaml:"interval"`
	Timeout  time.Duration `yaml:"timeout"`

	Monitors []rawMonitor `yaml:"monitors"`
}

type Config struct {
	Listen   string
	Interval time.Duration
	Timeout  time.Duration

	Monitors []monitor.Monitor
}

func ReadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	return parse(data)
}

func parse(data []byte) (Config, error) {
	var raw rawConfig

	if err := yaml.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	if raw.Listen == "" {
		return Config{}, errors.New("empty listen")
	}

	if raw.Interval <= 0 {
		return Config{}, errors.New("interval must be greater than zero")
	}

	if raw.Timeout <= 0 {
		return Config{}, errors.New("timeout must be greater than zero")
	}

	if len(raw.Monitors) == 0 {
		return Config{}, errors.New("no monitors present")
	}

	monitors, err := parseMonitors(raw.Monitors)
	if err != nil {
		return Config{}, err
	}

	return Config{
		Listen:   raw.Listen,
		Interval: raw.Interval,
		Timeout:  raw.Timeout,
		Monitors: monitors,
	}, nil
}

func parseMonitors(raws []rawMonitor) ([]monitor.Monitor, error) {
	monitors := make([]monitor.Monitor, len(raws))

	for i, m := range raws {
		u, err := url.ParseRequestURI(m.RawURL)
		if err != nil {
			return nil, fmt.Errorf("monitor %q has invalid URL: %w", m.Name, err)
		}

		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("monitor %q must use a valid http or https URL", m.Name)
		}

		monitors[i] = monitor.Monitor{
			Name: m.Name,
			URL:  u,
		}
	}

	return monitors, nil
}
