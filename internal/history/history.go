// Package history stores scan reports in a local SQLite database so that
// scans can be listed, re-rendered and compared over time.
//
// The driver is modernc.org/sqlite, a pure-Go port of SQLite: no cgo, so
// `go install` and cross-compilation keep working everywhere.
package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/sssamridhi/repodoctor/internal/diag"
)

// EnvDB overrides the default database location.
const EnvDB = "REPODOCTOR_DB"

// ErrNotFound is returned when no stored scan matches.
var ErrNotFound = errors.New("no stored scan")

// DefaultPath returns $REPODOCTOR_DB, or history.db in the user's
// configuration directory (e.g. ~/.config/repodoctor on Linux,
// %AppData%\repodoctor on Windows).
func DefaultPath() (string, error) {
	if p := os.Getenv(EnvDB); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate history database: %w (set %s)", err, EnvDB)
	}
	return filepath.Join(dir, "repodoctor", "history.db"), nil
}

// Scan is one stored scan, without its full report.
type Scan struct {
	ID          int64        `json:"id"`
	Target      string       `json:"target"`
	StartedAt   time.Time    `json:"started_at"`
	Commit      string       `json:"commit,omitempty"`
	Branch      string       `json:"branch,omitempty"`
	ToolVersion string       `json:"tool_version"`
	DurationMS  int64        `json:"duration_ms"`
	Summary     diag.Summary `json:"summary"`
}

// Store is an open history database. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// migrations are applied in order; PRAGMA user_version records how many
// have run. Never edit an existing entry, only append.
var migrations = []string{
	`CREATE TABLE scans (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		target       TEXT    NOT NULL,
		started_at   TEXT    NOT NULL,
		commit_hash  TEXT    NOT NULL DEFAULT '',
		branch       TEXT    NOT NULL DEFAULT '',
		tool_version TEXT    NOT NULL DEFAULT '',
		duration_ms  INTEGER NOT NULL DEFAULT 0,
		score        INTEGER NOT NULL,
		grade        TEXT    NOT NULL,
		info         INTEGER NOT NULL,
		warn         INTEGER NOT NULL,
		error        INTEGER NOT NULL,
		report       TEXT    NOT NULL
	);
	CREATE INDEX scans_target ON scans(target, id);`,
}

// Open opens (creating if needed) the database at path and brings its
// schema up to date.
func Open(ctx context.Context, path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("history: %w", err)
		}
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("history: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("history: open %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this repodoctor supports (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Save stores r under target and returns the new scan's ID.
func (s *Store) Save(ctx context.Context, target string, r *diag.Report) (int64, error) {
	if target == "" {
		return 0, errors.New("history: empty target")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	var commit, branch string
	if r.Git != nil {
		commit, branch = r.Git.Commit, r.Git.Branch
	}
	if r.Remote != nil {
		branch = r.Remote.Ref
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO scans
		(target, started_at, commit_hash, branch, tool_version, duration_ms, score, grade, info, warn, error, report)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		target, r.StartedAt.UTC().Format(time.RFC3339Nano), commit, branch, r.Tool.Version, r.DurationMS,
		r.Summary.Score, r.Summary.Grade, r.Summary.Info, r.Summary.Warn, r.Summary.Error, string(data))
	if err != nil {
		return 0, fmt.Errorf("history: save: %w", err)
	}
	return res.LastInsertId()
}

const scanColumns = `id, target, started_at, commit_hash, branch, tool_version, duration_ms, score, grade, info, warn, error`

func scanRow(row interface{ Scan(...any) error }) (Scan, error) {
	var sc Scan
	var started string
	err := row.Scan(&sc.ID, &sc.Target, &started, &sc.Commit, &sc.Branch, &sc.ToolVersion, &sc.DurationMS,
		&sc.Summary.Score, &sc.Summary.Grade, &sc.Summary.Info, &sc.Summary.Warn, &sc.Summary.Error)
	if err != nil {
		return sc, err
	}
	sc.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	return sc, nil
}

// List returns up to limit scans of target, newest first. An empty target
// lists every target; limit <= 0 means no limit.
func (s *Store) List(ctx context.Context, target string, limit int) ([]Scan, error) {
	q := "SELECT " + scanColumns + " FROM scans"
	var args []any
	if target != "" {
		q += " WHERE target = ?"
		args = append(args, target)
	}
	q += " ORDER BY id DESC"
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("history: list: %w", err)
	}
	defer rows.Close()
	var out []Scan
	for rows.Next() {
		sc, err := scanRow(rows)
		if err != nil {
			return nil, fmt.Errorf("history: list: %w", err)
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// Get returns the scan with the given ID and its full report.
func (s *Store) Get(ctx context.Context, id int64) (Scan, *diag.Report, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+scanColumns+", report FROM scans WHERE id = ?", id)
	var sc Scan
	var started, data string
	err := row.Scan(&sc.ID, &sc.Target, &started, &sc.Commit, &sc.Branch, &sc.ToolVersion, &sc.DurationMS,
		&sc.Summary.Score, &sc.Summary.Grade, &sc.Summary.Info, &sc.Summary.Warn, &sc.Summary.Error, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return sc, nil, fmt.Errorf("%w with ID %d", ErrNotFound, id)
	}
	if err != nil {
		return sc, nil, fmt.Errorf("history: get %d: %w", id, err)
	}
	sc.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	var r diag.Report
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return sc, nil, fmt.Errorf("history: scan %d has an unreadable report: %w", id, err)
	}
	return sc, &r, nil
}

// Latest returns the newest scan of target with its report.
func (s *Store) Latest(ctx context.Context, target string) (Scan, *diag.Report, error) {
	scans, err := s.List(ctx, target, 1)
	if err != nil {
		return Scan{}, nil, err
	}
	if len(scans) == 0 {
		return Scan{}, nil, fmt.Errorf("%w for %s; run a scan with --save first", ErrNotFound, target)
	}
	return s.Get(ctx, scans[0].ID)
}

// Prune keeps the newest keep scans of target and deletes the rest. It
// returns how many were deleted.
func (s *Store) Prune(ctx context.Context, target string, keep int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM scans WHERE target = ? AND id NOT IN
		(SELECT id FROM scans WHERE target = ? ORDER BY id DESC LIMIT ?)`, target, target, keep)
	if err != nil {
		return 0, fmt.Errorf("history: prune: %w", err)
	}
	return res.RowsAffected()
}

// Diff is the change between two reports of the same target.
type Diff struct {
	// New findings appear in the newer report only; Fixed in the older only.
	New   []diag.Diagnostic `json:"new"`
	Fixed []diag.Diagnostic `json:"fixed"`
	// ScoreDelta is newer score minus older score.
	ScoreDelta int `json:"score_delta"`
}

// Compare diffs two reports. Only WARN and ERROR findings are compared:
// INFO findings are facts whose titles change with every scan ("17 test
// files"). Findings are matched by rule, file and title, not by line, so
// code moving within a file does not count as a change. Repeated identical
// findings are matched by count.
func Compare(older, newer *diag.Report) Diff {
	d := Diff{ScoreDelta: newer.Summary.Score - older.Summary.Score}
	remaining := map[string]int{}
	for _, x := range older.Diagnostics {
		if x.Severity >= diag.Warn {
			remaining[fingerprint(x)]++
		}
	}
	for _, x := range newer.Diagnostics {
		if x.Severity < diag.Warn {
			continue
		}
		k := fingerprint(x)
		if remaining[k] > 0 {
			remaining[k]--
			continue
		}
		d.New = append(d.New, x)
	}
	for _, x := range older.Diagnostics {
		if x.Severity < diag.Warn {
			continue
		}
		k := fingerprint(x)
		if remaining[k] > 0 {
			remaining[k]--
			d.Fixed = append(d.Fixed, x)
		}
	}
	return d
}

func fingerprint(d diag.Diagnostic) string {
	return strings.Join([]string{d.ID, d.File, d.Title}, "\x00")
}
