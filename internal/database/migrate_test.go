package database

import (
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"
)

const schemaStateQuery = `
		SELECT
			(SELECT user_version FROM pragma_user_version),
			(SELECT COALESCE(group_concat(name, ',' ORDER BY name), '') FROM sqlite_schema WHERE type = 'table');`

type schemaState struct {
	Version int
	Tables  string
}

func TestMigrate(t *testing.T) {
	t.Parallel()

	steps := []string{"CREATE TABLE a (x INTEGER);", "CREATE TABLE b (x INTEGER);"}

	tests := []struct {
		name    string
		setup   string
		steps   []string
		want    schemaState
		wantErr bool
	}{
		{
			name:  "new database gets every step",
			steps: steps,
			want:  schemaState{Version: 2, Tables: "a,b"},
		},
		{
			name:  "older version runs only the missing steps",
			setup: "CREATE TABLE a (x INTEGER); PRAGMA user_version = 1;",
			steps: steps,
			want:  schemaState{Version: 2, Tables: "a,b"},
		},
		{
			name:  "current version is left alone",
			setup: "PRAGMA user_version = 2;",
			steps: steps,
			want:  schemaState{Version: 2, Tables: ""},
		},
		{
			name:    "newer version is refused",
			setup:   "PRAGMA user_version = 3;",
			steps:   steps,
			want:    schemaState{Version: 3, Tables: ""},
			wantErr: true,
		},
		{
			name:    "unversioned database with tables is refused",
			setup:   "CREATE TABLE old (x INTEGER);",
			steps:   steps,
			want:    schemaState{Version: 0, Tables: "old"},
			wantErr: true,
		},
		{
			name:    "failed step rolls back every step",
			steps:   []string{"CREATE TABLE a (x INTEGER);", "not sql"},
			want:    schemaState{Version: 0, Tables: ""},
			wantErr: true,
		},
		{
			name:  "real migrations create the schema",
			steps: migrations(),
			want:  schemaState{Version: 1, Tables: "checks,daily_stats,monitors"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := connect(t.Context(), filepath.Join(t.TempDir(), "migrate.db"))
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				if closeErr := db.Close(); closeErr != nil {
					t.Error(closeErr)
				}
			})

			if _, err = db.ExecContext(t.Context(), tt.setup); err != nil {
				t.Fatal(err)
			}

			err = migrate(t.Context(), db, tt.steps, slog.New(slog.DiscardHandler))
			if (err != nil) != tt.wantErr {
				t.Fatalf("migrate() error = %v, wantErr %v", err, tt.wantErr)
			}

			var got schemaState

			if err = db.QueryRowContext(t.Context(), schemaStateQuery).Scan(&got.Version, &got.Tables); err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("schema = %+v, want %+v", got, tt.want)
			}
		})
	}
}
