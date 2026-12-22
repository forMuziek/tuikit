package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jackc/pgx/v5"
	"tui"
	"tui/db"
	"tui/db/dbtest"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// late gets what a command gave after drain stopped waiting for it: a note's
// expiry, or a query cancelled later. await hands those on.
var late = make(chan tea.Msg, 64)

// drain runs cmd and what it batches. A second is past any local query and
// short of NoteFor.
func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, drain(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(time.Second):
		go func() {
			if msg := <-ch; msg != nil {
				late <- msg
			}
		}()
		return nil
	}
}

type driver struct {
	t *testing.T
	m tea.Model
}

func (d *driver) send(msgs ...tea.Msg) {
	queue := msgs
	for len(queue) > 0 {
		var cmd tea.Cmd
		d.m, cmd = d.m.Update(queue[0])
		queue = append(queue[1:], drain(cmd)...)
	}
}

// await hands on late messages until one is a T, or fails after 5 s.
func await[T any](d *driver) {
	d.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-late:
			d.send(msg)
			if _, ok := msg.(T); ok {
				return
			}
		case <-deadline:
			d.t.Fatalf("no %T came", *new(T))
		}
	}
}

// down presses ↓ until the tree's cursor is on a node like that.
func (d *driver) down(s *Shell, like func(Node) bool) {
	d.t.Helper()
	for range 50 {
		if n, ok := s.tree.Selected(); ok && like(n) {
			return
		}
		d.keys(tea.KeyDown)
	}
	d.t.Fatal("no such row in the tree")
}

func (d *driver) keys(keys ...any) {
	for _, k := range keys {
		switch k := k.(type) {
		case rune:
			d.send(tea.KeyPressMsg{Code: k})
		case string:
			for _, r := range k {
				d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	}
}

func (d *driver) screen(step string, want ...string) string {
	d.t.Helper()
	out := ansi.Strip(d.m.View().Content)
	d.t.Logf("%s:\n%s", step, out)
	for _, w := range want {
		neg := strings.HasPrefix(w, "!")
		if strings.Contains(out, strings.TrimPrefix(w, "!")) == neg {
			d.t.Errorf("%s: contains %q = %v", step, strings.TrimPrefix(w, "!"), neg)
		}
	}
	return out
}

func TestBrowse(t *testing.T) {
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dbtest.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Exec(ctx, `
		drop schema if exists shop cascade;
		create schema shop;
		create table public.note (id int primary key, body text);
		create table shop.author (id int generated always as identity primary key, name text not null unique);
		create table shop.book (id bigserial primary key, author_id int references shop.author(id),
			title text not null default 'untitled');
		comment on table shop.book is 'every book we sell';
		create view shop.titles as select title from shop.book;`)
	if err == nil {
		// Not in one Exec: CREATE DATABASE refuses to run in a transaction,
		// and several statements make one.
		_, err = c.Exec(ctx, `drop database if exists other_app`)
	}
	if err == nil {
		_, err = c.Exec(ctx, `create database other_app`)
	}
	c.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := pgx.Connect(context.Background(), dbtest.URL); err == nil {
			c.Exec(context.Background(), `drop database if exists other_app with (force)`)
			c.Close(context.Background())
		}
	})
	conn, _ := db.ParseURL("", dbtest.URL)
	cfgPath := filepath.Join(t.TempDir(), "db.yaml")
	s := &Shell{cfgPath: cfgPath}
	t.Cleanup(s.closeAll)
	app := tui.New(tree(s))
	d := &driver{t: t, m: app}
	d.send(drain(app.Init())...)
	d.send(tea.WindowSizeMsg{Width: 140, Height: 30})
	d.screen("empty", "No connections yet: a adds one")

	// Added with the password typed separately, and masked while typed.
	d.keys("a", "local", tea.KeyEnter, conn.URL(false), tea.KeyEnter)
	d.keys(conn.Password)
	d.screen("password masked", "Password: ", "!"+conn.Password)
	d.keys(tea.KeyEnter)
	out := d.screen("added", "Added local · Enter connects", "▸ local", "password saved", "!"+conn.Password)
	if strings.Contains(out, "s3cr") {
		t.Error("password shown")
	}
	saved, err := db.LoadConfig(cfgPath)
	if err != nil || len(saved.Connections) != 1 || saved.Connections[0].Password != conn.Password {
		t.Errorf("saved %+v, %v", saved, err)
	}
	if fi, err := os.Stat(cfgPath); err == nil && fi.Mode().Perm() != 0o600 {
		t.Errorf("config mode %v", fi.Mode().Perm())
	}

	// The connection lists the server's databases; the one it names is
	// postgres, so none opens by itself.
	d.keys(tea.KeyEnter)
	d.screen("connected", "▾ local", "databases", "▸ other_app", "▸ postgres", "PostgreSQL ", "Entered through postgres", "!template")
	d.down(s, func(n Node) bool { return n.Kind == kDB && n.DB == "other_app" })
	d.keys(tea.KeyRight)
	d.screen("other database", "▾ other_app", "other_app · database on local", "Read-only session", "▾ public", "empty")
	s.query.SetValue("select current_database() as here")
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("query on the selected database", "Query · local/other_app", "here", "other_app", "SELECT 1")
	d.down(s, func(n Node) bool { return n.Kind == kDB && n.DB == "postgres" })
	d.keys(tea.KeyRight)
	d.screen("postgres open", "▾ postgres", "▾ public", "▾ Tables", "note", "▸ shop")

	d.down(s, func(n Node) bool { return n.Kind == kSchema && n.Schema == "shop" })
	d.screen("on shop", "shop · schema in postgres")
	d.keys(tea.KeyRight)
	d.screen("shop open", "▾ shop", "▾ Tables", "author", "book", "▸ Views", "▸ Sequences", "Tables           2")
	d.keys(tea.KeyDown, tea.KeyDown, tea.KeyDown)
	d.screen("book", "shop.book · table", "every book we sell", "Columns", "author_id  integer", "title      text     not null       'untitled'::text",
		"Indexes", "book_pkey · btree (id)", "Constraints", "book_author_id_fkey · foreign key  FOREIGN KEY (author_id) REFERENCES shop.author(id)")
	d.keys(tea.KeyUp)
	d.screen("author", "Referenced by", "shop.book · book_author_id_fkey", "identity")

	// → on a table moves to the details; ← back; ← on a table goes to its group.
	d.keys(tea.KeyRight)
	d.keys(tea.KeyLeft)
	d.keys(tea.KeyLeft)
	d.screen("on the group", "Tables in shop")
	d.keys(tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyRight, tea.KeyDown)
	d.screen("view", "shop.titles · view", "Definition", "SELECT title", "FROM shop.book")

	// A wrong password says so, without the password.
	d.keys(tea.KeyHome, "e", tea.KeyEnter, tea.KeyEnter, "wrong-pass", tea.KeyEnter)
	d.screen("wrong password", "Saved local · reconnecting", "password authentication failed", "!wrong-pass")
	d.keys("d", "y")
	d.screen("deleted", "Deleted local", "No connections yet")
}

func TestQuery(t *testing.T) {
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dbtest.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Exec(ctx, `
		drop schema if exists q cascade;
		create schema q;
		create table q."Odd Name" (id int primary key, note text, n numeric);
		insert into q."Odd Name" values (1, 'first line'||chr(10)||'second', 12.5), (2, null, 7);`)
	c.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.ParseURL("local", dbtest.URL)
	dir := t.TempDir()
	s := &Shell{cfgPath: filepath.Join(dir, "db.yaml"), cfg: db.Config{Connections: []db.Conn{conn}}}
	t.Cleanup(s.closeAll)
	app := tui.New(tree(s))
	d := &driver{t: t, m: app}
	d.send(drain(app.Init())...)
	d.send(tea.WindowSizeMsg{Width: 140, Height: 34})
	d.screen("start", "Query · local", "SQL · F5 or Ctrl+S runs")

	d.keys("i", "select 1", tea.KeyEnter)
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("not connected", "Not connected to local")

	// Connect, find the odd table, Enter shows its first rows.
	d.keys(tea.KeyEscape, tea.KeyEnter)
	d.down(s, func(n Node) bool { return n.Kind == kDB && n.DB == "postgres" })
	d.keys(tea.KeyRight)
	d.down(s, func(n Node) bool { return n.Kind == kSchema && n.Schema == "q" })
	d.keys(tea.KeyRight)
	d.down(s, func(n Node) bool { return n.Kind == kObject && n.Obj.Name == "Odd Name" })
	d.screen("on the table", `q.Odd Name · table`)
	d.keys(tea.KeyEnter)
	d.screen("first rows", `select * from q."Odd Name" limit 100`, "SELECT 2 · ", " ms", "id  note", "n",
		"1  first line↵second  12.5", "2  NULL", "Results")

	// The row whole, then back.
	d.keys(tea.KeyTab, tea.KeyEnter)
	d.screen("record", "Row 1 of 2", "note  first line", "      second")
	d.keys(tea.KeyEscape)
	d.screen("grid again", "1  first line↵second")

	// An error points at its place.
	d.keys("i")
	s.query.SetValue("")
	d.keys("select 1,", tea.KeyEnter, "  nope from q.\"Odd Name\"")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("error", "ERROR: column \"nope\" does not exist (42703)", "Line 2:", "  nope from", "  ^", "Failed")
	if row, col, n := s.query.Marked(); row != 1 || col != 2 || n != 4 {
		t.Errorf("marked %d:%d+%d, want nope at 1:2+4", row, col, n)
	}

	// History: ↑ on the first line brings back the earlier query, ↓ the draft.
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("F5 in the prompt", "Line 2:")
	d.send(tea.KeyPressMsg{Code: tea.KeyUp}, tea.KeyPressMsg{Code: tea.KeyUp})
	d.screen("history skips the query just run", `select * from q."Odd Name" limit 100`)
	d.send(tea.KeyPressMsg{Code: tea.KeyDown})
	d.screen("history down", "nope from")

	// Writes are refused until W, then work; a transaction shows in the title.
	s.query.SetValue("")
	d.keys(`insert into q."Odd Name" values (3, 'x', 1)`)
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("read-only", "cannot execute INSERT in a read-only transaction")
	d.keys(tea.KeyEscape, "W")
	d.screen("asks", "Let queries on local/postgres write?")
	d.keys("y")
	d.screen("writes on", "writes on", "Writes on for local/postgres: kept only when C commits")
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("inserted with F5 from the tree", "INSERT 0 1", "uncommitted: C commits, R rolls back", "C commits · R rolls back")

	// Uncommitted: other sessions do not see it; quitting asks; C keeps it.
	count := func() string {
		c, err := pgx.Connect(ctx, dbtest.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(ctx)
		var n string
		c.QueryRow(ctx, `select count(*)::text from q."Odd Name"`).Scan(&n)
		return n
	}
	if n := count(); n != "2" {
		t.Errorf("uncommitted insert seen elsewhere: %s rows", n)
	}
	d.keys("q")
	d.screen("quit asks", "Uncommitted changes on local/postgres: quit and lose them?")
	d.keys("n")
	d.keys("C")
	d.screen("committed", "Committed on local/postgres", "!uncommitted:")
	if n := count(); n != "3" {
		t.Errorf("after commit: %s rows", n)
	}

	// R asks, then undoes the run's changes.
	s.query.SetValue(`delete from q."Odd Name"`)
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("deleted, not yet kept", "DELETE 3", "uncommitted")
	d.keys("R")
	d.screen("rollback asks", "Roll back local/postgres's uncommitted changes?")
	d.keys("y")
	d.screen("rolled back", "Rolled back on local/postgres", "!uncommitted")
	if n := count(); n != "3" {
		t.Errorf("after rollback: %s rows", n)
	}

	// A cancel inside the transaction fails it; R then needs no question.
	d.keys("i")
	s.query.SetValue("select pg_sleep(30)")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("running", "Running on local/postgres… Ctrl+C cancels")
	d.send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	await[ranMsg](d)
	d.screen("cancelled", "Cancelled", "!Running on", "in a failed transaction: rollback ends it")
	d.keys(tea.KeyEscape, "W")
	d.screen("W refused while open", "Commit (C) or roll back (R) first")
	d.keys("R")
	d.screen("failed rolled back", "Rolled back on local/postgres", "!failed transaction")
	d.keys("i")

	// Wide results scroll by column; long ones stop at the limit.
	var cols []string
	for i := range 30 {
		cols = append(cols, fmt.Sprintf("%d as column_%02d", i, i))
	}
	s.query.SetValue("")
	d.keys("select " + strings.Join(cols, ", "))
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("wide", "column_00", "more columns →", "!← ")
	d.send(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	d.keys(tea.KeyRight, tea.KeyRight)
	d.screen("scrolled", "← 2 more columns", "column_02", "!column_01")
	d.keys("i")
	s.query.SetValue("")
	d.keys("select g from generate_series(1, 5000) g")
	d.send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	d.screen("cut", "first 1,000 rows, the query stopped there")

	if fi, err := os.Stat(filepath.Join(dir, "db-history.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("history file: %v", err)
	}

	// Moving in the tree shows details again; o goes back to the results.
	d.keys(tea.KeyEscape, tea.KeyUp)
	d.screen("details", "Details", "!Results")
	d.keys("o")
	d.screen("results again", "Results", "first 1,000 rows")

	// Leading space is trimmed before sending; the mark still lands; an edit
	// clears it.
	d.keys("i")
	s.query.SetValue("\n   select 1 frm x")
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	if row, col, n := s.query.Marked(); row != 1 || col != 16 || n != 1 {
		t.Errorf("marked %d:%d+%d, want x at 1:16+1", row, col, n)
	}
	d.keys("y")
	if _, _, n := s.query.Marked(); n != 0 {
		t.Error("mark kept after an edit")
	}
	d.keys(tea.KeyEscape, "R", "i") // the error failed the transaction

	// RAISE and the server's own messages, a few inline, all behind m.
	s.query.SetValue(`do $$ begin raise notice 'counting'; raise warning 'careful' using hint = 'look first'; end $$`)
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("notices", "DO · ", "NOTICE: counting", "WARNING: careful · hint: look first", "!more messages")
	s.query.SetValue(`do $$ begin for i in 1..10 loop raise notice 'step %', i; end loop; end $$`)
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("many notices", "NOTICE: step 1", "NOTICE: step 2", "… and 8 more messages · m shows them all", "!step 3")
	d.send(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	d.keys("m")
	d.screen("all messages", "10 messages · m goes back", "NOTICE: step 9", "PL/pgSQL function inline_code_block line 1 at RAISE")
	d.keys(tea.KeyEnd)
	d.screen("scrolled to the end", "NOTICE: step 10")
	d.keys("m")
	d.screen("back", "… and 8 more messages")
	s.query.SetValue(`do $$ begin raise notice 'before'; raise exception 'boom'; end $$`)
	d.keys("i")
	d.send(tea.KeyPressMsg{Code: tea.KeyF5})
	d.screen("notice and error", "NOTICE: before", "ERROR: boom")
}

func TestIdent(t *testing.T) {
	for in, want := range map[string]string{
		"book":                    "book",
		"Odd Name":                `"Odd Name"`,
		"2fast":                   `"2fast"`,
		`x"; drop table book; --`: `"x""; drop table book; --"`,
	} {
		if got := ident(in); got != want {
			t.Errorf("ident(%q) = %s, want %s", in, got, want)
		}
	}
}
