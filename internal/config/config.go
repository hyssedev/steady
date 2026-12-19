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

	if err := yaml.Load(data, &raw, yaml.WithKnownFields()); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	monitors, monitorsErr := parseMonitors(raw.Monitors)

	if err := errors.Join(validateSettings(raw), monitorsErr); err != nil {
		return Config{}, err
	}

	return Config{
		Listen:   raw.Listen,
		Interval: raw.Interval,
		Timeout:  raw.Timeout,
		Monitors: monitors,
	}, nil
}

func validateSettings(raw rawConfig) error {
	var errs []error

	if raw.Listen == "" {
		errs = append(errs, errors.New("empty listen"))
	}

	if raw.Interval <= 0 {
		errs = append(errs, errors.New("interval must be greater than zero"))
	}

	if raw.Timeout <= 0 {
		errs = append(errs, errors.New("timeout must be greater than zero"))
	}

	return errors.Join(errs...)
}

func parseMonitors(raws []rawMonitor) ([]monitor.Monitor, error) {
	if len(raws) == 0 {
		return nil, errors.New("no monitors present")
	}

	var errs []error

	monitors := make([]monitor.Monitor, len(raws))
	seenNames := make(map[string]struct{}, len(raws))
	seenURLs := make(map[string]struct{}, len(raws))

	for i, m := range raws {
		if m.Name == "" {
			errs = append(errs, fmt.Errorf("monitor %d has an empty name", i+1))
			continue
		}

		if _, ok := seenNames[m.Name]; ok {
			errs = append(errs, fmt.Errorf("duplicate monitor name %q", m.Name))
			continue
		}

		seenNames[m.Name] = struct{}{}

		u, err := parseURL(m.RawURL)
		if err != nil {
			errs = append(errs, fmt.Errorf("monitor %q: %w", m.Name, err))
			continue
		}

		if _, ok := seenURLs[u.String()]; ok {
			errs = append(errs, fmt.Errorf("monitor %q has a duplicate URL", m.Name))
			continue
		}

		seenURLs[u.String()] = struct{}{}

		monitors[i] = monitor.Monitor{
			Name: m.Name,
			URL:  u,
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return monitors, nil
}

func parseURL(raw string) (*url.URL, error) {
	u, err := url.ParseRequestURI(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}

	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("URL must be a valid http or https URL")
	}

	if u.User != nil {
		return nil, errors.New("URL must not contain credentials")
	}

	return u, nil
}
