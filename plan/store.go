package plan

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS items (
	id          INTEGER PRIMARY KEY,
	title       TEXT NOT NULL,
	kind        TEXT NOT NULL DEFAULT 'chore',
	notes       TEXT NOT NULL DEFAULT '',
	category    TEXT NOT NULL DEFAULT '',
	color       INTEGER NOT NULL DEFAULT 0,
	effort      INTEGER NOT NULL DEFAULT 1,
	origin_year INTEGER NOT NULL DEFAULT 0,
	rule_json   TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	archived    INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS completions (
	id             INTEGER PRIMARY KEY,
	item_id        INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
	scheduled_date TEXT NOT NULL DEFAULT '',
	completed_date TEXT NOT NULL,
	skipped        INTEGER NOT NULL DEFAULT 0,
	xp             INTEGER NOT NULL DEFAULT 0,
	created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS completions_item ON completions (item_id, completed_date DESC, id DESC);
CREATE INDEX IF NOT EXISTS completions_sched ON completions (item_id, scheduled_date);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

var migrations = []string{}

type Effort int

const (
	EffortSmall Effort = 1
	EffortMedium Effort = 2
	EffortLarge Effort = 3
)

func (e Effort) XP() int {
	switch e {
	case EffortMedium:
		return 25
	case EffortLarge:
		return 50
	default:
		return 10
	}
}

func (e Effort) Label() string {
	switch e {
	case EffortMedium:
		return "M"
	case EffortLarge:
		return "L"
	default:
		return "S"
	}
}

type Item struct {
	ID         int64
	Title      string
	Kind       Kind
	Notes      string
	Category   string
	Color      int
	Effort     Effort
	OriginYear int
	Rule       Rule
	CreatedAt  time.Time
	Archived   bool
}

type Completion struct {
	ID            int64
	ItemID        int64
	ScheduledDate Date
	CompletedDate Date
	Skipped       bool
	XP            int
	CreatedAt     time.Time
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func migrate(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for ; v < len(migrations); v++ {
		if _, err := db.Exec(migrations[v]); err != nil {
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Items() ([]Item, error) {
	rows, err := s.db.Query(`
		SELECT id, title, kind, notes, category, color, effort, origin_year, rule_json, created_at, archived
		FROM items
		WHERE archived = 0
		ORDER BY lower(title), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func scanItem(rows *sql.Rows) (Item, error) {
	var it Item
	var kindStr, ruleJSON string
	var effortInt int
	var createdUnix int64
	var archivedInt int
	if err := rows.Scan(
		&it.ID, &it.Title, &kindStr, &it.Notes, &it.Category,
		&it.Color, &effortInt, &it.OriginYear, &ruleJSON, &createdUnix, &archivedInt,
	); err != nil {
		return Item{}, err
	}
	it.Kind = Kind(kindStr)
	if it.Kind == "" {
		it.Kind = KindChore
	}
	it.Effort = Effort(effortInt)
	if it.Effort < EffortSmall || it.Effort > EffortLarge {
		it.Effort = EffortSmall
	}
	if err := json.Unmarshal([]byte(ruleJSON), &it.Rule); err != nil {
		return Item{}, fmt.Errorf("item %d rule: %w", it.ID, err)
	}
	it.CreatedAt = time.Unix(createdUnix, 0).UTC()
	it.Archived = archivedInt != 0
	return it, nil
}

func (s *Store) SaveItem(it Item) (Item, error) {
	it.Title = strings.TrimSpace(it.Title)
	if it.Title == "" {
		return Item{}, errors.New("title cannot be empty")
	}
	if it.Kind == "" {
		it.Kind = KindChore
	}
	if it.Effort < EffortSmall || it.Effort > EffortLarge {
		it.Effort = EffortSmall
	}
	if err := it.Rule.Validate(); err != nil {
		return Item{}, err
	}
	ruleBytes, err := json.Marshal(it.Rule)
	if err != nil {
		return Item{}, err
	}
	arch := 0
	if it.Archived {
		arch = 1
	}
	if it.ID == 0 {
		if it.CreatedAt.IsZero() {
			it.CreatedAt = time.Now().UTC()
		}
		res, err := s.db.Exec(`
			INSERT INTO items (title, kind, notes, category, color, effort, origin_year, rule_json, created_at, archived)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			it.Title, string(it.Kind), it.Notes, strings.TrimSpace(it.Category), it.Color, int(it.Effort),
			it.OriginYear, string(ruleBytes), it.CreatedAt.Unix(), arch)
		if err != nil {
			return Item{}, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return Item{}, err
		}
		it.ID = id
		return it, nil
	}
	_, err = s.db.Exec(`
		UPDATE items
		SET title = ?, kind = ?, notes = ?, category = ?, color = ?, effort = ?, origin_year = ?, rule_json = ?, archived = ?
		WHERE id = ?`,
		it.Title, string(it.Kind), it.Notes, strings.TrimSpace(it.Category), it.Color, int(it.Effort),
		it.OriginYear, string(ruleBytes), arch, it.ID)
	if err != nil {
		return Item{}, err
	}
	return it, nil
}

func (s *Store) DeleteItem(id int64) error {
	_, err := s.db.Exec(`DELETE FROM items WHERE id = ?`, id)
	return err
}

func (s *Store) ArchiveItem(id int64, archived bool) error {
	v := 0
	if archived {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE items SET archived = ? WHERE id = ?`, v, id)
	return err
}

func (s *Store) Completions() ([]Completion, error) {
	rows, err := s.db.Query(`
		SELECT id, item_id, scheduled_date, completed_date, skipped, xp, created_at
		FROM completions
		ORDER BY completed_date DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCompletions(rows)
}

func (s *Store) CompletionsForItem(itemID int64, limit int) ([]Completion, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`
		SELECT id, item_id, scheduled_date, completed_date, skipped, xp, created_at
		FROM completions
		WHERE item_id = ?
		ORDER BY completed_date DESC, id DESC
		LIMIT ?`, itemID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCompletions(rows)
}

func scanCompletions(rows *sql.Rows) ([]Completion, error) {
	var out []Completion
	for rows.Next() {
		var c Completion
		var schedStr, compStr string
		var skipInt int
		var createdUnix int64
		if err := rows.Scan(&c.ID, &c.ItemID, &schedStr, &compStr, &skipInt, &c.XP, &createdUnix); err != nil {
			return nil, err
		}
		var err error
		if c.ScheduledDate, err = ParseDate(schedStr); err != nil {
			return nil, err
		}
		if c.CompletedDate, err = ParseDate(compStr); err != nil {
			return nil, err
		}
		c.Skipped = skipInt != 0
		c.CreatedAt = time.Unix(createdUnix, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Complete(item Item, scheduled, completed Date, skipped bool) (Completion, error) {
	if item.ID == 0 {
		return Completion{}, errors.New("cannot complete unsaved item")
	}
	if completed.IsZero() {
		completed = Today()
	}
	xp := 0
	if !skipped && !item.Kind.IsEvent() {
		xp = item.Effort.XP()
		if !scheduled.IsZero() && completed.Before(scheduled) {
			xp += EarlyBonusXP
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Completion{}, err
	}
	defer tx.Rollback()

	if !scheduled.IsZero() {
		if _, err := tx.Exec(`DELETE FROM completions WHERE item_id = ? AND scheduled_date = ?`, item.ID, scheduled.String()); err != nil {
			return Completion{}, err
		}
	} else if item.Rule.Freq == FreqOnce && item.Rule.Anchor.IsZero() {
		if _, err := tx.Exec(`DELETE FROM completions WHERE item_id = ? AND scheduled_date = ''`, item.ID); err != nil {
			return Completion{}, err
		}
	}

	skipInt := 0
	if skipped {
		skipInt = 1
	}
	now := time.Now().UTC()
	res, err := tx.Exec(`
		INSERT INTO completions (item_id, scheduled_date, completed_date, skipped, xp, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		item.ID, scheduled.String(), completed.String(), skipInt, xp, now.Unix())
	if err != nil {
		return Completion{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Completion{}, err
	}
	if err := tx.Commit(); err != nil {
		return Completion{}, err
	}
	return Completion{
		ID:            id,
		ItemID:        item.ID,
		ScheduledDate: scheduled,
		CompletedDate: completed,
		Skipped:       skipped,
		XP:            xp,
		CreatedAt:     now,
	}, nil
}

func (s *Store) Uncomplete(completionID int64) error {
	_, err := s.db.Exec(`DELETE FROM completions WHERE id = ?`, completionID)
	return err
}

func (s *Store) Setting(key string) (string, error) {
	var val string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
