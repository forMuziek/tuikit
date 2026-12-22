package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/db"
	"tui/widget"
)

const historyMax = 200

// QueryBox is the SQL prompt. Ctrl+S or F5 runs it on the selected connection; ↑
// on the first line and ↓ on the last go through that connection's history.
type QueryBox struct {
	widget.TextArea
	shell *Shell
	at    int // history entry shown, from the newest; -1 the draft
	draft string
}

func (q *QueryBox) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return q.TextArea.Update(ctx, msg)
	}
	s := q.shell
	n, _ := s.tree.Selected()
	hist := s.history[n.Conn]
	row, _ := q.Cursor()
	last := strings.Count(q.Value(), "\n")
	switch {
	case k.String() == "f5":
		ctx.Stop()
		return s.run(ctx, q.Value())
	case k.String() == "up" && row == 0 && q.at+1 < len(hist):
		if q.at == -1 {
			q.draft = q.Value()
			if q.draft == hist[len(hist)-1] && len(hist) > 1 {
				q.at++ // the query just run is already in the box
			}
		}
		q.at++
		q.SetValue(hist[len(hist)-1-q.at])
		ctx.Stop()
		return nil
	case k.String() == "down" && row == last && q.at >= 0:
		q.at--
		if q.at == -1 {
			q.SetValue(q.draft)
		} else {
			q.SetValue(hist[len(hist)-1-q.at])
		}
		ctx.Stop()
		return nil
	}
	return q.TextArea.Update(ctx, msg)
}

func (s *Shell) historyPath() string {
	return filepath.Join(filepath.Dir(s.cfgPath), "db-history.json")
}

func (s *Shell) loadHistory() {
	s.history = map[string][]string{}
	if b, err := os.ReadFile(s.historyPath()); err == nil {
		json.Unmarshal(b, &s.history)
	}
}

// remember adds sql to a connection's history, the newest last, a repeat
// moved to the end. The file is 0600: queries can hold data.
func (s *Shell) remember(conn, sql string) {
	h := s.history[conn]
	for i, x := range h {
		if x == sql {
			h = append(h[:i], h[i+1:]...)
			break
		}
	}
	h = append(h, sql)
	if len(h) > historyMax {
		h = h[len(h)-historyMax:]
	}
	s.history[conn] = h
	if b, err := json.MarshalIndent(s.history, "", "  "); err == nil {
		os.MkdirAll(filepath.Dir(s.historyPath()), 0o700)
		os.WriteFile(s.historyPath(), b, 0o600)
	}
}

type ranMsg struct {
	id      int
	res     []db.Result
	err     error
	took    time.Duration
	tx      string
	notices []db.Notice
}

// run runs sql on the selected node's connection and shows the results.
func (s *Shell) run(ctx *tui.Ctx, sql string) tea.Cmd {
	s.ranText = sql
	s.ranFrom = len([]rune(sql)) - len([]rune(strings.TrimLeftFunc(sql, unicode.IsSpace)))
	sql = strings.TrimSpace(sql)
	if sql == "" {
		return s.bar.Say("Nothing to run")
	}
	w, ok := s.where()
	switch {
	case !ok:
		return s.bar.Say("No connection: a adds one")
	case w.sess == nil && w.db == "":
		return s.bar.Say("Not connected to " + w.conn + ": Enter on it in the tree connects")
	case w.sess == nil:
		return s.bar.Say(w.label + " is not open: Enter on it in the tree opens it")
	case s.cancel != nil:
		return s.bar.Say("A query is running: Ctrl+C cancels it")
	}
	s.remember(w.conn, sql)
	s.query.at = -1
	s.runID++
	id, sess, mode := s.runID, w.sess, db.ReadOnly
	if s.writes[w.key] {
		mode = db.Manual
	}
	rctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.cancelled, s.ranKey = cancel, false, w.key
	s.results.start(w.label, sql)
	s.showRight(true)
	return func() tea.Msg {
		start := time.Now()
		res, err := sess.Run(rctx, sql, mode, rowLimit)
		return ranMsg{id, res, err, time.Since(start), sess.Transaction(), sess.Notices()}
	}
}

// showRight shows the results in the right pane, or the details.
func (s *Shell) showRight(results bool) {
	s.resultsNode.Style.Display, s.detailsNode.Style.Display = tui.DisplayNone, tui.DisplayFlex
	if results && s.results.shown {
		s.resultsNode.Style.Display, s.detailsNode.Style.Display = tui.DisplayFlex, tui.DisplayNone
	}
}

// firstRows is the query Enter on a table or view runs.
func firstRows(o db.Object) string {
	return "select * from " + ident(o.Schema) + "." + ident(o.Name) + " limit 100"
}

// ident quotes a name when SQL would read it otherwise: anything but
// lower-case letters, digits and _, not starting with a digit.
func ident(name string) string {
	plain := name != ""
	for i, r := range name {
		if !(r >= 'a' && r <= 'z' || r == '_' || i > 0 && r >= '0' && r <= '9') {
			plain = false
		}
	}
	if plain {
		return name
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// place is the database the selected node belongs to, which queries run
// on: a connection's row stands for its entry database.
type place struct {
	conn, db string
	key      string // sk(conn, db)
	label    string // conn/db, or conn before it is open
	sess     *db.Session
}

func (s *Shell) where() (place, bool) {
	n, ok := s.tree.Selected()
	if !ok {
		return place{}, false
	}
	p := place{conn: n.Conn, db: s.target(n), label: n.Conn}
	if p.db != "" {
		p.key, p.label, p.sess = sk(n.Conn, p.db), n.Conn+"/"+p.db, s.session(n.Conn, p.db)
	}
	return p, true
}

// Title names the database the query runs on and how.
func (q *QueryBox) Title() string {
	s := q.shell
	w, ok := s.where()
	if !ok {
		return "Query"
	}
	t := "Query · " + w.label
	if s.writes[w.key] {
		t += " · " + bold.Render("writes on")
	}
	switch s.inTx[w.key] {
	case "open":
		if s.writes[w.key] {
			t += " · " + bold.Render("uncommitted: C commits, R rolls back")
		} else {
			t += " · " + bold.Render("in a transaction")
		}
	case "failed":
		t += " · " + bold.Render("in a failed transaction: rollback ends it")
	}
	return t
}

// toggleWrites lets the selected database's queries write, after asking,
// or makes them read-only again. Browsing stays read-only either way.
func (s *Shell) toggleWrites(ctx *tui.Ctx) tea.Cmd {
	w, ok := s.where()
	if !ok {
		return nil
	}
	if w.key == "" {
		return s.bar.Say("Not connected to " + w.conn + ": Enter on it in the tree connects")
	}
	if s.writes[w.key] {
		if s.inTx[w.key] != "" {
			return s.bar.Say("Commit (C) or roll back (R) first")
		}
		delete(s.writes, w.key)
		return s.bar.Say(w.label + " is read-only again")
	}
	s.bar.Confirm(ctx, "Let queries on "+w.label+" write? In a transaction, kept only on C (commit). Until W again or the app ends.", func(*tui.Ctx) tea.Cmd {
		s.writes[w.key] = true
		return s.bar.Say("Writes on for " + w.label + ": kept only when C commits")
	})
	return nil
}

// uncommitted names the databases with a transaction open (or failed) on
// their query connection, as conn/db; only conn's when given.
func (s *Shell) uncommitted(conn string) []string {
	var out []string
	for k, tx := range s.inTx {
		c, database, _ := strings.Cut(k, "\x00")
		if tx != "" && (conn == "" || c == conn) {
			out = append(out, c+"/"+database)
		}
	}
	slices.Sort(out)
	return out
}

// guard asks before an action that would end open transactions, losing
// what they did; with none open it just acts.
func (s *Shell) guard(ctx *tui.Ctx, open []string, action string, do func() tea.Cmd) tea.Cmd {
	if len(open) == 0 {
		return do()
	}
	s.bar.Confirm(ctx, "Uncommitted changes on "+strings.Join(open, ", ")+": "+action+" and lose them?", func(*tui.Ctx) tea.Cmd {
		return do()
	})
	return nil
}

type txMsg struct {
	key, label, verb, tag string
	err                   error
	tx                    string
}

// endTx commits or rolls back the selected database's transaction.
func (s *Shell) endTx(verb string) tea.Cmd {
	w, ok := s.where()
	if !ok {
		return nil
	}
	if w.sess == nil || s.inTx[w.key] == "" {
		return s.bar.Say("No transaction open on " + w.label)
	}
	if s.cancel != nil {
		return s.bar.Say("A query is running: Ctrl+C cancels it")
	}
	sess := w.sess
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		res, err := sess.Run(ctx, verb, db.Writes, 1)
		m := txMsg{key: w.key, label: w.label, verb: verb, err: err, tx: sess.Transaction()}
		if len(res) > 0 {
			m.tag = res[0].Tag
		}
		return m
	}
}

func (s *Shell) commit() tea.Cmd { return s.endTx("commit") }

func (s *Shell) rollback(ctx *tui.Ctx) tea.Cmd {
	w, ok := s.where()
	if !ok || s.inTx[w.key] != "open" {
		return s.endTx("rollback") // none, or a failed one: nothing left to lose
	}
	s.bar.Confirm(ctx, "Roll back "+w.label+"'s uncommitted changes?", func(*tui.Ctx) tea.Cmd { return s.endTx("rollback") })
	return nil
}

func (s *Shell) txDone(m txMsg) tea.Cmd {
	s.inTx[m.key] = m.tx
	switch {
	case m.err != nil:
		return s.bar.Say(capital(m.verb) + " failed: " + oneLine(m.err))
	case m.verb == "commit" && m.tag == "ROLLBACK":
		return s.bar.Say("The transaction had failed, so COMMIT rolled it back: nothing was kept")
	case m.verb == "commit":
		return s.bar.Say("Committed on " + m.label)
	}
	return s.bar.Say("Rolled back on " + m.label)
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// markError underlines, in the query box, the word Postgres's error points
// at, while the box still holds what ran.
func (s *Shell) markError(err error) {
	pe, ok := db.PgError(err)
	if !ok || pe.Position <= 0 || s.query.Value() != s.ranText {
		return
	}
	text := []rune(s.ranText)
	at := s.ranFrom + int(pe.Position) - 1
	if at >= len(text) {
		return
	}
	end := at + 1
	for end < len(text) && !unicode.IsSpace(text[end]) && !strings.ContainsRune(",;()", text[end]) && !strings.ContainsRune(",;()", text[at]) {
		end++
	}
	row, col := 0, 0
	for _, r := range text[:at] {
		if r == '\n' {
			row, col = row+1, 0
		} else {
			col++
		}
	}
	s.query.Mark(row, col, end-at)
}
