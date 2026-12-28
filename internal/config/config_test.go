package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const validConfig = `
listen: ":8080"
interval: 1m
timeout: 5s
monitors:
  - name: Main
    url: https://example.com
`

func TestParse(t *testing.T) {
	t.Parallel()

	want := Config{
		Listen:        ":8080",
		Database:      "steady.db",
		Interval:      time.Minute,
		Timeout:       5 * time.Second,
		Workers:       3,
		RetentionDays: 90,
		PageSize:      10,
		Monitors:      []monitor.Monitor{{Name: "Main", URL: "https://example.com"}},
	}
	custom := want
	custom.Database = "data/custom.db"

	workers := want
	workers.Workers = 10

	debug := want
	debug.LogLevel = slog.LevelDebug

	retention := want
	retention.RetentionDays = 30

	pageSize := want
	pageSize.PageSize = 500

	tests := []struct {
		name    string
		data    string
		want    Config
		wantErr bool
	}{
		{
			name: "valid",
			data: validConfig,
			want: want,
		},
		{
			name: "custom database path",
			data: strings.Replace(validConfig, "listen: \":8080\"", "listen: \":8080\"\ndatabase: data/custom.db", 1),
			want: custom,
		},
		{
			name: "custom workers",
			data: strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nworkers: 10", 1),
			want: workers,
		},
		{
			name: "debug log level",
			data: strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nlog_level: debug", 1),
			want: debug,
		},
		{
			name: "log level is case insensitive",
			data: strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nlog_level: DEBUG", 1),
			want: debug,
		},
		{
			name:    "invalid log level",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nlog_level: loud", 1),
			wantErr: true,
		},
		{
			name:    "negative workers",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nworkers: -1", 1),
			wantErr: true,
		},
		{
			name:    "too many workers",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nworkers: 65", 1),
			wantErr: true,
		},
		{
			name: "custom retention",
			data: strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nretention_days: 30", 1),
			want: retention,
		},
		{
			name:    "negative retention",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nretention_days: -1", 1),
			wantErr: true,
		},
		{
			name:    "too long retention",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\nretention_days: 3651", 1),
			wantErr: true,
		},
		{
			name: "largest page size",
			data: strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\npage_size: 500", 1),
			want: pageSize,
		},
		{
			name:    "negative page size",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\npage_size: -1", 1),
			wantErr: true,
		},
		{
			name:    "too large page size",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 5s\npage_size: 501", 1),
			wantErr: true,
		},
		{
			name:    "malformed yaml",
			data:    "listen: [",
			wantErr: true,
		},
		{
			name:    "empty listen",
			data:    strings.Replace(validConfig, "listen: \":8080\"", "listen: \"\"", 1),
			wantErr: true,
		},
		{
			name:    "invalid interval",
			data:    strings.Replace(validConfig, "interval: 1m", "interval: never", 1),
			wantErr: true,
		},
		{
			name:    "zero interval",
			data:    strings.Replace(validConfig, "interval: 1m", "interval: 0s", 1),
			wantErr: true,
		},
		{
			name:    "invalid timeout",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: never", 1),
			wantErr: true,
		},
		{
			name:    "zero timeout",
			data:    strings.Replace(validConfig, "timeout: 5s", "timeout: 0s", 1),
			wantErr: true,
		},
		{
			name: "no monitors",
			data: strings.Replace(
				validConfig,
				"monitors:\n  - name: Main\n    url: https://example.com",
				"monitors: []",
				1,
			),
			wantErr: true,
		},
		{
			name:    "invalid monitor URL",
			data:    strings.Replace(validConfig, "https://example.com", "://invalid", 1),
			wantErr: true,
		},
		{
			name:    "empty input",
			data:    "",
			wantErr: true,
		},
		{
			name:    "unknown key",
			data:    validConfig + "intervall: 1m\n",
			wantErr: true,
		},
		{
			name:    "empty monitor name",
			data:    strings.Replace(validConfig, "name: Main", "name: \"\"", 1),
			wantErr: true,
		},
		{
			name:    "duplicate monitor name",
			data:    validConfig + "  - name: Main\n    url: https://other.example.com\n",
			wantErr: true,
		},
		{
			name:    "duplicate monitor URL",
			data:    validConfig + "  - name: Other\n    url: https://example.com\n",
			wantErr: true,
		},
		{
			name:    "URL with credentials",
			data:    strings.Replace(validConfig, "https://example.com", "https://user:pass@example.com", 1),
			wantErr: true,
		},
		{
			name:    "non-http scheme",
			data:    strings.Replace(validConfig, "https://example.com", "ftp://example.com", 1),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parse([]byte(tt.data))
			if (err != nil) != tt.wantErr {
				t.Fatalf("parse() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parse() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReadConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.yaml")
	invalidPath := filepath.Join(dir, "invalid.yaml")
	if err := os.WriteFile(validPath, []byte(validConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invalidPath, []byte("listen: ["), 0o600); err != nil {
		t.Fatal(err)
	}

	want := Config{
		Listen:        ":8080",
		Database:      "steady.db",
		Interval:      time.Minute,
		Timeout:       5 * time.Second,
		Workers:       3,
		RetentionDays: 90,
		PageSize:      10,
		Monitors:      []monitor.Monitor{{Name: "Main", URL: "https://example.com"}},
	}
	tests := []struct {
		name    string
		path    string
		want    Config
		wantErr bool
	}{
		{
			name: "valid",
			path: validPath,
			want: want,
		},
		{
			name:    "missing file",
			path:    filepath.Join(dir, "missing.yaml"),
			wantErr: true,
		},
		{
			name:    "invalid config",
			path:    invalidPath,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ReadConfig(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ReadConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReadConfig() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseReportsAllErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		data         string
		want         Config
		wantErr      bool
		wantContains []string
	}{
		{
			name: "settings and monitor errors together",
			data: strings.NewReplacer(
				"listen: \":8080\"", "listen: \"\"",
				"interval: 1m", "interval: 0s",
				"https://example.com", "ftp://example.com",
			).Replace(validConfig),
			wantErr:      true,
			wantContains: []string{"empty listen", "interval must be", "http or https"},
		},
		{
			name: "duplicate name and URL together",
			data: validConfig +
				"  - name: Main\n    url: https://other.example.com\n" +
				"  - name: Other\n    url: https://example.com\n",
			wantErr:      true,
			wantContains: []string{"duplicate monitor name", "duplicate URL"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parse([]byte(tt.data))
			if (err != nil) != tt.wantErr {
				t.Fatalf("parse() error = %v, wantErr %v", err, tt.wantErr)
			}
			for _, sub := range tt.wantContains {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("parse() error = %q, missing %q", err, sub)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parse() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
