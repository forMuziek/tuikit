package market

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Cache keeps each symbol's chart per range in a JSON file, with when it
// was read, so a restart shows the last prices at once and asks Yahoo only
// for what is older than its range's Fresh.
type Cache struct{ Dir string }

type cached struct {
	At    time.Time
	Quote Quote
}

func (c Cache) file(symbol string, r Range) string {
	return filepath.Join(c.Dir, url.QueryEscape(symbol)+"-"+r.Name+".json")
}

// Load is the cached chart and when it was read.
func (c Cache) Load(symbol string, r Range) (Quote, time.Time, bool) {
	var e cached
	b, err := os.ReadFile(c.file(symbol, r))
	if err != nil || json.Unmarshal(b, &e) != nil {
		return Quote{}, time.Time{}, false
	}
	return e.Quote, e.At, true
}

func (c Cache) Save(symbol string, r Range, q Quote, at time.Time) error {
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(cached{at, q})
	if err != nil {
		return err
	}
	p := c.file(symbol, r)
	if err := os.WriteFile(p+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// Forget deletes a symbol's charts, for one taken off the list.
func (c Cache) Forget(symbol string) {
	for _, r := range Ranges {
		os.Remove(c.file(symbol, r))
	}
}
