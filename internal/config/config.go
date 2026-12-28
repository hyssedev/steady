package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/hyssedev/steady/internal/monitor"
)

const (
	defaultDatabase = "steady.db"
	defaultWorkers  = 3
	maxWorkers      = 64

	defaultRetentionDays = 90
	maxRetentionDays     = 3650

	defaultPageSize = 10
	maxPageSize     = 500
)

type Config struct {
	Listen   string        `yaml:"listen"`
	Database string        `yaml:"database"`
	Interval time.Duration `yaml:"interval"`
	Timeout  time.Duration `yaml:"timeout"`
	Workers  int           `yaml:"workers"`
	// the zero value is info, so an unset key needs no default
	LogLevel slog.Level `yaml:"log_level"`

	RetentionDays int `yaml:"retention_days"`
	PageSize      int `yaml:"page_size"`

	Monitors []monitor.Monitor `yaml:"monitors"`
}

func ReadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}

	return parse(data)
}

func parse(data []byte) (Config, error) {
	var cfg Config

	if err := yaml.Load(data, &cfg, yaml.WithKnownFields()); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	if cfg.Database == "" {
		cfg.Database = defaultDatabase
	}

	if cfg.Workers == 0 {
		cfg.Workers = defaultWorkers
	}

	if cfg.RetentionDays == 0 {
		cfg.RetentionDays = defaultRetentionDays
	}

	if cfg.PageSize == 0 {
		cfg.PageSize = defaultPageSize
	}

	if err := validate(cfg); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func validate(cfg Config) error {
	var errs []error

	if cfg.Listen == "" {
		errs = append(errs, errors.New("empty listen"))
	}

	if cfg.Interval <= 0 {
		errs = append(errs, errors.New("interval must be greater than zero"))
	}

	if cfg.Timeout <= 0 {
		errs = append(errs, errors.New("timeout must be greater than zero"))
	}

	if cfg.Workers < 1 || cfg.Workers > maxWorkers {
		errs = append(errs, fmt.Errorf("workers must be between 1 and %d", maxWorkers))
	}

	if cfg.RetentionDays < 1 || cfg.RetentionDays > maxRetentionDays {
		errs = append(errs, fmt.Errorf("retention_days must be between 1 and %d", maxRetentionDays))
	}

	if cfg.PageSize < 1 || cfg.PageSize > maxPageSize {
		errs = append(errs, fmt.Errorf("page_size must be between 1 and %d", maxPageSize))
	}

	errs = append(errs, validateMonitors(cfg.Monitors))

	return errors.Join(errs...)
}

func validateMonitors(monitors []monitor.Monitor) error {
	if len(monitors) == 0 {
		return errors.New("no monitors present")
	}

	var errs []error

	seenNames := make(map[string]struct{}, len(monitors))
	seenURLs := make(map[string]struct{}, len(monitors))

	for i, m := range monitors {
		if m.Name == "" {
			errs = append(errs, fmt.Errorf("monitor %d has an empty name", i+1))
			continue
		}

		if _, ok := seenNames[m.Name]; ok {
			errs = append(errs, fmt.Errorf("duplicate monitor name %q", m.Name))
			continue
		}

		seenNames[m.Name] = struct{}{}

		if err := validateURL(m.URL); err != nil {
			errs = append(errs, fmt.Errorf("monitor %q: %w", m.Name, err))
			continue
		}

		if _, ok := seenURLs[m.URL]; ok {
			errs = append(errs, fmt.Errorf("monitor %q has a duplicate URL", m.Name))
			continue
		}

		seenURLs[m.URL] = struct{}{}
	}

	return errors.Join(errs...)
}

func validateURL(raw string) error {
	u, err := url.ParseRequestURI(raw)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}

	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("URL must be a valid http or https URL")
	}

	if u.User != nil {
		return errors.New("URL must not contain credentials")
	}

	return nil
}
