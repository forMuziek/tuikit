// Command db is a PostgreSQL client: saved connections, each unfolding to
// the server's databases, their schemas and those's tables, views,
// sequences and functions, with the selected one's details beside the tree.
// Sessions are read-only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
	"tui/db"
	"tui/widget"
)

var (
	faint = lipgloss.NewStyle().Faint(true)
	bold  = lipgloss.NewStyle().Bold(true)
)

const opTimeout = 20 * time.Second

type nodeKind int

const (
	kConn nodeKind = iota
	kDB
	kSchema
	kGroup
	kObject
	kNote // "connecting…", an error: a row the cursor passes over
)

// Node is a row of the tree.
type Node struct {
	Kind   nodeKind
	Conn   string // connection name
	DB     string // database, below the connection's row
	Schema string
	Group  string // for kGroup and kObject: the group's title
	Obj    db.Object
	Depth  int
	Text   string // kNote
}

// key names a node for the open set and the details cache.
func (n Node) key() string {
	parts := []string{n.Conn}
	switch n.Kind {
	case kDB:
		parts = append(parts, n.DB)
	case kSchema:
		parts = append(parts, n.DB, n.Schema)
	case kGroup:
		parts = append(parts, n.DB, n.Schema, n.Group)
	case kObject:
		parts = append(parts, n.DB, n.Schema, fmt.Sprint(n.Obj.OID))
	}
	return strings.Join(parts, "\x00")
}

// sk names a session: a database on a connection. Writes and transactions
// are per session.
func sk(conn, database string) string { return conn + "\x00" + database }

// groups are the tree's headings within a schema, in order, and the kinds
// under each.
var groups = []struct {
	title string
	kinds []db.Kind
}{
	{"Tables", []db.Kind{db.Table, db.Partitioned}},
	{"Views", []db.Kind{db.View, db.MatView}},
	{"Foreign tables", []db.Kind{db.ForeignTable}},
	{"Sequences", []db.Kind{db.Sequence}},
	{"Functions", []db.Kind{db.Function, db.Procedure, db.Aggregate}},
}

func groupOf(k db.Kind) string {
	for _, g := range groups {
		if slices.Contains(g.kinds, k) {
			return g.title
		}
	}
	return ""
}

// connState is what is known of a connection this run: the session on the
// database it names (the entry: postgres when none), which lists the
// server's databases, and a state per database opened since.
type connState struct {
	sess       *db.Session
	connecting bool
	err        error
	server     db.Server
	databases  []db.Database
	dbs        map[string]*dbState
}

// dbState is a database's session, which Postgres needs per database, and
// what it loaded.
type dbState struct {
	sess       *db.Session
	connecting bool
	err        error
	server     db.Server
	schemas    []string
	loaded     bool // schemas read
	objects    map[string][]db.Object
	loading    map[string]bool
	objErr     map[string]error
}

type (
	connectedMsg struct {
		name      string
		sess      *db.Session
		server    db.Server
		databases []db.Database
		err       error
	}
	dbConnectedMsg struct {
		conn, db string
		sess     *db.Session
		opened   bool // sess is new, not the entry session
		server   db.Server
		schemas  []string
		err      error
	}
	objectsMsg struct {
		conn, db, schema string
		objs             []db.Object
		err              error
	}
	detailsMsg struct {
		key string
		d   db.Details
		err error
	}
)

type detail struct {
	d       db.Details
	err     error
	loading bool
}

// Shell is the app: the connections, what each has loaded, and the panes.
type Shell struct {
	popup   *widget.PopupMenu
	cfg     db.Config
	cfgPath string
	conns   map[string]*connState
	open    map[string]bool
	details map[string]detail

	tree    *Tree
	view    *widget.Viewport
	query   *QueryBox
	results *Results
	// The right column's top pane shows one of these at a time.
	detailsNode, resultsNode, queryNode *tui.Node

	history map[string][]string // per connection, newest last
	writes  map[string]bool     // sessions (sk) whose queries may write
	inTx    map[string]string   // per session, the transaction the last run left: "", "open", "failed"
	cancel  context.CancelFunc  // the running query's, nil when none
	// cancelled says Ctrl+C stopped it: the driver's error then varies.
	cancelled bool
	runID     int
	// ranText is the box's text the last run came from, ranFrom how many
	// characters of leading space were trimmed off before it was sent:
	// Postgres's error positions count from there.
	ranText string
	ranFrom int
	ranKey  string // the session the running or last query went to
	bar     *widget.StatusBar
	menu    *widget.Menu
	menuBox *tui.Node
	last    string // pane focused before a popup or prompt
	shown   string // the key the details show, so a reload keeps the scroll
}

func (s *Shell) Render(*tui.Ctx, int, int) string { return "" }

func (s *Shell) state(name string) *connState {
	st := s.conns[name]
	if st == nil {
		st = &connState{dbs: map[string]*dbState{}}
		s.conns[name] = st
	}
	return st
}

func (s *Shell) dbState(conn, database string) *dbState {
	st := s.state(conn)
	ds := st.dbs[database]
	if ds == nil {
		ds = &dbState{objects: map[string][]db.Object{}, loading: map[string]bool{}, objErr: map[string]error{}}
		st.dbs[database] = ds
	}
	return ds
}

func (s *Shell) conn(name string) (db.Conn, bool) {
	for _, c := range s.cfg.Connections {
		if c.Name == name {
			return c, true
		}
	}
	return db.Conn{}, false
}

// target is the database a node belongs to; a connection's row stands for
// its entry database. Empty before the connection is open.
func (s *Shell) target(n Node) string {
	if n.Kind != kConn {
		return n.DB
	}
	if st := s.conns[n.Conn]; st != nil && st.sess != nil {
		return st.server.Database
	}
	return ""
}

// session is the open session on a database, or nil.
func (s *Shell) session(conn, database string) *db.Session {
	if st := s.conns[conn]; st != nil {
		if ds := st.dbs[database]; ds != nil {
			return ds.sess
		}
	}
	return nil
}

// connect opens the entry session and reads the server and its databases.
func (s *Shell) connect(name string) tea.Cmd {
	c, ok := s.conn(name)
	st := s.state(name)
	if !ok || st.connecting || st.sess != nil {
		return nil
	}
	st.connecting, st.err = true, nil
	timeout := s.cfg.StatementTimeout()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		sess, err := db.Open(ctx, c, timeout)
		if err != nil {
			return connectedMsg{name: name, err: err}
		}
		m := connectedMsg{name: name, sess: sess}
		if m.server, err = sess.Server(ctx); err == nil {
			m.databases, err = sess.Databases(ctx)
		}
		if err != nil {
			sess.Close()
			return connectedMsg{name: name, err: err}
		}
		return m
	}
}

// connectDB opens a session on a database (the entry one has one already)
// and reads its schemas.
func (s *Shell) connectDB(conn, database string) tea.Cmd {
	c, ok := s.conn(conn)
	st := s.conns[conn]
	if !ok || st == nil || st.sess == nil {
		return nil
	}
	ds := s.dbState(conn, database)
	if ds.connecting || ds.loaded {
		return nil
	}
	ds.connecting, ds.err = true, nil
	sess := ds.sess
	c.Database = database
	timeout := s.cfg.StatementTimeout()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		m := dbConnectedMsg{conn: conn, db: database, sess: sess}
		if sess == nil {
			var err error
			if sess, err = db.Open(ctx, c, timeout); err != nil {
				m.err = err
				return m
			}
			m.sess, m.opened = sess, true
		}
		var err error
		if m.server, err = sess.Server(ctx); err == nil {
			m.schemas, err = sess.Schemas(ctx)
		}
		m.err = err
		return m
	}
}

func (s *Shell) loadObjects(conn, database, schema string) tea.Cmd {
	ds := s.dbState(conn, database)
	if ds.sess == nil || ds.loading[schema] {
		return nil
	}
	if _, ok := ds.objects[schema]; ok {
		return nil
	}
	ds.loading[schema], ds.objErr[schema] = true, nil
	sess := ds.sess
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		objs, err := sess.Objects(ctx, schema)
		return objectsMsg{conn, database, schema, objs, err}
	}
}

func (s *Shell) loadDetails(n Node) tea.Cmd {
	key := n.key()
	sess := s.session(n.Conn, n.DB)
	if n.Kind != kObject || sess == nil {
		return nil
	}
	if d, ok := s.details[key]; ok && (d.loading || d.err == nil) {
		return nil
	}
	s.details[key] = detail{loading: true}
	o := n.Obj
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		d, err := sess.Details(ctx, o)
		return detailsMsg{key, d, err}
	}
}

// disconnect closes a connection's sessions and forgets what they loaded
// and any transaction they had open.
func (s *Shell) disconnect(name string) {
	if st := s.conns[name]; st != nil {
		closed := map[*db.Session]bool{}
		for _, sess := range append([]*db.Session{st.sess}, func() []*db.Session {
			var out []*db.Session
			for _, ds := range st.dbs {
				out = append(out, ds.sess)
			}
			return out
		}()...) {
			if sess != nil && !closed[sess] {
				closed[sess] = true
				sess.Close()
			}
		}
	}
	delete(s.conns, name)
	for k := range s.details {
		if strings.HasPrefix(k, name+"\x00") {
			delete(s.details, k)
		}
	}
	for k := range s.inTx {
		if strings.HasPrefix(k, name+"\x00") {
			delete(s.inTx, k)
		}
	}
}

func (s *Shell) closeAll() {
	for name := range s.conns {
		s.disconnect(name)
	}
}

// rebuild lays out the tree from the connections and what is open.
func (s *Shell) rebuild() {
	var nodes []Node
	note := func(conn string, depth int, text string) {
		nodes = append(nodes, Node{Kind: kNote, Conn: conn, Depth: depth, Text: text})
	}
	for _, c := range s.cfg.Connections {
		n := Node{Kind: kConn, Conn: c.Name}
		nodes = append(nodes, n)
		if !s.open[n.key()] {
			continue
		}
		st := s.state(c.Name)
		switch {
		case st.connecting:
			note(c.Name, 1, "connecting…")
			continue
		case st.err != nil:
			note(c.Name, 1, "not connected: "+oneLine(st.err))
			continue
		case st.sess == nil:
			continue
		}
		for _, d := range st.databases {
			dn := Node{Kind: kDB, Conn: c.Name, DB: d.Name, Depth: 1}
			nodes = append(nodes, dn)
			if s.open[dn.key()] {
				nodes = s.databaseRows(nodes, c.Name, d.Name)
			}
		}
	}
	s.tree.SetItems(nodes, func(a, b Node) bool { return a.Kind == b.Kind && a.key() == b.key() && a.Text == b.Text })
}

// databaseRows adds an open database's schemas, and what is open below.
func (s *Shell) databaseRows(nodes []Node, conn, database string) []Node {
	note := func(depth int, text string) {
		nodes = append(nodes, Node{Kind: kNote, Conn: conn, DB: database, Depth: depth, Text: text})
	}
	ds := s.dbState(conn, database)
	switch {
	case ds.connecting:
		note(2, "connecting…")
		return nodes
	case ds.err != nil:
		note(2, "not open: "+oneLine(ds.err))
		return nodes
	case !ds.loaded:
		return nodes
	case len(ds.schemas) == 0:
		note(2, "no schemas")
	}
	for _, schema := range ds.schemas {
		sn := Node{Kind: kSchema, Conn: conn, DB: database, Schema: schema, Depth: 2}
		nodes = append(nodes, sn)
		if !s.open[sn.key()] {
			continue
		}
		objs, loaded := ds.objects[schema]
		switch {
		case ds.loading[schema]:
			note(3, "loading…")
			continue
		case ds.objErr[schema] != nil:
			note(3, oneLine(ds.objErr[schema]))
			continue
		case !loaded:
			continue
		case len(objs) == 0:
			note(3, "empty")
		}
		for _, g := range groups {
			var in []db.Object
			for _, o := range objs {
				if slices.Contains(g.kinds, o.Kind) {
					in = append(in, o)
				}
			}
			if len(in) == 0 {
				continue
			}
			gn := Node{Kind: kGroup, Conn: conn, DB: database, Schema: schema, Group: g.title, Depth: 3}
			nodes = append(nodes, gn)
			if !s.open[gn.key()] {
				continue
			}
			for _, o := range in {
				nodes = append(nodes, Node{Kind: kObject, Conn: conn, DB: database, Schema: schema, Group: g.title, Obj: o, Depth: 4})
			}
		}
	}
	return nodes
}

func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

// count of a group's objects, for its row.
func (s *Shell) count(n Node) int {
	k := 0
	for _, o := range s.dbState(n.Conn, n.DB).objects[n.Schema] {
		if groupOf(o.Kind) == n.Group {
			k++
		}
	}
	return k
}

// database is what the entry session listed of a database.
func (s *Shell) database(conn, name string) (db.Database, bool) {
	if st := s.conns[conn]; st != nil {
		for _, d := range st.databases {
			if d.Name == name {
				return d, true
			}
		}
	}
	return db.Database{}, false
}

func (s *Shell) row(n Node, w int) string {
	indent := strings.Repeat("  ", n.Depth)
	fold := func() string {
		if s.open[n.key()] {
			return "▾ "
		}
		return "▸ "
	}
	switch n.Kind {
	case kConn:
		st := s.conns[n.Conn]
		detail := ""
		switch {
		case st == nil || (st.sess == nil && st.err == nil && !st.connecting):
		case st.connecting:
			detail = "connecting…"
		case st.err != nil:
			detail = "not connected"
		default:
			detail = fmt.Sprintf("%d %s", len(st.databases), plural(len(st.databases), "database", "databases"))
		}
		return widget.Line(indent+fold()+bold.Render(n.Conn), faint.Render(detail), w)
	case kDB:
		d, _ := s.database(n.Conn, n.DB)
		detail := faint.Render(size(d.Size))
		switch {
		case s.writes[sk(n.Conn, n.DB)]:
			detail = bold.Render("writes on")
		case !d.CanConnect:
			detail = faint.Render("no access")
		}
		return widget.Line(indent+fold()+n.DB, detail, w)
	case kSchema:
		return widget.Line(indent+fold()+n.Schema, "", w)
	case kGroup:
		return widget.Line(indent+fold()+n.Group, faint.Render(fmt.Sprint(s.count(n))), w)
	case kObject:
		detail := ""
		switch n.Obj.Kind {
		case db.Partitioned, db.MatView, db.Procedure, db.Aggregate:
			detail = string(n.Obj.Kind)
		}
		return widget.Line(indent+"  "+n.Obj.Name, faint.Render(detail), w)
	}
	return widget.Line(indent+"  "+faint.Render(n.Text), "", w)
}

// Tree is the connections pane: a list that folds.
type Tree struct {
	widget.List[Node]
	shell *Shell
}

func (t *Tree) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || !ctx.Focused() {
		return t.List.Update(ctx, msg)
	}
	s := t.shell
	n, have := t.Selected()
	if !have {
		return t.List.Update(ctx, msg)
	}
	foldable := n.Kind != kObject && n.Kind != kNote
	switch k.String() {
	case "space", "enter":
		if !foldable {
			if n.Kind != kObject {
				return nil
			}
			ctx.Stop()
			if k.String() == "enter" && n.Obj.Kind.Relation() {
				s.query.SetValue(firstRows(n.Obj))
				return s.run(ctx, s.query.Value())
			}
			ctx.Focus("details")
			return nil
		}
		ctx.Stop()
		return s.fold(n, !s.open[n.key()])
	case "right", "l":
		if !foldable {
			return nil // to the details pane
		}
		ctx.Stop()
		if !s.open[n.key()] {
			return s.fold(n, true)
		}
		if i := t.Index() + 1; i < len(t.Items) && t.Items[i].Depth > n.Depth {
			t.Select(i)
			return s.moved(t.Items[i])
		}
		return nil
	case "left", "h":
		if foldable && s.open[n.key()] {
			ctx.Stop()
			return s.fold(n, false)
		}
		if n.Depth == 0 {
			return nil
		}
		ctx.Stop()
		for i := t.Index() - 1; i >= 0; i-- {
			if t.Items[i].Depth < n.Depth {
				t.Select(i)
				return s.moved(t.Items[i])
			}
		}
		return nil
	}
	return t.List.Update(ctx, msg)
}

// fold opens or closes a node, connecting or loading what it shows the
// first time.
func (s *Shell) fold(n Node, open bool) tea.Cmd {
	s.open[n.key()] = open
	var cmd tea.Cmd
	if open {
		switch n.Kind {
		case kConn:
			s.state(n.Conn).err = nil
			cmd = s.connect(n.Conn)
		case kDB:
			s.dbState(n.Conn, n.DB).err = nil
			cmd = s.connectDB(n.Conn, n.DB)
		case kSchema:
			s.open[Node{Kind: kGroup, Conn: n.Conn, DB: n.DB, Schema: n.Schema, Group: "Tables"}.key()] = true
			cmd = s.loadObjects(n.Conn, n.DB, n.Schema)
		}
	}
	s.rebuild()
	s.showDetails()
	return cmd
}

func (s *Shell) moved(n Node) tea.Cmd {
	cmd := s.loadDetails(n)
	s.showRight(false)
	s.showDetails()
	return cmd
}

// refresh drops what the selected connection loaded and reads it again,
// reopening what was open.
func (s *Shell) refresh() tea.Cmd {
	n, ok := s.tree.Selected()
	if !ok {
		return nil
	}
	s.disconnect(n.Conn)
	s.open[Node{Kind: kConn, Conn: n.Conn}.key()] = true
	cmd := s.connect(n.Conn)
	s.rebuild()
	s.showDetails()
	return tea.Batch(cmd, s.bar.Say("Reconnecting to "+n.Conn))
}

func (s *Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.ContextMenu:
		return s.popup.Open(ctx, m)
	case connectedMsg:
		st := s.state(m.name)
		st.connecting = false
		if _, still := s.conn(m.name); !still {
			if m.sess != nil {
				m.sess.Close()
			}
			return nil
		}
		st.sess, st.err, st.server, st.databases = m.sess, m.err, m.server, m.databases
		if m.err != nil {
			s.rebuild()
			s.showDetails()
			return nil
		}
		entry := s.dbState(m.name, m.server.Database)
		entry.sess, entry.server = m.sess, m.server
		// Open again what was open (after r), or the database the
		// connection names when it is not the maintenance one.
		var cmds []tea.Cmd
		c, _ := s.conn(m.name)
		for _, d := range m.databases {
			dn := Node{Kind: kDB, Conn: m.name, DB: d.Name}
			if _, seen := s.open[dn.key()]; !seen && d.Name == c.Database && c.Database != "postgres" {
				s.open[dn.key()] = true
			}
			if s.open[dn.key()] {
				cmds = append(cmds, s.connectDB(m.name, d.Name))
			}
		}
		s.rebuild()
		s.showDetails()
		return tea.Batch(cmds...)
	case dbConnectedMsg:
		st := s.conns[m.conn]
		if st == nil || st.sess == nil {
			if m.opened && m.sess != nil {
				m.sess.Close()
			}
			return nil
		}
		ds := s.dbState(m.conn, m.db)
		ds.connecting = false
		if m.err != nil {
			if m.opened && m.sess != nil {
				m.sess.Close()
			}
			ds.err = m.err
			s.rebuild()
			s.showDetails()
			return nil
		}
		ds.sess, ds.server, ds.schemas, ds.loaded = m.sess, m.server, m.schemas, true
		var cmds []tea.Cmd
		public := Node{Kind: kSchema, Conn: m.conn, DB: m.db, Schema: "public"}
		if _, seen := s.open[public.key()]; !seen && slices.Contains(m.schemas, "public") {
			s.open[public.key()] = true
			s.open[Node{Kind: kGroup, Conn: m.conn, DB: m.db, Schema: "public", Group: "Tables"}.key()] = true
		}
		for _, schema := range m.schemas {
			if s.open[Node{Kind: kSchema, Conn: m.conn, DB: m.db, Schema: schema}.key()] {
				cmds = append(cmds, s.loadObjects(m.conn, m.db, schema))
			}
		}
		s.rebuild()
		s.showDetails()
		return tea.Batch(cmds...)
	case objectsMsg:
		if st := s.conns[m.conn]; st == nil || st.dbs[m.db] == nil {
			return nil
		}
		ds := s.dbState(m.conn, m.db)
		delete(ds.loading, m.schema)
		if m.err != nil {
			ds.objErr[m.schema] = m.err
		} else {
			ds.objects[m.schema] = m.objs
		}
		s.rebuild()
		s.showDetails()
		if n, ok := s.tree.Selected(); ok {
			return s.loadDetails(n)
		}
		return nil
	case detailsMsg:
		s.details[m.key] = detail{d: m.d, err: m.err}
		s.showDetails()
		return nil
	case txMsg:
		return s.txDone(m)
	case ranMsg:
		if m.id != s.runID {
			return nil
		}
		if s.cancel != nil {
			s.cancel()
		}
		s.cancel = nil
		if m.err != nil && s.cancelled {
			m.err = errors.New("Cancelled")
		}
		s.results.finish(m.res, m.err, m.took, m.notices)
		s.markError(m.err)
		s.inTx[s.ranKey] = m.tx
		s.showRight(true)
		return nil
	case tea.KeyPressMsg:
		if m.String() == "ctrl+c" && s.cancel != nil {
			ctx.Stop()
			s.cancel()
			s.cancelled = true
			return s.bar.Say("Cancelling…")
		}
		if m.String() == "ctrl+c" && len(s.uncommitted("")) > 0 {
			ctx.Stop()
			return s.guard(ctx, s.uncommitted(""), "quit", func() tea.Cmd { return tea.Quit })
		}
		if id := ctx.FocusedID(); id == "tree" || id == "details" || id == "results" || id == "query" {
			s.last = id
		}
		if ctx.FocusedID() == "query" {
			return nil
		}
		if cmd, ok := s.act(ctx, m.String()); ok {
			ctx.Stop()
			return cmd
		}
		if id := ctx.FocusedID(); m.String() == "esc" && (id == "details" || id == "results") {
			ctx.Focus("tree")
		}
	}
	return nil
}

// act runs a global key, from the keyboard or the palette.
func (s *Shell) act(ctx *tui.Ctx, key string) (tea.Cmd, bool) {
	switch key {
	case "q":
		return s.guard(ctx, s.uncommitted(""), "quit", func() tea.Cmd { return tea.Quit }), true
	case "C":
		return s.commit(), true
	case "R":
		return s.rollback(ctx), true
	case "ctrl+p", "?":
		s.menu.SetGroups(ctx.Commands())
		s.menuBox.Style.Display = tui.DisplayFlex
		ctx.Focus("menu")
	case "a":
		s.askConn(ctx, db.Conn{}, "")
	case "e":
		n, ok := s.tree.Selected()
		if !ok {
			return s.bar.Say("No connection to edit: a adds one"), true
		}
		c, _ := s.conn(n.Conn)
		if open := s.uncommitted(n.Conn); len(open) > 0 {
			return s.bar.Say("Commit (C) or roll back (R) on " + strings.Join(open, ", ") + " first: saving reconnects"), true
		}
		s.askConn(ctx, c, c.Name)
	case "d":
		n, ok := s.tree.Selected()
		if !ok {
			return nil, true
		}
		if open := s.uncommitted(n.Conn); len(open) > 0 {
			return s.bar.Say("Commit (C) or roll back (R) on " + strings.Join(open, ", ") + " first"), true
		}
		s.bar.Confirm(ctx, "Delete the connection "+n.Conn+"? Its saved settings and password go.", func(*tui.Ctx) tea.Cmd {
			s.disconnect(n.Conn)
			s.cfg.Connections = slices.DeleteFunc(s.cfg.Connections, func(c db.Conn) bool { return c.Name == n.Conn })
			s.rebuild()
			s.showDetails()
			if err := s.cfg.Save(s.cfgPath); err != nil {
				return s.bar.Say("Not saved: " + err.Error())
			}
			return s.bar.Say("Deleted " + n.Conn)
		})
	case "r":
		n, _ := s.tree.Selected()
		return s.guard(ctx, s.uncommitted(n.Conn), "reconnect", s.refresh), true
	case "i", "/":
		ctx.Focus("query")
	case "f5":
		return s.run(ctx, s.query.Value()), true
	case "W":
		return s.toggleWrites(ctx), true
	case "o":
		if !s.results.shown {
			return s.bar.Say("Nothing has run yet: i writes a query"), true
		}
		s.showRight(s.resultsNode.Style.Display == tui.DisplayNone)
	default:
		return nil, false
	}
	return nil, true
}

func (s *Shell) key(k string) func(*tui.Ctx) tea.Cmd {
	return func(ctx *tui.Ctx) tea.Cmd {
		cmd, _ := s.act(ctx, k)
		return cmd
	}
}

// Commands act on the selected connection; the app's follow in the palette.
func (t *Tree) Commands() []tui.CommandGroup {
	s := t.shell
	n, ok := t.Selected()
	if !ok {
		return nil
	}
	cmd := func(label, key string) tui.Command { return tui.Command{Label: label, Key: key, Do: s.key(key)} }
	return []tui.CommandGroup{{Name: n.Conn, Commands: []tui.Command{
		cmd("Write a query here", "i"), cmd("Edit this connection…", "e"),
		cmd("Reconnect and reload", "r"), cmd("Delete this connection…", "d"),
	}}}
}

func (s *Shell) Commands() []tui.CommandGroup {
	cmd := func(label, key string) tui.Command { return tui.Command{Label: label, Key: key, Do: s.key(key)} }
	conn := []tui.Command{cmd("Add connection…", "a")}
	query := []tui.Command{cmd("Write a query", "i"), {Label: "Run the query", Key: "f5", Do: func(ctx *tui.Ctx) tea.Cmd {
		return s.run(ctx, s.query.Value())
	}}}
	if s.results.shown {
		query = append(query, cmd("Results or details", "o"))
	}
	if w, ok := s.where(); ok && w.key != "" {
		label := "Let queries on " + w.label + " write…"
		if s.writes[w.key] {
			label = "Make queries on " + w.label + " read-only again"
		}
		query = append(query, cmd(label, "W"))
		if s.inTx[w.key] != "" {
			query = append(query, cmd("Commit", "C"), cmd("Roll back…", "R"))
		}
	}
	return []tui.CommandGroup{{Name: "Connections", Commands: conn}, {Name: "Query", Commands: query},
		{Name: "App", Commands: []tui.Command{cmd("Quit", "q")}}}
}

// askConn asks for a connection's name, URL and password in turn; editing
// when old names one, where an empty password keeps the saved one.
func (s *Shell) askConn(ctx *tui.Ctx, c db.Conn, old string) {
	s.bar.Ask(ctx, "Name: ", "what the tree calls it", c.Name, 0, func(ctx *tui.Ctx, name string) tea.Cmd {
		if name == "" {
			return s.bar.Say("A connection needs a name")
		}
		if _, taken := s.conn(name); taken && name != old {
			return s.bar.Say("There is a connection called " + name + " already")
		}
		url := ""
		if old != "" {
			url = c.URL(false)
		}
		s.bar.Ask(ctx, "URL: ", "postgres://user@host:5432/database?sslmode=require", url, 0, func(ctx *tui.Ctx, u string) tea.Cmd {
			nc, err := db.ParseURL(name, u)
			if err != nil {
				return s.bar.Say(err.Error())
			}
			if nc.Password != "" {
				return s.saveConn(nc, old)
			}
			hint := "empty for none"
			if old != "" && c.Password != "" {
				hint = "empty keeps the saved one"
			}
			s.bar.Ask(ctx, "Password: ", hint, "", '•', func(_ *tui.Ctx, pw string) tea.Cmd {
				nc.Password = pw
				if pw == "" && old != "" {
					nc.Password = c.Password
				}
				return s.saveConn(nc, old)
			})
			return nil
		})
		return nil
	})
}

func (s *Shell) saveConn(c db.Conn, old string) tea.Cmd {
	verb := "Added "
	if old == "" {
		s.cfg.Connections = append(s.cfg.Connections, c)
	} else {
		verb = "Saved "
		s.disconnect(old)
		for i := range s.cfg.Connections {
			if s.cfg.Connections[i].Name == old {
				s.cfg.Connections[i] = c
			}
		}
		if old != c.Name {
			for k := range s.open {
				if k == old || strings.HasPrefix(k, old+"\x00") {
					delete(s.open, k)
				}
			}
		}
	}
	s.rebuild()
	for i, n := range s.tree.Items {
		if n.Kind == kConn && n.Conn == c.Name {
			s.tree.Select(i)
		}
	}
	var cmd tea.Cmd
	if old != "" && s.open[c.Name] {
		cmd = s.connect(c.Name)
		s.rebuild()
	}
	s.showDetails()
	if err := s.cfg.Save(s.cfgPath); err != nil {
		return tea.Batch(cmd, s.bar.Say("Not saved: "+err.Error()))
	}
	next := " · Enter connects"
	if cmd != nil {
		next = " · reconnecting"
	}
	return tea.Batch(cmd, s.bar.Say(verb+c.Name+next))
}

func (s *Shell) statusLine() string {
	n, ok := s.tree.Selected()
	if !ok {
		return faint.Render("No connections yet: a adds one")
	}
	st := s.conns[n.Conn]
	switch {
	case st == nil || (st.sess == nil && !st.connecting && st.err == nil):
		return n.Conn + faint.Render(" · not connected")
	case st.connecting:
		return n.Conn + faint.Render(" · connecting…")
	case st.err != nil:
		return n.Conn + faint.Render(" · not connected")
	}
	w, _ := s.where()
	mode := " · read-only"
	switch {
	case w.sess == nil:
		mode = " · not open"
	case s.writes[w.key]:
		mode = " · queries may write"
	}
	return n.Conn + faint.Render(" · "+st.server.User+"@"+w.db+mode)
}

func tree(s *Shell) *tui.Node {
	s.conns, s.open, s.details = map[string]*connState{}, map[string]bool{}, map[string]detail{}
	s.writes, s.inTx = map[string]bool{}, map[string]string{}
	s.loadHistory()
	s.results = &Results{}
	s.query = &QueryBox{shell: s, at: -1}
	s.query.Language = "q.sql"
	s.query.Placeholder = "SQL · F5 or Ctrl+S runs · ↑ for earlier queries"
	s.query.OnSubmit = func(ctx *tui.Ctx, v string) tea.Cmd { return s.run(ctx, v) }
	s.query.OnCancel = func(ctx *tui.Ctx) tea.Cmd {
		ctx.Focus("tree")
		return nil
	}
	s.tree = &Tree{shell: s}
	s.popup = widget.NewPopupMenu("context")
	s.tree.Row = s.row
	s.tree.Skip = func(n Node) bool { return n.Kind == kNote }
	s.tree.OnMove = func(_ *tui.Ctx, n Node) tea.Cmd { return s.moved(n) }
	s.view = &widget.Viewport{}
	s.bar = &widget.StatusBar{ID: "status", HintsFor: s.hints,
		Line: s.statusLine, OnClose: func(ctx *tui.Ctx) { ctx.Focus(s.last) }}
	s.menu = widget.NewMenu()
	s.menu.OnClose = func(ctx *tui.Ctx) {
		s.menuBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.last)
	}
	s.last = "tree"
	s.menuBox = tui.El(s.menu, tui.ID("menu"), tui.Title("Commands"), tui.With(func(st *tui.Style) {
		st.Float, st.Border, st.Display = true, true, tui.DisplayNone
		st.Padding = tui.Edges{Left: 1, Right: 1}
	}))
	s.rebuild()
	s.showDetails()
	pane := func(grow bool) tui.Option {
		return tui.With(func(st *tui.Style) {
			st.Border = true
			st.Padding = tui.Edges{Left: 1, Right: 1}
			if grow {
				st.Grow = 1
			} else {
				st.Width = tui.Pct(35)
			}
		})
	}
	s.detailsNode = tui.El(s.view, tui.ID("details"), tui.Title("Details"), pane(true))
	s.resultsNode = tui.El(s.results, tui.ID("results"), tui.Title("Results"), pane(true))
	s.queryNode = tui.El(s.query, tui.ID("query"), tui.Title("Query"), tui.With(func(st *tui.Style) {
		st.Border, st.Height = true, tui.C(queryRows)
		st.Padding = tui.Edges{Left: 1, Right: 1}
	}))
	s.showRight(false)
	return tui.El(s, tui.Kids(
		tui.El(&tui.Box{}, tui.With(func(st *tui.Style) { st.Direction = tui.Row; st.Grow = 1 }), tui.Kids(
			tui.El(s.tree, tui.ID("tree"), tui.Title("Connections"), pane(false)),
			tui.El(&tui.Box{}, tui.With(func(st *tui.Style) { st.Grow = 1 }), tui.Kids(s.detailsNode, s.resultsNode, s.queryNode)),
		)),
		tui.El(s.bar, tui.ID("status"), tui.With(func(st *tui.Style) { st.Padding = tui.Edges{Left: 1, Right: 1} })),
		s.menuBox, s.popup.Node(),
	))
}

func main() {
	cfgPath := flag.String("config", "", "settings file (default: user config dir, tui/db.yaml)")
	flag.Parse()
	if *cfgPath == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		*cfgPath = filepath.Join(dir, "tui", "db.yaml")
	}
	cfg, err := db.LoadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	s := &Shell{cfg: cfg, cfgPath: *cfgPath}
	_, err = tea.NewProgram(tui.New(tree(s))).Run()
	if s.cancel != nil {
		s.cancel()
	}
	s.closeAll()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// queryRows is the query pane's height, its border included.
const queryRows = 9

func (s *Shell) hints(ctx *tui.Ctx) string {
	switch ctx.FocusedID() {
	case "query":
		return "f5 or ctrl+s runs · ↑ earlier queries · esc back · tab next pane"
	}
	if w, ok := s.where(); ok && s.inTx[w.key] != "" {
		return "C commits · R rolls back · f5 runs · ctrl+p commands · q quit"
	}
	switch ctx.FocusedID() {
	case "results":
		if len(s.results.notices) > 0 {
			return "enter shows the row · m messages · ← → columns · o details · esc back"
		}
		return "enter shows the row · ← → columns · o details · esc back"
	}
	return "enter opens · i query · f5 runs it · a add · ctrl+p commands · q quit"
}
