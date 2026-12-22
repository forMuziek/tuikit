package rss

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS feeds (
	id            INTEGER PRIMARY KEY,
	url           TEXT NOT NULL UNIQUE,
	title         TEXT NOT NULL DEFAULT '',
	site          TEXT NOT NULL DEFAULT '',
	etag          TEXT NOT NULL DEFAULT '',
	last_modified TEXT NOT NULL DEFAULT '',
	fetched       INTEGER NOT NULL DEFAULT 0,
	error         TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS items (
	id        INTEGER PRIMARY KEY,
	feed_id   INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
	guid      TEXT NOT NULL,
	title     TEXT NOT NULL,
	link      TEXT NOT NULL,
	published INTEGER NOT NULL,
	content   TEXT NOT NULL,
	read      INTEGER NOT NULL DEFAULT 0,
	UNIQUE (feed_id, guid)
);
CREATE INDEX IF NOT EXISTS items_feed_published ON items (feed_id, published DESC);
`

// migrations run once each, in order, tracked by PRAGMA user_version. Append
// only: databases in the wild have already run the earlier entries.
var migrations = []string{
	`ALTER TABLE items ADD COLUMN page TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE feeds ADD COLUMN next_fetch INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE feeds ADD COLUMN fails INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE feeds ADD COLUMN ttl INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE feeds ADD COLUMN skip_hours TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE feeds ADD COLUMN skip_days TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE feeds ADD COLUMN name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE feeds ADD COLUMN color INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE feeds ADD COLUMN grp TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE feeds ADD COLUMN auth TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE collapsed (grp TEXT PRIMARY KEY)`,
}

type Feed struct {
	ID  int64
	URL string
	// Title is the feed's own, refreshed on every fetch; Name is the user's,
	// empty to follow Title.
	Title string
	Name  string
	// Color is an ANSI palette slot, 0 for none; the terminal theme picks
	// the actual colour.
	Color int
	Group string
	// Auth is sent as the Authorization header, for private feeds.
	Auth         string
	Site         string
	ETag         string
	LastModified string
	Fetched      time.Time
	Error        string
	// NextFetch is when the feed is due again; zero means now.
	NextFetch time.Time
	// Fails counts fetches that failed in a row.
	Fails int
	// TTL, SkipHours (GMT) and SkipDays are what an RSS 2.0 feed asks of
	// readers; kept from the last full fetch because a 304 has no body.
	TTL       time.Duration
	SkipHours []int
	SkipDays  []time.Weekday
	Unread    int
}

// Label is what to call the feed: the user's name, else its own title, else
// its address.
func (f Feed) Label() string {
	switch {
	case f.Name != "":
		return f.Name
	case f.Title != "":
		return f.Title
	}
	return f.URL
}

type Item struct {
	ID        int64
	FeedID    int64
	FeedTitle string
	FeedColor int
	GUID      string
	Title     string
	Link      string
	Published time.Time
	Content   string
	// Page is the article extracted from Link, empty until first opened.
	Page string
	Read bool
}

// AllFeeds is the feed ID that stands for every feed.
const AllFeeds int64 = 0

// Selection picks items: one feed, one group, or with both zero every feed.
type Selection struct {
	Feed  int64
	Group string
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	// Fetches run concurrently; one connection serialises the writes instead of
	// surfacing SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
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

func (s *Store) AddFeed(url string) (int64, error) {
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO feeds (url) VALUES (?)`, url); err != nil {
		return 0, err
	}
	var id int64
	err := s.db.QueryRow(`SELECT id FROM feeds WHERE url = ?`, url).Scan(&id)
	return id, err
}

func (s *Store) RemoveFeed(id int64) error {
	_, err := s.db.Exec(`DELETE FROM feeds WHERE id = ?`, id)
	return err
}

func (s *Store) Feeds() ([]Feed, error) {
	rows, err := s.db.Query(`
		SELECT f.id, f.url, f.title, f.name, f.color, f.grp, f.auth, f.site, f.etag, f.last_modified, f.fetched, f.error, f.next_fetch, f.fails,
		       f.ttl, f.skip_hours, f.skip_days, (SELECT count(*) FROM items i WHERE i.feed_id = f.id AND NOT i.read)
		FROM feeds f
		ORDER BY f.grp != '', lower(f.grp), lower(coalesce(nullif(f.name, ''), nullif(f.title, ''), f.url))`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Feed
	for rows.Next() {
		var f Feed
		var fetched, next, ttl int64
		var hours, days string
		if err := rows.Scan(&f.ID, &f.URL, &f.Title, &f.Name, &f.Color, &f.Group, &f.Auth, &f.Site, &f.ETag, &f.LastModified, &fetched, &f.Error, &next, &f.Fails,
			&ttl, &hours, &days, &f.Unread); err != nil {
			return nil, err
		}
		f.Fetched, f.NextFetch = unix(fetched), unix(next)
		f.TTL = time.Duration(ttl) * time.Minute
		for _, h := range strings.Fields(hours) {
			if n, err := strconv.Atoi(h); err == nil {
				f.SkipHours = append(f.SkipHours, n)
			}
		}
		for _, d := range strings.Fields(days) {
			if n, err := strconv.Atoi(d); err == nil {
				f.SkipDays = append(f.SkipDays, time.Weekday(n))
			}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Items lists the selected items newest first.
func (s *Store) Items(sel Selection) ([]Item, error) {
	rows, err := s.db.Query(`
		SELECT i.id, i.feed_id, coalesce(nullif(f.name, ''), f.title), f.color,
		       i.guid, i.title, i.link, i.published, i.content, i.page, i.read
		FROM items i JOIN feeds f ON f.id = i.feed_id
		WHERE (? = 0 OR i.feed_id = ?) AND (? = '' OR f.grp = ?)
		ORDER BY i.published DESC, i.id DESC`, sel.Feed, sel.Feed, sel.Group, sel.Group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var it Item
		var published int64
		if err := rows.Scan(&it.ID, &it.FeedID, &it.FeedTitle, &it.FeedColor, &it.GUID, &it.Title, &it.Link, &published, &it.Content, &it.Page, &it.Read); err != nil {
			return nil, err
		}
		it.Published = unix(published)
		out = append(out, it)
	}
	return out, rows.Err()
}

// MarkAllRead marks the selected unread items read and says how many it
// changed.
func (s *Store) MarkAllRead(sel Selection) (int64, error) {
	res, err := s.db.Exec(`
		UPDATE items SET read = 1
		WHERE NOT read AND (? = 0 OR feed_id = ?) AND (? = '' OR feed_id IN (SELECT id FROM feeds WHERE grp = ?))`,
		sel.Feed, sel.Feed, sel.Group, sel.Group)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// recentPublished lists the publish times of a feed's newest n items, newest
// first.
func (s *Store) recentPublished(feedID int64, n int) ([]time.Time, error) {
	rows, err := s.db.Query(`SELECT published FROM items WHERE feed_id = ? ORDER BY published DESC LIMIT ?`, feedID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var p int64
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, unix(p))
	}
	return out, rows.Err()
}

func (s *Store) setSchedule(feedID int64, next time.Time, fails int) error {
	_, err := s.db.Exec(`UPDATE feeds SET next_fetch = ?, fails = ? WHERE id = ?`, next.Unix(), fails, feedID)
	return err
}

func (s *Store) SetColor(feedID int64, color int) error {
	_, err := s.db.Exec(`UPDATE feeds SET color = ? WHERE id = ?`, color, feedID)
	return err
}

func (s *Store) SetAuth(feedID int64, auth string) error {
	_, err := s.db.Exec(`UPDATE feeds SET auth = ? WHERE id = ?`, auth, feedID)
	return err
}

// RenameGroup moves every feed in group old to group new, folded or not as
// old was.
func (s *Store) RenameGroup(old, new string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE feeds SET grp = ? WHERE grp = ?`, new, old); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE OR REPLACE collapsed SET grp = ? WHERE grp = ?`, new, old); err != nil {
		return err
	}
	return tx.Commit()
}

// Collapsed lists the groups folded shut in the feeds pane.
func (s *Store) Collapsed() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT grp FROM collapsed`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out[g] = true
	}
	return out, rows.Err()
}

func (s *Store) SetCollapsed(group string, collapsed bool) error {
	q := `DELETE FROM collapsed WHERE grp = ?`
	if collapsed {
		q = `INSERT OR IGNORE INTO collapsed (grp) VALUES (?)`
	}
	_, err := s.db.Exec(q, group)
	return err
}

// SetGroup files a feed under group; empty takes it out of any.
func (s *Store) SetGroup(feedID int64, group string) error {
	_, err := s.db.Exec(`UPDATE feeds SET grp = ? WHERE id = ?`, group, feedID)
	return err
}

// SetName names a feed; an empty name follows the feed's own title again.
func (s *Store) SetName(feedID int64, name string) error {
	_, err := s.db.Exec(`UPDATE feeds SET name = ? WHERE id = ?`, name, feedID)
	return err
}

func (s *Store) SetPage(itemID int64, page string) error {
	_, err := s.db.Exec(`UPDATE items SET page = ? WHERE id = ?`, page, itemID)
	return err
}

func (s *Store) SetRead(itemID int64, read bool) error {
	_, err := s.db.Exec(`UPDATE items SET read = ? WHERE id = ?`, read, itemID)
	return err
}

// saveFetch records a fetch outcome. A nil items slice (304 or error) leaves
// the stored items alone.
func (s *Store) saveFetch(f Feed, items []Item) (added int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		UPDATE feeds SET title = ?, site = ?, etag = ?, last_modified = ?, fetched = ?, error = ?,
			ttl = ?, skip_hours = ?, skip_days = ?
		WHERE id = ?`,
		f.Title, f.Site, f.ETag, f.LastModified, f.Fetched.Unix(), f.Error,
		int64(f.TTL/time.Minute), joinInts(f.SkipHours), joinInts(f.SkipDays), f.ID); err != nil {
		return 0, err
	}
	for _, it := range items {
		res, err := tx.Exec(`
			INSERT INTO items (feed_id, guid, title, link, published, content) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (feed_id, guid) DO NOTHING`,
			f.ID, it.GUID, it.Title, it.Link, it.Published.Unix(), it.Content)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			added++
			continue
		}
		// Known items take edited text but keep read state and first-seen date.
		if _, err := tx.Exec(`UPDATE items SET title = ?, link = ?, content = ? WHERE feed_id = ? AND guid = ?`,
			it.Title, it.Link, it.Content, f.ID, it.GUID); err != nil {
			return 0, err
		}
	}
	return added, tx.Commit()
}

func joinInts[T ~int](ns []T) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(int(n))
	}
	return strings.Join(s, " ")
}

func unix(t int64) time.Time {
	if t == 0 {
		return time.Time{}
	}
	return time.Unix(t, 0)
}
