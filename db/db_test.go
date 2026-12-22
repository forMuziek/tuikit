package db

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"tui/db/dbtest"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// fixture makes a schema with a table, a view, a function and a sequence,
// as the superuser (sessions are read-only).
func fixture(t *testing.T, schema string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dbtest.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	_, err = c.Exec(ctx, `
		drop schema if exists `+schema+` cascade;
		create schema `+schema+`;
		create table `+schema+`.author (id int generated always as identity primary key, name text not null unique);
		comment on table `+schema+`.author is 'who wrote it';
		create table `+schema+`.book (
			id bigserial primary key,
			author_id int references `+schema+`.author(id),
			title text not null default 'untitled',
			pages int check (pages > 0));
		create index book_title on `+schema+`.book (lower(title));
		create view `+schema+`.long_books as select * from `+schema+`.book where pages > 500;
		create function `+schema+`.twice(n int) returns int language sql as 'select n * 2';
		create function `+schema+`.twice(t text) returns text language sql as 'select t || t';
		analyze `+schema+`.book;`)
	if err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T) *Session {
	t.Helper()
	c, err := ParseURL("test", dbtest.URL)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), c, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestURLAndConfig(t *testing.T) {
	c, err := ParseURL("", "postgresql://ann:p%40ss@db.example:6543/shop?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	want := Conn{Name: "shop@db.example", Host: "db.example", Port: 6543, Database: "shop", User: "ann", Password: "p@ss", SSLMode: "require"}
	if c != want {
		t.Errorf("parsed %+v", c)
	}
	if got := c.URL(false); got != "postgres://ann@db.example:6543/shop?sslmode=require" {
		t.Errorf("URL without password: %s", got)
	}
	if back, _ := ParseURL(c.Name, c.URL(true)); back != c {
		t.Errorf("round trip %+v", back)
	}
	if _, err := ParseURL("", "mysql://x"); err == nil {
		t.Error("mysql URL taken")
	}
	path := filepath.Join(t.TempDir(), "tui", "db.yaml")
	cfg := Config{Connections: []Conn{c}}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfig(path)
	if err != nil || len(back.Connections) != 1 || back.Connections[0] != c || back.StatementTimeout() != 30*time.Second {
		t.Errorf("loaded %+v, %v", back, err)
	}
}

func TestOpenErrorHidesPassword(t *testing.T) {
	c, _ := ParseURL("x", dbtest.URL)
	c.Password = "hunter2-wrong"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Open(ctx, c, time.Second)
	if err == nil {
		t.Fatal("wrong password accepted")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("password in error: %v", err)
	}
	t.Log(err)
}

func TestBrowse(t *testing.T) {
	fixture(t, "shop")
	s := open(t)
	ctx := context.Background()

	srv, err := s.Server(ctx)
	if err != nil || !srv.ReadOnly || srv.Database != "postgres" || srv.Version == "" {
		t.Errorf("server %+v, %v", srv, err)
	}
	if _, err := s.pool.Exec(ctx, "create table shop.nope (x int)"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("write in a read-only session: %v", err)
	}

	dbs, err := s.Databases(ctx)
	var dbNames []string
	for _, d := range dbs {
		dbNames = append(dbNames, d.Name)
		if d.Name == "postgres" && (d.Size <= 0 || !d.CanConnect || d.Encoding == "" || d.Owner == "") {
			t.Errorf("postgres %+v", d)
		}
	}
	if err != nil || !slices.Contains(dbNames, "postgres") || slices.Contains(dbNames, "template0") || slices.Contains(dbNames, "template1") {
		t.Errorf("databases %v, %v", dbNames, err)
	}
	c, _ := ParseURL("x", dbtest.URL)
	c.Database = ""
	if other, err := Open(ctx, c, time.Second); err != nil {
		t.Errorf("no database named: %v", err)
	} else {
		if v, _ := other.Server(ctx); v.Database != "postgres" {
			t.Errorf("no database named went to %q", v.Database)
		}
		other.Close()
	}

	schemas, err := s.Schemas(ctx)
	if err != nil || !strings.Contains(strings.Join(schemas, ","), "shop") || strings.Contains(strings.Join(schemas, ","), "pg_catalog") {
		t.Errorf("schemas %v, %v", schemas, err)
	}

	objs, err := s.Objects(ctx, "shop")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]Object{}
	for _, o := range objs {
		names = append(names, string(o.Kind)+":"+o.Name)
		byName[o.Name] = o
	}
	want := "function:twice(n integer),function:twice(t text),sequence:book_id_seq,table:author,table:book,view:long_books"
	if got := strings.Join(names, ","); got != want {
		t.Errorf("objects\n%s\nwant\n%s", got, want)
	}
	if byName["author"].Comment != "who wrote it" {
		t.Errorf("comment %q", byName["author"].Comment)
	}

	d, err := s.Details(ctx, byName["book"])
	if err != nil {
		t.Fatal(err)
	}
	var cols []string
	for _, c := range d.Columns {
		cols = append(cols, c.Name+" "+c.Type)
	}
	if got := strings.Join(cols, ", "); got != "id bigint, author_id integer, title text, pages integer" {
		t.Errorf("columns %s", got)
	}
	if !d.Columns[0].Key || !d.Columns[0].NotNull || !strings.HasPrefix(d.Columns[0].Default, "nextval(") || d.Columns[2].Default != "'untitled'::text" {
		t.Errorf("column details %+v", d.Columns)
	}
	if len(d.Indexes) != 2 || !d.Indexes[0].Primary || !strings.Contains(d.Indexes[1].Def, "lower(title)") {
		t.Errorf("indexes %+v", d.Indexes)
	}
	if len(d.Constraints) != 2 || d.Constraints[0].Kind != "check" || d.Constraints[1].Kind != "foreign key" || !strings.Contains(d.Constraints[1].Def, "REFERENCES shop.author(id)") {
		t.Errorf("constraints %+v", d.Constraints)
	}
	if d.Rows != 0 {
		t.Errorf("rows estimate %d", d.Rows)
	}

	a, err := s.Details(ctx, byName["author"])
	if err != nil || a.Columns[0].Default != "identity" || len(a.ReferencedBy) != 1 || a.ReferencedBy[0].From != "shop.book" {
		t.Errorf("author %+v, %v", a, err)
	}
	v, err := s.Details(ctx, byName["long_books"])
	if err != nil || !strings.Contains(v.Definition, "pages > 500") || len(v.Columns) != 4 {
		t.Errorf("view %+v, %v", v, err)
	}
	f, err := s.Details(ctx, byName["twice(t text)"])
	if err != nil || !strings.Contains(f.Definition, "select t || t") {
		t.Errorf("function %+v, %v", f, err)
	}
	q, err := s.Details(ctx, byName["book_id_seq"])
	if err != nil || !strings.HasPrefix(q.Definition, "bigint, start 1, increment 1") {
		t.Errorf("sequence %+v, %v", q, err)
	}
}

func TestRun(t *testing.T) {
	fixture(t, "runs")
	s := open(t)
	ctx := context.Background()

	res, err := s.Run(ctx, "select 1 as n, null::text as t, 'a\nb' as s; select count(*) from runs.book", ReadOnly, 100)
	if err != nil || len(res) != 2 {
		t.Fatalf("%+v, %v", res, err)
	}
	r := res[0]
	if r.Tag != "SELECT 1" || strings.Join(r.Columns, ",") != "n,t,s" || !r.Numeric[0] || r.Numeric[1] ||
		r.Rows[0][0].Text != "1" || !r.Rows[0][1].Null || r.Rows[0][2].Text != "a\nb" {
		t.Errorf("first %+v", r)
	}
	if res[1].Rows[0][0].Text != "0" {
		t.Errorf("second %+v", res[1])
	}

	// Read-only unless asked; a SET stays with the query connection only.
	if _, err := s.Run(ctx, "insert into runs.author (name) values ('x')", ReadOnly, 100); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("write while read-only: %v", err)
	}
	if res, err := s.Run(ctx, "insert into runs.author (name) values ('x'), ('y')", Writes, 100); err != nil || res[0].Tag != "INSERT 0 2" {
		t.Errorf("write: %+v, %v", res, err)
	}
	if _, err := s.Run(ctx, "set search_path = runs", ReadOnly, 100); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Run(ctx, "select count(*) from author", ReadOnly, 100); err != nil || res[0].Rows[0][0].Text != "2" {
		t.Errorf("search path kept: %+v, %v", res, err)
	}
	if _, err := s.Objects(ctx, "runs"); err != nil {
		t.Errorf("browse after SET: %v", err)
	}

	// Errors keep Postgres's position.
	_, err = s.Run(ctx, "select nope from author", ReadOnly, 100)
	if pe, ok := PgError(err); !ok || pe.Position != 8 {
		t.Errorf("error %v", err)
	}

	// Transactions are seen, and the connection lives on.
	if _, err := s.Run(ctx, "begin", Writes, 100); err != nil || s.Transaction() != "open" {
		t.Errorf("begin: %v, %q", err, s.Transaction())
	}
	if _, err := s.Run(ctx, "select 1/0", Writes, 100); err == nil || s.Transaction() != "failed" {
		t.Errorf("error in a transaction: %v, %q", err, s.Transaction())
	}
	if _, err := s.Run(ctx, "rollback", Writes, 100); err != nil || s.Transaction() != "" {
		t.Errorf("rollback: %v", err)
	}

	// Notices: RAISE, and the server's own, in order; none from the SET
	// before the run or from browsing.
	_, err = s.Run(ctx, `do $$ begin raise notice 'step %', 1; raise warning 'careful' using hint = 'look'; end $$;
		drop table if exists runs.nothing_here`, Writes, 100)
	ns := s.Notices()
	if err != nil || len(ns) != 3 || ns[0].Message != "step 1" || ns[0].Severity != "NOTICE" || ns[1].Severity != "WARNING" ||
		ns[1].Hint != "look" || !strings.Contains(ns[1].Where, "PL/pgSQL") || !strings.Contains(ns[2].Message, "does not exist, skipping") {
		t.Errorf("notices %+v, %v", ns, err)
	}
	if _, err := s.Run(ctx, "select 1", ReadOnly, 100); err != nil || len(s.Notices()) != 0 {
		t.Errorf("notices of a quiet run: %+v", s.Notices())
	}
	_, err = s.Run(ctx, `do $$ begin raise notice 'before'; raise exception 'boom'; end $$`, ReadOnly, 100)
	if len(s.Notices()) != 1 || err == nil {
		t.Errorf("notices before an error: %+v, %v", s.Notices(), err)
	}

	// Manual: a transaction opened for the run, nothing kept until COMMIT.
	if _, err := s.Run(ctx, "insert into runs.author (name) values ('m')", Manual, 100); err != nil || s.Transaction() != "open" {
		t.Errorf("manual: %v, %q", err, s.Transaction())
	}
	if res, err := s.Run(ctx, "select count(*) from runs.author", Manual, 100); err != nil || res[0].Rows[0][0].Text != "3" {
		t.Errorf("manual sees its own insert: %+v, %v", res, err)
	}
	if _, err := s.Run(ctx, "rollback", Manual, 100); err != nil || s.Transaction() != "" {
		t.Errorf("manual rollback: %v", err)
	}
	if res, err := s.Run(ctx, "select count(*) from runs.author", ReadOnly, 100); err != nil || res[0].Rows[0][0].Text != "2" {
		t.Errorf("rolled back: %+v, %v", res, err)
	}

	// The limit stops the query; the next run gets a new connection.
	res, err = s.Run(ctx, "select g from generate_series(1, 100000) g; select 'after'", ReadOnly, 10)
	if !errors.Is(err, ErrCut) || len(res) != 1 || !res[0].Cut || len(res[0].Rows) != 10 {
		t.Errorf("cut: %+v, %v", res, err)
	}
	if res, err := s.Run(ctx, "select 2", ReadOnly, 10); err != nil || res[0].Rows[0][0].Text != "2" {
		t.Errorf("after cut: %+v, %v", res, err)
	}

	// Cancelling stops a long statement.
	cctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.Run(cctx, "select pg_sleep(10)", ReadOnly, 10); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("cancel: %v after %v", err, time.Since(start))
	}
	if res, err := s.Run(ctx, "select 3", ReadOnly, 10); err != nil || res[0].Rows[0][0].Text != "3" {
		t.Errorf("after cancel: %+v, %v", res, err)
	}
	// And it stopped on the server, not only here.
	var left int
	if err := s.pool.QueryRow(ctx, "select count(*) from pg_stat_activity where query = 'select pg_sleep(10)' and state = 'active'").Scan(&left); err != nil || left != 0 {
		t.Errorf("still running on the server: %d, %v", left, err)
	}
}
