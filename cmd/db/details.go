package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"tui/db"
	"tui/widget"
)

// showDetails puts the selected node's details in the right pane, keeping
// the scroll while it is the same node.
func (s *Shell) showDetails() {
	n, ok := s.tree.Selected()
	text := ""
	if !ok {
		text = faint.Render("No connections yet.\n\na adds one: a name, then a postgres:// URL, then the password.\nSessions are read-only.")
	} else {
		switch n.Kind {
		case kConn:
			text = s.connDetails(n)
		case kDB:
			text = s.dbDetails(n)
		case kSchema:
			text = s.schemaDetails(n)
		case kGroup:
			text = s.groupDetails(n)
		case kObject:
			text = s.objectDetails(n)
		}
	}
	if ok && n.key() == s.shown {
		s.view.Replace(text)
		return
	}
	s.shown = ""
	if ok {
		s.shown = n.key()
	}
	s.view.SetContent(text)
}

func (s *Shell) connDetails(n Node) string {
	c, _ := s.conn(n.Conn)
	var b strings.Builder
	b.WriteString(bold.Render(c.Name) + "\n")
	pw := "no password saved"
	if c.Password != "" {
		pw = "password saved"
	}
	b.WriteString(c.URL(false) + faint.Render(" · "+pw) + "\n\n")
	st := s.conns[n.Conn]
	switch {
	case st == nil || (st.sess == nil && !st.connecting && st.err == nil):
		b.WriteString(faint.Render("Not connected · Enter connects"))
	case st.connecting:
		b.WriteString(faint.Render("Connecting…"))
	case st.err != nil:
		b.WriteString("Not connected: " + st.err.Error() + "\n" + faint.Render("Enter or r tries again · e edits the connection"))
	default:
		v := st.server
		b.WriteString(fmt.Sprintf("PostgreSQL %s as %s\n", v.Version, v.User))
		b.WriteString(faint.Render(fmt.Sprintf("Entered through %s · statements time out after %s", v.Database, s.cfg.StatementTimeout())) + "\n\n")
		rows := [][]string{}
		for _, d := range st.databases {
			access := ""
			if !d.CanConnect {
				access = "no access"
			}
			rows = append(rows, []string{d.Name, size(d.Size), d.Owner, access, firstLine(d.Comment)})
		}
		b.WriteString(bold.Render(fmt.Sprintf("%d %s", len(st.databases), plural(len(st.databases), "database", "databases"))) + "\n")
		b.WriteString(columns(rows, []bool{false, true, true, true, true}))
	}
	return strings.TrimRight(b.String(), "\n")
}

func (s *Shell) dbDetails(n Node) string {
	d, _ := s.database(n.Conn, n.DB)
	var b strings.Builder
	b.WriteString(bold.Render(n.DB) + faint.Render(" · database on "+n.Conn) + "\n")
	if d.Comment != "" {
		b.WriteString(d.Comment + "\n")
	}
	b.WriteString(fmt.Sprintf("%s · owner %s · %s\n\n", size(d.Size), d.Owner, d.Encoding))
	ds := s.conns[n.Conn].dbs[n.DB]
	switch {
	case ds == nil || (ds.sess == nil && !ds.connecting && ds.err == nil) || (!ds.loaded && !ds.connecting && ds.err == nil):
		if !d.CanConnect {
			b.WriteString(faint.Render("You may not connect to it"))
		} else {
			b.WriteString(faint.Render("Not open · Enter opens it"))
		}
	case ds.connecting:
		b.WriteString(faint.Render("Opening…"))
	case ds.err != nil:
		b.WriteString("Not open: " + ds.err.Error() + "\n" + faint.Render("Enter tries again"))
	default:
		mode := bold.Render("Read-only") + faint.Render(" session")
		if s.writes[sk(n.Conn, n.DB)] {
			mode = bold.Render("Writes on") + faint.Render(": kept only when C commits")
		}
		b.WriteString(mode + "\n")
		b.WriteString(faint.Render(fmt.Sprintf("%d %s", len(ds.schemas), plural(len(ds.schemas), "schema", "schemas"))))
	}
	return b.String()
}

func (s *Shell) schemaDetails(n Node) string {
	st := s.dbState(n.Conn, n.DB)
	var b strings.Builder
	b.WriteString(bold.Render(n.Schema) + faint.Render(" · schema in "+n.DB) + "\n\n")
	objs, ok := st.objects[n.Schema]
	switch {
	case st.objErr[n.Schema] != nil:
		b.WriteString(st.objErr[n.Schema].Error())
	case st.loading[n.Schema]:
		b.WriteString(faint.Render("Loading…"))
	case !ok:
		b.WriteString(faint.Render("Enter shows what is in it"))
	default:
		for _, g := range groups {
			k := s.count(Node{Kind: kGroup, Conn: n.Conn, DB: n.DB, Schema: n.Schema, Group: g.title})
			if k > 0 {
				b.WriteString(fmt.Sprintf("%-16s %d\n", g.title, k))
			}
		}
		if len(objs) == 0 {
			b.WriteString(faint.Render("Empty"))
		}
	}
	return b.String()
}

func (s *Shell) groupDetails(n Node) string {
	var b strings.Builder
	b.WriteString(bold.Render(n.Group) + faint.Render(" in "+n.Schema) + "\n\n")
	for _, o := range s.dbState(n.Conn, n.DB).objects[n.Schema] {
		if groupOf(o.Kind) != n.Group {
			continue
		}
		b.WriteString(o.Name)
		if o.Comment != "" {
			b.WriteString(faint.Render(" · " + firstLine(o.Comment)))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (s *Shell) objectDetails(n Node) string {
	o := n.Obj
	var b strings.Builder
	b.WriteString(bold.Render(o.Schema+"."+o.Name) + faint.Render(" · "+string(o.Kind)))
	d, ok := s.details[n.key()]
	if ok && !d.loading && d.err == nil && o.Kind.Relation() && o.Kind != db.View {
		rows := "never analysed"
		if d.d.Rows >= 0 {
			rows = fmt.Sprintf("~%s %s", thousands(d.d.Rows), plural(int(d.d.Rows), "row", "rows"))
		}
		b.WriteString(faint.Render(" · " + rows + " · " + size(d.d.Size)))
	}
	b.WriteString("\n")
	if o.Comment != "" {
		b.WriteString(o.Comment + "\n")
	}
	b.WriteString("\n")
	switch {
	case !ok || d.loading:
		b.WriteString(faint.Render("Loading…"))
		return b.String()
	case d.err != nil:
		b.WriteString(d.err.Error())
		return b.String()
	}
	dd := d.d
	if len(dd.Columns) > 0 {
		b.WriteString(bold.Render("Columns") + "\n")
		var rows [][]string
		for _, c := range dd.Columns {
			null := ""
			if c.NotNull {
				null = "not null"
			}
			key := ""
			if c.Key {
				key = "key"
			}
			rows = append(rows, []string{c.Name, c.Type, null, key, c.Default, firstLine(c.Comment)})
		}
		b.WriteString(columns(rows, []bool{false, false, true, true, false, true}))
	}
	if len(dd.Indexes) > 0 {
		b.WriteString("\n" + bold.Render("Indexes") + "\n")
		for _, x := range dd.Indexes {
			b.WriteString(x.Name + faint.Render(" · "+indexPart(x.Def)) + "\n")
		}
	}
	if len(dd.Constraints) > 0 {
		b.WriteString("\n" + bold.Render("Constraints") + "\n")
		for _, c := range dd.Constraints {
			b.WriteString(c.Name + faint.Render(" · "+c.Kind) + "  " + c.Def + "\n")
		}
	}
	if len(dd.ReferencedBy) > 0 {
		b.WriteString("\n" + bold.Render("Referenced by") + "\n")
		for _, c := range dd.ReferencedBy {
			b.WriteString(c.From + faint.Render(" · "+c.Name) + "  " + c.Def + "\n")
		}
	}
	if dd.Definition != "" {
		if o.Kind.Relation() {
			b.WriteString("\n" + bold.Render("Definition") + "\n")
		}
		if o.Kind == db.Sequence {
			b.WriteString(dd.Definition + "\n")
		} else {
			for _, l := range widget.Highlight("x.sql", strings.TrimRight(dd.Definition, "\n")) {
				b.WriteString(l.Render(nil, widget.MarkNone, false) + "\n")
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// indexPart is an index definition from USING on: the name and table are
// already said.
func indexPart(def string) string {
	if i := strings.Index(def, " USING "); i >= 0 {
		return strings.TrimSpace(def[i+len(" USING "):])
	}
	return def
}

// columns lays rows out in aligned columns, faint where asked.
func columns(rows [][]string, dim []bool) string {
	width := make([]int, len(dim))
	for _, r := range rows {
		for i, c := range r {
			width[i] = max(width[i], ansi.StringWidth(c))
		}
	}
	var b strings.Builder
	for _, r := range rows {
		var cells []string
		for i, c := range r {
			if width[i] == 0 {
				continue
			}
			pad := c + strings.Repeat(" ", width[i]-ansi.StringWidth(c))
			if dim[i] {
				pad = faint.Render(pad)
			}
			cells = append(cells, pad)
		}
		b.WriteString(strings.TrimRight(strings.Join(cells, "  "), " ") + "\n")
	}
	return b.String()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func size(b int64) string {
	switch {
	case b < 1<<10:
		return fmt.Sprintf("%d B", b)
	case b < 1<<20:
		return fmt.Sprintf("%.0f kB", float64(b)/(1<<10))
	case b < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
}
