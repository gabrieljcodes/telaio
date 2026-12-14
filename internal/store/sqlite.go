package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var ErrNotFound = errors.New("record not found")

type Store struct {
	db *sql.DB
}

type MediaAsset struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`       // upload | output | thumb
	MediaType string  `json:"media_type"` // image | video | audio
	OrigName  string  `json:"orig_name"`
	RelPath   string  `json:"rel_path"`
	SHA256    string  `json:"sha256"`
	Bytes     int64   `json:"bytes"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Frames    int     `json:"frames"`
	FPS       float64 `json:"fps"`
	DurationS float64 `json:"duration_s"`
	HasAudio  bool    `json:"has_audio"`
	CreatedAt int64   `json:"created_at"`
}

type Job struct {
	ID             string  `json:"id"`
	Mode           string  `json:"mode"`
	Status         string  `json:"status"`
	Progress       int     `json:"progress"`
	Stage          string  `json:"stage"`
	ProfileHash    string  `json:"profile_hash"`
	ExecutionPath  string  `json:"execution_path"`
	SpecJSON       string  `json:"spec_json"`
	CLICommand     string  `json:"cli_command"`
	OutputMediaID  *string `json:"output_media_id,omitempty"`
	CompareMediaID *string `json:"compare_media_id,omitempty"`
	MetricsJSON    string  `json:"metrics_json"`
	ErrorMsg       string  `json:"error_msg,omitempty"`
	CreatedAt      int64   `json:"created_at"`
	StartedAt      *int64  `json:"started_at,omitempty"`
	CompletedAt    *int64  `json:"completed_at,omitempty"`
}

type JobFilter struct {
	Mode   string
	Status string
	Limit  int
	Offset int
}

type Recipe struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Mode       string `json:"mode"`
	ParamsJSON string `json:"params_json"`
	Pinned     bool   `json:"pinned"`
	CreatedAt  int64  `json:"created_at"`
}

type Download struct {
	ID              string `json:"id"`
	CatalogID       string `json:"catalog_id"`
	HFRepo          string `json:"hf_repo"`
	HFPath          string `json:"hf_path"`
	TargetPath      string `json:"target_path"`
	PartPath        string `json:"part_path"`
	Status          string `json:"status"`
	BytesTotal      int64  `json:"bytes_total"`
	BytesDownloaded int64  `json:"bytes_downloaded"`
	ETag            string `json:"etag"`
	AcceptRanges    bool   `json:"accept_ranges"`
	ChunksJSON      string `json:"chunks_json"`
	ErrorMsg        string `json:"error_msg,omitempty"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// Open opens (or creates) the SQLite database at dbPath with WAL, foreign_keys, and busy_timeout enabled
// on every connection, and applies embedded schema migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve db path: %w", err)
	}
	u := &url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(absPath),
		RawQuery: strings.Join([]string{
			"_pragma=journal_mode(WAL)",
			"_pragma=synchronous(NORMAL)",
			"_pragma=foreign_keys(1)",
			"_pragma=busy_timeout(5000)",
		}, "&"),
	}

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single connection eliminates SQLITE_BUSY write contention across goroutines.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			applied_at INTEGER NOT NULL
		);
	`); err != nil {
		return err
	}

	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix := strings.SplitN(entry.Name(), "_", 2)[0]
		ver, err := strconv.Atoi(prefix)
		if err != nil {
			return fmt.Errorf("invalid migration filename %s: %w", entry.Name(), err)
		}
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, ver).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}

		sqlBytes, err := migrationsFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", entry.Name(), err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, ver, time.Now().Unix()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// --- Settings ---

func (s *Store) SetSetting(ctx context.Context, key, valueJSON string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings(key, value_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at
	`, key, valueJSON, time.Now().Unix())
	return err
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

func (s *Store) GetAllSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value_json FROM settings ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// --- Media Assets ---

func (s *Store) InsertMedia(ctx context.Context, m MediaAsset) error {
	if m.CreatedAt == 0 {
		m.CreatedAt = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media_assets(
			id, kind, media_type, orig_name, rel_path, sha256, bytes,
			width, height, frames, fps, duration_s, has_audio, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, m.ID, m.Kind, m.MediaType, m.OrigName, m.RelPath, m.SHA256, m.Bytes,
		m.Width, m.Height, m.Frames, m.FPS, m.DurationS, boolToInt(m.HasAudio), m.CreatedAt)
	return err
}

func (s *Store) GetMediaByID(ctx context.Context, id string) (*MediaAsset, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, kind, media_type, orig_name, rel_path, sha256, bytes,
		       width, height, frames, fps, duration_s, has_audio, created_at
		FROM media_assets WHERE id = ?
	`, id)
	var m MediaAsset
	var hasAudio int
	err := row.Scan(&m.ID, &m.Kind, &m.MediaType, &m.OrigName, &m.RelPath, &m.SHA256, &m.Bytes,
		&m.Width, &m.Height, &m.Frames, &m.FPS, &m.DurationS, &hasAudio, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	m.HasAudio = hasAudio != 0
	return &m, nil
}

func (s *Store) ListMedia(ctx context.Context, kind string, limit int) ([]MediaAsset, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var (
		rows *sql.Rows
		err  error
	)
	if kind != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, kind, media_type, orig_name, rel_path, sha256, bytes,
			       width, height, frames, fps, duration_s, has_audio, created_at
			FROM media_assets WHERE kind = ? ORDER BY created_at DESC LIMIT ?
		`, kind, limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, kind, media_type, orig_name, rel_path, sha256, bytes,
			       width, height, frames, fps, duration_s, has_audio, created_at
			FROM media_assets ORDER BY created_at DESC LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaAsset
	for rows.Next() {
		var m MediaAsset
		var hasAudio int
		if err := rows.Scan(&m.ID, &m.Kind, &m.MediaType, &m.OrigName, &m.RelPath, &m.SHA256, &m.Bytes,
			&m.Width, &m.Height, &m.Frames, &m.FPS, &m.DurationS, &hasAudio, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.HasAudio = hasAudio != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMedia(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM media_assets WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Jobs ---

func (s *Store) InsertJob(ctx context.Context, j Job) error {
	if j.Status == "" {
		j.Status = "queued"
	}
	if j.Stage == "" {
		j.Stage = "queued"
	}
	if j.ExecutionPath == "" {
		j.ExecutionPath = "serve"
	}
	if j.MetricsJSON == "" {
		j.MetricsJSON = "{}"
	}
	if j.CreatedAt == 0 {
		j.CreatedAt = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO jobs(
			id, mode, status, progress, stage, profile_hash, execution_path,
			spec_json, cli_command, output_media_id, compare_media_id,
			metrics_json, error_msg, created_at, started_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, j.ID, j.Mode, j.Status, j.Progress, j.Stage, j.ProfileHash, j.ExecutionPath,
		j.SpecJSON, j.CLICommand, j.OutputMediaID, j.CompareMediaID,
		j.MetricsJSON, j.ErrorMsg, j.CreatedAt, j.StartedAt, j.CompletedAt)
	return err
}

func (s *Store) GetJob(ctx context.Context, id string) (*Job, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, mode, status, progress, stage, profile_hash, execution_path,
		       spec_json, cli_command, output_media_id, compare_media_id,
		       metrics_json, error_msg, created_at, started_at, completed_at
		FROM jobs WHERE id = ?
	`, id)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) ListJobs(ctx context.Context, f JobFilter) ([]Job, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	var (
		clauses []string
		args    []any
	)
	if f.Mode != "" {
		clauses = append(clauses, "mode = ?")
		args = append(args, f.Mode)
	}
	if f.Status != "" {
		clauses = append(clauses, "status = ?")
		args = append(args, f.Status)
	}
	q := `SELECT id, mode, status, progress, stage, profile_hash, execution_path,
	             spec_json, cli_command, output_media_id, compare_media_id,
	             metrics_json, error_msg, created_at, started_at, completed_at
	      FROM jobs`
	if len(clauses) > 0 {
		q += " WHERE " + strings.Join(clauses, " AND ")
	}
	q += " ORDER BY created_at DESC, rowid DESC LIMIT ? OFFSET ?"
	args = append(args, f.Limit, f.Offset)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) UpdateJobProgress(ctx context.Context, id string, status, stage string, progress int) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = ?, stage = ?, progress = ?, started_at = COALESCE(started_at, ?)
		WHERE id = ? AND status IN ('queued', 'running')
	`, status, stage, progress, now, id)
	return err
}

func (s *Store) CompleteJob(ctx context.Context, id string, outputMediaID *string, metricsJSON string) error {
	if metricsJSON == "" {
		metricsJSON = "{}"
	}
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'completed', stage = 'completed', progress = 100,
		    output_media_id = ?, metrics_json = ?, error_msg = '',
		    completed_at = ?
		WHERE id = ? AND status IN ('queued', 'running')
	`, outputMediaID, metricsJSON, now, id)
	return err
}

func (s *Store) FailJob(ctx context.Context, id, errMsg string) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'failed', stage = 'failed', error_msg = ?, completed_at = ?
		WHERE id = ? AND status IN ('queued', 'running')
	`, errMsg, now, id)
	return err
}

func (s *Store) CancelJob(ctx context.Context, id string) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'cancelled', stage = 'cancelled', completed_at = ?
		WHERE id = ? AND status IN ('queued', 'running')
	`, now, id)
	return err
}

func (s *Store) DeleteJob(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RecoverInterruptedJobs marks any jobs left in 'running' status from a prior crash/shutdown as 'failed'.
func (s *Store) RecoverInterruptedJobs(ctx context.Context) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'failed', stage = 'failed',
		    error_msg = 'interrupted by server shutdown',
		    completed_at = ?
		WHERE status = 'running'
	`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// --- Recipes ---

func (s *Store) UpsertRecipe(ctx context.Context, r Recipe) error {
	if r.CreatedAt == 0 {
		r.CreatedAt = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO recipes(id, name, mode, params_json, pinned, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			mode = excluded.mode,
			params_json = excluded.params_json,
			pinned = excluded.pinned
	`, r.ID, r.Name, r.Mode, r.ParamsJSON, boolToInt(r.Pinned), r.CreatedAt)
	return err
}

func (s *Store) ListRecipes(ctx context.Context, mode string) ([]Recipe, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if mode != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, name, mode, params_json, pinned, created_at
			FROM recipes WHERE mode = ? ORDER BY pinned DESC, created_at DESC
		`, mode)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, name, mode, params_json, pinned, created_at
			FROM recipes ORDER BY pinned DESC, created_at DESC
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recipe
	for rows.Next() {
		var r Recipe
		var pinned int
		if err := rows.Scan(&r.ID, &r.Name, &r.Mode, &r.ParamsJSON, &pinned, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Pinned = pinned != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteRecipe(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM recipes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Downloads ---

func (s *Store) InsertDownload(ctx context.Context, d Download) error {
	now := time.Now().Unix()
	if d.Status == "" {
		d.Status = "queued"
	}
	if d.ChunksJSON == "" {
		d.ChunksJSON = "[]"
	}
	if d.CreatedAt == 0 {
		d.CreatedAt = now
	}
	if d.UpdatedAt == 0 {
		d.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO downloads(
			id, catalog_id, hf_repo, hf_path, target_path, part_path, status,
			bytes_total, bytes_downloaded, etag, accept_ranges, chunks_json,
			error_msg, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, d.ID, d.CatalogID, d.HFRepo, d.HFPath, d.TargetPath, d.PartPath, d.Status,
		d.BytesTotal, d.BytesDownloaded, d.ETag, boolToInt(d.AcceptRanges), d.ChunksJSON,
		d.ErrorMsg, d.CreatedAt, d.UpdatedAt)
	return err
}

func (s *Store) GetDownload(ctx context.Context, id string) (*Download, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, catalog_id, hf_repo, hf_path, target_path, part_path, status,
		       bytes_total, bytes_downloaded, etag, accept_ranges, chunks_json,
		       error_msg, created_at, updated_at
		FROM downloads WHERE id = ?
	`, id)
	d, err := scanDownload(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func (s *Store) ListDownloads(ctx context.Context, limit int) ([]Download, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, catalog_id, hf_repo, hf_path, target_path, part_path, status,
		       bytes_total, bytes_downloaded, etag, accept_ranges, chunks_json,
		       error_msg, created_at, updated_at
		FROM downloads ORDER BY created_at DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Download
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDownloadProgress(ctx context.Context, id string, bytesDownloaded, bytesTotal int64, etag string, acceptRanges bool, chunksJSON string) error {
	if chunksJSON == "" {
		chunksJSON = "[]"
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE downloads
		SET bytes_downloaded = ?, bytes_total = ?, etag = ?, accept_ranges = ?,
		    chunks_json = ?, updated_at = ?
		WHERE id = ?
	`, bytesDownloaded, bytesTotal, etag, boolToInt(acceptRanges), chunksJSON, time.Now().Unix(), id)
	return err
}

func (s *Store) UpdateDownloadStatus(ctx context.Context, id, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE downloads
		SET status = ?, error_msg = ?, updated_at = ?
		WHERE id = ?
	`, status, errMsg, time.Now().Unix(), id)
	return err
}

// --- Helpers ---

type rowScanner interface {
	Scan(dest ...any) error
}

func scanJob(r rowScanner) (*Job, error) {
	var j Job
	var outID, cmpID sql.NullString
	var startedAt, completedAt sql.NullInt64
	if err := r.Scan(
		&j.ID, &j.Mode, &j.Status, &j.Progress, &j.Stage, &j.ProfileHash, &j.ExecutionPath,
		&j.SpecJSON, &j.CLICommand, &outID, &cmpID,
		&j.MetricsJSON, &j.ErrorMsg, &j.CreatedAt, &startedAt, &completedAt,
	); err != nil {
		return nil, err
	}
	if outID.Valid {
		j.OutputMediaID = &outID.String
	}
	if cmpID.Valid {
		j.CompareMediaID = &cmpID.String
	}
	if startedAt.Valid {
		j.StartedAt = &startedAt.Int64
	}
	if completedAt.Valid {
		j.CompletedAt = &completedAt.Int64
	}
	return &j, nil
}

func scanDownload(r rowScanner) (*Download, error) {
	var d Download
	var accept int
	if err := r.Scan(
		&d.ID, &d.CatalogID, &d.HFRepo, &d.HFPath, &d.TargetPath, &d.PartPath, &d.Status,
		&d.BytesTotal, &d.BytesDownloaded, &d.ETag, &accept, &d.ChunksJSON,
		&d.ErrorMsg, &d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return nil, err
	}
	d.AcceptRanges = accept != 0
	return &d, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
