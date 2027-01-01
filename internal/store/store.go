// Package store persists listings in SQLite and deduplicates them.
package store

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"govjob-tracker/internal/source"
)

const schema = `
CREATE TABLE IF NOT EXISTS jobs(
  hash TEXT PRIMARY KEY, source TEXT, title TEXT, url TEXT, raw_url TEXT,
  published TEXT, category TEXT, first_seen INTEGER,
  matched INTEGER, notified INTEGER, is_read INTEGER);
CREATE TABLE IF NOT EXISTS seeded(source TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT);`

type Store struct{ db *sql.DB }

type Job struct {
	source.JobListing
	Hash      string
	FirstSeen time.Time
	Read      bool
}

// Dir is where the database and PDFs live.
func Dir() (string, error) {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "govjob-tracker"), nil
}

func Open() (*Store, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(dir, "jobs.db")+"?_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init db: %w", err)
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func Hash(j source.JobListing) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(j.Source+"\x00"+j.URL+"\x00"+j.Title)))
}

// Save inserts unseen listings. A source's first successful fetch (or reseed)
// is stored silently, so you never get a flood of old posts.
func (s *Store) Save(src string, jobs []source.JobListing, match func(string) bool, reseed bool) (seededNow bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM seeded WHERE source=?`, src).Scan(&n); err != nil {
		return false, err
	}
	silent := n == 0 || reseed
	for _, j := range jobs {
		m := match(j.Title)
		done := silent || !m
		_, err := tx.Exec(`INSERT OR IGNORE INTO jobs VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			Hash(j), j.Source, j.Title, j.URL, j.RawURL, j.PublishedDate, j.Category,
			time.Now().Unix(), m, done, done)
		if err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO seeded VALUES(?)`, src); err != nil {
		return false, err
	}
	return silent, tx.Commit()
}

type Filter struct {
	Source          string
	Days, Limit     int
	Unread, Pending bool
	All             bool
}

func (s *Store) List(f Filter) ([]Job, error) {
	where, args := []string{"1=1"}, []any{}
	add := func(cond string, v ...any) { where, args = append(where, cond), append(args, v...) }
	if !f.All {
		add("matched=1")
	}
	if f.Source != "" {
		add("source=?", f.Source)
	}
	if f.Days > 0 {
		add("first_seen>=?", time.Now().AddDate(0, 0, -f.Days).Unix())
	}
	if f.Unread {
		add("is_read=0")
	}
	if f.Pending {
		add("notified=0")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1
	}
	rows, err := s.db.Query(`SELECT hash,source,title,url,raw_url,published,category,first_seen,is_read
		FROM jobs WHERE `+strings.Join(where, " AND ")+` ORDER BY first_seen DESC, rowid LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		var ts int64
		if err := rows.Scan(&j.Hash, &j.Source, &j.Title, &j.URL, &j.RawURL,
			&j.PublishedDate, &j.Category, &ts, &j.Read); err != nil {
			return nil, err
		}
		j.FirstSeen = time.Unix(ts, 0)
		out = append(out, j)
	}
	return out, rows.Err()
}

// Mark sets column "notified" or "is_read" for the given jobs.
func (s *Store) Mark(column string, jobs []Job) error {
	if column != "notified" && column != "is_read" {
		return fmt.Errorf("bad column %q", column)
	}
	for _, j := range jobs {
		if _, err := s.db.Exec(`UPDATE jobs SET `+column+`=1 WHERE hash=?`, j.Hash); err != nil {
			return err
		}
	}
	return nil
}

// Find returns the single job whose hash starts with prefix.
func (s *Store) Find(prefix string) (Job, error) {
	all, err := s.List(Filter{All: true})
	if err != nil {
		return Job{}, err
	}
	var found []Job
	for _, j := range all {
		if prefix != "" && strings.HasPrefix(j.Hash, strings.ToLower(prefix)) {
			found = append(found, j)
		}
	}
	if len(found) != 1 {
		return Job{}, fmt.Errorf("id %q matches %d jobs", prefix, len(found))
	}
	return found[0], nil
}

func (s *Store) LastSyncDay() (day string) {
	_ = s.db.QueryRow(`SELECT v FROM meta WHERE k='day'`).Scan(&day) // empty if never
	return day
}

func (s *Store) SetLastSyncDay(day string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO meta VALUES('day',?)`, day)
	return err
}
