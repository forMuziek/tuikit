// Command rss is a feed reader: RSS and Atom feeds fetched on a schedule and
// kept in SQLite, articles read in full in the terminal.
package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/rss"
	"tui/widget"
)

const (
	noteFor = 8 * time.Second
	// checkEvery is how often the app looks for due feeds; each feed's own
	// interval is set by rss from its posting pace.
	checkEvery = time.Minute
	spinEvery  = 100 * time.Millisecond
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

var (
	faint = lipgloss.NewStyle().Faint(true)
	bold  = lipgloss.NewStyle().Bold(true)
)

type (
	feedsMsg struct {
		feeds     []rss.Feed
		collapsed map[string]bool
	}
	itemsMsg struct {
		src   source
		items []rss.Item
	}
	editMsg      struct{ feed rss.Feed }
	editGroupMsg struct{ group string }
	removeMsg    struct{ feed rss.Feed }
	// feedAction runs a feeds-pane key on its selection, from the menu.
	feedAction struct{ key string }
	// noteMsg reports a finished action in the status line.
	noteMsg        string
	noteExpiredMsg struct{ id int }
	addedMsg       struct {
		raw  string
		feed rss.Feed
		err  error
	}
	markedMsg struct {
		feed string
		n    int64
	}
	previewMsg struct{ item *rss.Item }
	pageMsg    struct {
		item int64
		page string
		err  error
	}
	refreshStartMsg struct {
		ch    <-chan rss.Result
		total int
	}
	refreshResultMsg struct {
		ch  <-chan rss.Result
		res rss.Result
	}
	refreshedMsg struct{}
	busyMsg      struct{}
	spinMsg      struct{}
	tickMsg      struct{}
	errMsg       struct{ err error }
)

type backend struct {
	st *rss.Store
	fe *rss.Fetcher
}

func (b *backend) loadFeeds() tea.Msg {
	fs, err := b.st.Feeds()
	if err != nil {
		return errMsg{err}
	}
	collapsed, err := b.st.Collapsed()
	if err != nil {
		return errMsg{err}
	}
	return feedsMsg{fs, collapsed}
}

func (b *backend) loadItems(src source) tea.Cmd {
	return func() tea.Msg {
		items, err := b.st.Items(src.sel)
		if err != nil {
			return errMsg{err}
		}
		return itemsMsg{src, items}
	}
}

// change applies one edit to a feed and reloads the feed list.
func (b *backend) change(edit func() error) tea.Cmd {
	return func() tea.Msg {
		if err := edit(); err != nil {
			return errMsg{err}
		}
		return b.loadFeeds()
	}
}

// addFeed finds the feed behind what was typed, stores it and fetches it once
// so it arrives with items.
func (b *backend) addFeed(raw, auth string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		u, err := b.fe.Discover(ctx, raw, auth)
		if err != nil {
			return addedMsg{raw: raw, err: err}
		}
		id, err := b.st.AddFeed(u)
		if err == nil && auth != "" {
			err = b.st.SetAuth(id, auth)
		}
		if err != nil {
			return addedMsg{raw: raw, err: err}
		}
		if _, err := b.fe.Refresh(ctx, rss.Feed{ID: id, URL: u, Auth: auth}); err != nil {
			return addedMsg{raw: raw, err: err}
		}
		fs, err := b.st.Feeds()
		for _, f := range fs {
			if f.ID == id {
				return addedMsg{raw: raw, feed: f}
			}
		}
		return addedMsg{raw: raw, err: err}
	}
}

// refresh fetches the feeds that are due, or all of them when forced, and
// reports each result as it lands; Shell drains them with waitResult.
func (b *backend) refresh(force bool) tea.Cmd {
	return func() tea.Msg {
		feeds, err := b.st.Feeds()
		if err != nil {
			return errMsg{err}
		}
		if !force {
			feeds = rss.Due(feeds, time.Now())
		}
		ch := make(chan rss.Result, len(feeds))
		go func() {
			b.fe.RefreshFeeds(context.Background(), feeds, func(r rss.Result) { ch <- r })
			close(ch)
		}()
		return refreshStartMsg{ch, len(feeds)}
	}
}

func waitResult(ch <-chan rss.Result) tea.Cmd {
	return func() tea.Msg {
		r, ok := <-ch
		if !ok {
			return refreshedMsg{}
		}
		return refreshResultMsg{ch, r}
	}
}

func busy() tea.Msg { return busyMsg{} }

func (b *backend) markRead(id int64) tea.Cmd {
	return func() tea.Msg {
		if err := b.st.SetRead(id, true); err != nil {
			return errMsg{err}
		}
		return b.loadFeeds()
	}
}

func (b *backend) markAllRead(src source) tea.Cmd {
	return func() tea.Msg {
		n, err := b.st.MarkAllRead(src.sel)
		if err != nil {
			return errMsg{err}
		}
		return markedMsg{src.label, n}
	}
}

func (b *backend) rename(f rss.Feed, name string) tea.Cmd {
	if name == f.Title {
		name = ""
	}
	return b.change(func() error { return b.st.SetName(f.ID, name) })
}

// loadPage fetches an item's page, sending its feed's auth only to the feed's
// own host.
func (b *backend) loadPage(it rss.Item) tea.Cmd {
	return func() tea.Msg {
		var auth string
		if fs, err := b.st.Feeds(); err == nil {
			for _, f := range fs {
				if f.ID == it.FeedID && f.Auth != "" && sameHost(f.URL, it.Link) {
					auth = f.Auth
				}
			}
		}
		page, err := b.fe.Page(context.Background(), it.Link, auth)
		if err == nil {
			err = b.st.SetPage(it.ID, page)
		}
		return pageMsg{it.ID, page, err}
	}
}

func sameHost(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && ua.Host == ub.Host
}

func (b *backend) importOPML(path string) tea.Cmd {
	return func() tea.Msg {
		n, err := importOPML(b.st, path)
		if err != nil {
			return noteMsg("Import failed: " + err.Error())
		}
		return noteMsg(fmt.Sprintf("Imported %d feeds from %s", n, path))
	}
}

func (b *backend) exportOPML(path string) tea.Cmd {
	return func() tea.Msg {
		n, err := exportOPML(b.st, path)
		if err != nil {
			return noteMsg("Export failed: " + err.Error())
		}
		return noteMsg(fmt.Sprintf("Exported %d feeds to %s", n, path))
	}
}

func importOPML(st *rss.Store, path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	subs, err := rss.ReadOPML(f)
	if err != nil {
		return 0, err
	}
	for _, sub := range subs {
		id, err := st.AddFeed(sub.URL)
		if err == nil {
			err = st.SetName(id, sub.Name)
		}
		if err == nil {
			err = st.SetGroup(id, sub.Group)
		}
		if err != nil {
			return 0, err
		}
	}
	return len(subs), nil
}

// exportOPML writes to a temporary file first, so a failed export never
// leaves half a file over an earlier good one.
func exportOPML(st *rss.Store, path string) (int, error) {
	fs, err := st.Feeds()
	if err != nil {
		return 0, err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	err = rss.WriteOPML(f, fs)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return len(fs), nil
}

func tick() tea.Cmd { return tea.Tick(checkEvery, func(time.Time) tea.Msg { return tickMsg{} }) }

// Shell is the root: app-wide keys, background refresh and the status line.
type Shell struct {
	b        *backend
	bar      *Status
	panes    [3]*tui.Node // feeds, items, article
	menu     *tui.Node
	popup    *widget.PopupMenu
	lastPane string
	// summary is the last refresh's result and stays; note is the last
	// action's and clears after noteFor, so it never reads as the answer to a
	// later action.
	summary    string
	note       string
	noteID     int
	refreshing bool
	addingFeed bool
	adding     string
	// quiet refreshes (the timer's) leave the status alone when nothing was due.
	quiet bool
	next  time.Time
	// Progress of the running refresh.
	total, done, added, failed int
	spinning                   bool
	frame                      int
}

// Arrange fits the panes to the terminal width: all three when they fit, else
// the focused pane and its neighbour, else the focused pane alone. Collapsed
// panes get zero width rather than Display none so Tab still reaches them.
func (s *Shell) Arrange(ctx *tui.Ctx, w, _ int) {
	for _, p := range s.panes {
		if p.ID == ctx.FocusedID() {
			s.lastPane = p.ID
		}
	}
	feeds, items, article := s.panes[0], s.panes[1], s.panes[2]
	set := func(n *tui.Node, width tui.Size, grow int) { n.Style.Width, n.Style.Grow = width, grow }
	fill, hide := tui.Size{}, tui.C(0)
	switch {
	case w >= 120:
		set(feeds, tui.C(30), 0)
		set(items, tui.Pct(40), 0)
		set(article, fill, 1)
	case w >= 80 && s.lastPane == "feeds":
		set(feeds, tui.Pct(40), 0)
		set(items, fill, 1)
		set(article, hide, 0)
	case w >= 80:
		set(feeds, hide, 0)
		set(items, tui.Pct(45), 0)
		set(article, fill, 1)
	default:
		for _, n := range s.panes {
			if n.ID == s.lastPane {
				set(n, fill, 1)
			} else {
				set(n, hide, 0)
			}
		}
	}
}

func (s *Shell) Init() tea.Cmd {
	return tea.Batch(s.b.loadFeeds, s.startRefresh(false), tick())
}

func (s *Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.ContextMenu:
		return s.popup.Open(ctx, m)
	case tea.KeyPressMsg:
		switch m.String() {
		case "q":
			return tea.Quit
		case "r":
			return s.startRefresh(true)
		case "A":
			ctx.Stop()
			return s.b.markAllRead(s.items().src)
		case "a":
			ctx.Stop()
			s.bar.ask(ctx, promptAdd, rss.Feed{})
			return nil
		case "ctrl+p", "?":
			ctx.Stop()
			s.menu.Component.(*widget.Menu).SetGroups(ctx.Commands())
			s.menu.Style.Display = tui.DisplayFlex
			ctx.Focus("menu")
			return nil
		}
	case noteMsg:
		return tea.Batch(s.say(string(m)), s.b.loadFeeds)
	case noteExpiredMsg:
		if m.id == s.noteID {
			s.note = ""
		}
	case markedMsg:
		return tea.Batch(s.say(fmt.Sprintf("Marked %d read in %s", m.n, m.feed)), s.b.loadFeeds)
	case addedMsg:
		s.addingFeed = false
		if rss.NeedsAuth(m.err) {
			s.bar.raw = m.raw
			s.bar.ask(ctx, promptAddAuth, rss.Feed{})
			return s.say("That feed needs a login")
		}
		if m.err != nil {
			return tea.Batch(s.say("Not added: "+m.err.Error()), s.b.loadFeeds)
		}
		s.bar.ask(ctx, promptName, m.feed)
		return tea.Batch(s.say("Added "+m.feed.Label()), s.b.loadFeeds)
	case tickMsg:
		cmd := s.startRefresh(false)
		s.quiet = true
		return tea.Batch(cmd, tick())
	case feedsMsg:
		s.next = time.Time{}
		for _, f := range m.feeds {
			if s.next.IsZero() || f.NextFetch.Before(s.next) {
				s.next = f.NextFetch
			}
		}
	case refreshStartMsg:
		s.total = m.total
		return waitResult(m.ch)
	case refreshResultMsg:
		s.done++
		s.added += m.res.Added
		if m.res.Err != nil {
			s.failed++
		}
		return tea.Batch(waitResult(m.ch), s.b.loadFeeds)
	case refreshedMsg:
		s.refreshing = false
		switch {
		case s.total == 0 && s.quiet:
		case s.total == 0:
			s.summary = "Up to date"
		default:
			s.summary = fmt.Sprintf("Updated %s · %d new", time.Now().Format("15:04"), s.added)
			if s.failed > 0 {
				s.summary += fmt.Sprintf(" · %d failed", s.failed)
			}
		}
		return s.b.loadFeeds
	case busyMsg:
		return s.spin()
	case spinMsg:
		s.frame++
		if s.busy() {
			return tea.Tick(spinEvery, func(time.Time) tea.Msg { return spinMsg{} })
		}
		s.spinning = false
	case errMsg:
		return s.say("Error: " + m.err.Error())
	}
	return nil
}

// say shows text in the status line until noteFor passes or another note
// replaces it.
func (s *Shell) say(text string) tea.Cmd {
	s.note = text
	s.noteID++
	id := s.noteID
	return tea.Tick(noteFor, func(time.Time) tea.Msg { return noteExpiredMsg{id} })
}

func (s *Shell) newMenu() *widget.Menu {
	m := widget.NewMenu()
	m.OnClose = func(ctx *tui.Ctx) {
		s.menu.Style.Display = tui.DisplayNone
		ctx.Focus(s.lastPane)
	}
	return m
}

// Commands are the palette's global group, after the focused pane's own.
func (s *Shell) Commands() []tui.CommandGroup {
	return []tui.CommandGroup{{Name: "Reader", Commands: []tui.Command{
		{Label: "Add feed", Key: "a", Do: func(ctx *tui.Ctx) tea.Cmd {
			s.bar.ask(ctx, promptAdd, rss.Feed{})
			return nil
		}},
		{Label: "Mark all read", Key: "A", Do: func(*tui.Ctx) tea.Cmd { return s.b.markAllRead(s.items().src) }},
		{Label: "Refresh all", Key: "r", Do: func(*tui.Ctx) tea.Cmd { return s.startRefresh(true) }},
		{Label: "Import OPML…", Do: func(ctx *tui.Ctx) tea.Cmd {
			s.bar.ask(ctx, promptImport, rss.Feed{})
			return nil
		}},
		{Label: "Export OPML…", Do: func(ctx *tui.Ctx) tea.Cmd {
			s.bar.ask(ctx, promptExport, rss.Feed{})
			return nil
		}},
		{Label: "Quit", Key: "q", Do: func(*tui.Ctx) tea.Cmd { return tea.Quit }},
	}}}
}

// Commands act on the selected feed or group.
func (l *FeedList) Commands() []tui.CommandGroup {
	feeds := func(label, key string) tui.Command {
		return tui.Command{Label: label, Key: key, Do: func(*tui.Ctx) tea.Cmd { return tui.Send("feeds", feedAction{key}) }}
	}
	return []tui.CommandGroup{{Name: "Feeds", Commands: []tui.Command{
		feeds("Edit feed or group", "e"),
		feeds("Next colour", "c"),
		feeds("Remove feed", "d"),
		feeds("Fold or unfold group", "space"),
	}}}
}

func (s *Shell) items() *ItemList { return s.panes[1].Component.(*ItemList) }

func (s *Shell) article() *Article { return s.panes[2].Component.(*Article) }

func (s *Shell) startRefresh(force bool) tea.Cmd {
	if s.refreshing {
		return nil
	}
	s.refreshing, s.quiet = true, false
	s.total, s.done, s.added, s.failed = 0, 0, 0, 0
	return tea.Batch(s.b.refresh(force), s.spin())
}

func (s *Shell) busy() bool { return s.refreshing || s.addingFeed || s.article().loading }

func (s *Shell) spin() tea.Cmd {
	if s.spinning {
		return nil
	}
	s.spinning = true
	return tea.Tick(spinEvery, func(time.Time) tea.Msg { return spinMsg{} })
}

// line is the status text: what is in progress, with a spinner, else the last
// message.
func (s *Shell) line() string {
	var doing string
	switch {
	case s.refreshing && s.total > 0:
		doing = fmt.Sprintf("Refreshing %d/%d", s.done, s.total)
	case s.addingFeed:
		doing = "Adding " + s.adding + "…"
	case s.article().loading:
		doing = "Loading page…"
	case s.note != "":
		return s.note
	default:
		if s.next.After(time.Now()) {
			return s.summary + faint.Render(" · next check "+s.next.Format("15:04"))
		}
		return s.summary
	}
	return spinner[s.frame%len(spinner)] + " " + doing
}

func (*Shell) Render(*tui.Ctx, int, int) string { return "" }

type prompt int

const (
	promptNone prompt = iota
	promptAdd
	promptName
	promptGroup
	promptAuth
	promptAddAuth
	promptRenameGroup
	promptRemove
	promptImport
	promptExport
)

// Status is the bottom line: messages and key hints, or a prompt while one is
// open. Adding a feed asks for its address (and a login if the server wants
// one), then offers its title as a name; editing one asks for its name, group
// and login in turn.
type Status struct {
	shell   *Shell
	input   widget.Input
	prompt  prompt
	feed    rss.Feed // being edited or removed
	group   string   // being renamed
	raw     string   // being added, while asking for its login
	edited  string   // name the edited feed ends up with
	editing bool
}

func newStatus(shell *Shell) *Status {
	s := &Status{shell: shell}
	shell.bar = s
	s.input.OnSubmit = func(ctx *tui.Ctx, v string) tea.Cmd {
		p := s.close(ctx)
		v = strings.TrimSpace(v)
		switch p {
		case promptAdd:
			if v == "" {
				return nil
			}
			shell.adding = v
			shell.addingFeed = true
			return tea.Batch(shell.b.addFeed(v, ""), shell.spin())
		case promptAddAuth:
			if v == "" {
				return nil
			}
			shell.adding = s.raw
			shell.addingFeed = true
			return tea.Batch(shell.b.addFeed(s.raw, v), shell.spin())
		case promptName:
			s.edited = cmp.Or(v, s.feed.Title)
			if !s.editing {
				return tea.Batch(shell.b.rename(s.feed, v), shell.say("Added "+s.edited))
			}
			cmd := shell.b.rename(s.feed, v)
			s.ask(ctx, promptGroup, s.feed)
			return cmd
		case promptGroup:
			cmd := shell.b.change(func() error { return shell.b.st.SetGroup(s.feed.ID, v) })
			s.ask(ctx, promptAuth, s.feed)
			return cmd
		case promptAuth:
			return tea.Batch(shell.b.change(func() error { return shell.b.st.SetAuth(s.feed.ID, v) }), shell.say("Saved "+s.edited))
		case promptRenameGroup:
			if v == "" || v == s.group {
				return nil
			}
			old := s.group
			return tea.Batch(shell.b.change(func() error { return shell.b.st.RenameGroup(old, v) }),
				shell.say("Renamed group "+old+" to "+v))
		case promptImport:
			if v == "" {
				return nil
			}
			return shell.b.importOPML(v)
		case promptExport:
			if v == "" {
				return nil
			}
			return shell.b.exportOPML(v)
		}
		return nil
	}
	s.input.OnCancel = func(ctx *tui.Ctx) tea.Cmd {
		s.close(ctx)
		return nil
	}
	return s
}

func (s *Status) ask(ctx *tui.Ctx, p prompt, f rss.Feed) {
	s.prompt, s.feed = p, f
	s.input.Mask = 0
	if p == promptAdd {
		s.editing = false
	}
	switch p {
	case promptAdd:
		s.input.Prompt = "Add feed: "
		s.input.Placeholder = "site or feed address, enter to add, esc to cancel"
		s.input.SetValue("")
	case promptName:
		s.input.Prompt = "Name: "
		s.input.Placeholder = "enter to keep, esc for the feed's own title"
		s.input.SetValue(f.Label())
	case promptGroup:
		s.input.Prompt = "Group: "
		s.input.Placeholder = "empty for none, enter to save, esc to cancel"
		s.input.SetValue(f.Group)
	case promptAuth, promptAddAuth:
		s.input.Prompt = "Authorization header: "
		s.input.Placeholder = "e.g. token abc…, empty for none, esc to cancel"
		s.input.Mask = '•'
		s.input.SetValue(f.Auth)
	case promptRenameGroup:
		s.input.Prompt = "Rename group: "
		s.input.Placeholder = ""
		s.input.SetValue(s.group)
	case promptImport:
		s.input.Prompt = "Import OPML from: "
		s.input.Placeholder = "file path"
		s.input.SetValue("")
	case promptExport:
		s.input.Prompt = "Export OPML to: "
		s.input.Placeholder = "file path"
		s.input.SetValue("rss.opml")
	}
	ctx.Focus("status")
}

func (s *Status) close(ctx *tui.Ctx) prompt {
	p := s.prompt
	s.prompt = promptNone
	ctx.Focus("feeds")
	return p
}

func (s *Status) Focusable() bool { return s.prompt != promptNone }

func (s *Status) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case editMsg:
		s.editing = true
		s.ask(ctx, promptName, m.feed)
		return nil
	case editGroupMsg:
		s.group = m.group
		s.ask(ctx, promptRenameGroup, rss.Feed{})
		return nil
	case removeMsg:
		s.ask(ctx, promptRemove, m.feed)
		return nil
	case tea.KeyPressMsg:
		if s.prompt == promptRemove && ctx.Focused() {
			ctx.Stop()
			s.close(ctx)
			if m.String() != "y" {
				return s.shell.say("Kept " + s.feed.Label())
			}
			f := s.feed
			return tea.Batch(s.shell.b.change(func() error { return s.shell.b.st.RemoveFeed(f.ID) }),
				s.shell.say("Removed "+f.Label()))
		}
	}
	if s.prompt == promptNone {
		return nil
	}
	return s.input.Update(ctx, msg)
}

func (*Status) Measure(w, _ int) (int, int) { return w, 1 }

func (s *Status) Render(ctx *tui.Ctx, w, h int) string {
	switch s.prompt {
	case promptNone:
	case promptRemove:
		return ansi.Truncate("Remove "+s.feed.Label()+" and its items? y to confirm, any other key to keep", w, "…")
	default:
		return s.input.Render(ctx, w, h)
	}
	keys := faint.Render("ctrl+p commands · tab pane · enter open · q quit")
	line := s.shell.line()
	gap := w - lipgloss.Width(line) - lipgloss.Width(keys)
	if gap < 1 {
		return ansi.Truncate(line, w, "…")
	}
	return line + strings.Repeat(" ", gap) + keys
}

// listDate is Latvian numeric style; the year shows only when it is not this
// year's, in place of the time.
func listDate(t time.Time) string {
	if t.Year() != time.Now().Year() {
		return t.Format("02.01.2006")
	}
	return t.Format("02.01. 15:04")
}

// ago is how long since t in at most three cells: now, 5m, 12h, 3d.
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case t.IsZero():
		return "–"
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 100*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	return "99d"
}

func sameItem(a, b rss.Item) bool { return a.ID == b.ID }

// colours are the palette slots a feed can be tinted with, by slot number.
var colours = []string{"none", "red", "green", "yellow", "blue", "magenta", "cyan"}

func tint(colour int, s string) string {
	if colour <= 0 || colour >= len(colours) {
		return s
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(strconv.Itoa(colour))).Render(s)
}

// source is a row in the feeds pane: All, a group, or one feed.
type source struct {
	sel    rss.Selection
	feed   rss.Feed
	isFeed bool
	folded bool
	label  string
	unread int
}

func (s source) same(o source) bool { return s.sel == o.sel }

// sources lays out the feeds pane: All, feeds in no group, then each group
// followed by its feeds unless folded. Store.Feeds already sorts feeds that
// way.
func sources(feeds []rss.Feed, collapsed map[string]bool) []source {
	out := []source{{label: "All"}}
	group := map[string]int{}
	for _, f := range feeds {
		out[0].unread += f.Unread
		if f.Group != "" {
			if _, ok := group[f.Group]; !ok {
				group[f.Group] = len(out)
				out = append(out, source{sel: rss.Selection{Group: f.Group}, label: f.Group, folded: collapsed[f.Group]})
			}
			out[group[f.Group]].unread += f.Unread
			if collapsed[f.Group] {
				continue
			}
		}
		out = append(out, source{sel: rss.Selection{Feed: f.ID}, feed: f, isFeed: true, label: f.Label(), unread: f.Unread})
	}
	return out
}

type FeedList struct {
	widget.List[source]
	b *backend
}

func newFeedList(b *backend) *FeedList {
	l := &FeedList{b: b}
	l.Row = func(s source, w int) string {
		name := s.label
		switch {
		case s.isFeed:
			marker := "  "
			if s.feed.Color != 0 {
				marker = tint(s.feed.Color, "●") + " "
			}
			if s.feed.Group != "" {
				marker = "  " + marker
			}
			name = marker + name
		case s.sel.Group != "":
			fold := "▾ "
			if s.folded {
				fold = "▸ "
			}
			name = fold + bold.Render(name)
		}
		count := ""
		switch {
		case s.feed.Error != "":
			count = "!"
		case s.unread > 0:
			count = fmt.Sprint(s.unread)
		}
		// Fixed widths keep ages and counts in columns down the pane.
		detail := fmt.Sprintf("%3s", count)
		if s.isFeed {
			detail = faint.Render(fmt.Sprintf("%3s", ago(s.feed.Fetched, time.Now()))) + " " + detail
		}
		return widget.Line(name, detail, w)
	}
	l.OnMove = func(_ *tui.Ctx, s source) tea.Cmd { return b.loadItems(s) }
	l.OnEnter = func(ctx *tui.Ctx, _ source) tea.Cmd {
		ctx.Focus("items")
		return nil
	}
	return l
}

func (l *FeedList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case feedsMsg:
		l.SetItems(sources(m.feeds, m.collapsed), source.same)
		s, _ := l.Selected()
		return l.b.loadItems(s)
	case feedAction:
		cmd, _ := l.act(ctx, m.key)
		return cmd
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		if cmd, ok := l.act(ctx, m.String()); ok {
			ctx.Stop()
			return cmd
		}
	}
	return l.List.Update(ctx, msg)
}

// act runs a feeds-pane key on the selected row, whether pressed here or
// picked from the menu, and says whether the key was one of its own.
func (l *FeedList) act(ctx *tui.Ctx, key string) (tea.Cmd, bool) {
	s, _ := l.Selected()
	group := !s.isFeed && s.sel.Group != ""
	switch {
	case key == "l" || key == "right":
		ctx.Focus("items")
	case key == "c" && s.isFeed:
		next := (s.feed.Color + 1) % len(colours)
		note := s.label + " is now " + colours[next]
		if next == 0 {
			note = s.label + " has no colour"
		}
		return tea.Batch(l.b.change(func() error { return l.b.st.SetColor(s.feed.ID, next) }),
			func() tea.Msg { return noteMsg(note) }), true
	case key == "e" && s.isFeed:
		return tui.Send("status", editMsg{s.feed}), true
	case key == "e" && group:
		return tui.Send("status", editGroupMsg{s.sel.Group}), true
	case key == "d" && s.isFeed:
		return tui.Send("status", removeMsg{s.feed}), true
	case key == "space" && group:
		return l.b.change(func() error { return l.b.st.SetCollapsed(s.sel.Group, !s.folded) }), true
	case key == "c" || key == "e" || key == "d" || key == "space":
	default:
		return nil, false
	}
	return nil, true
}

func (l *FeedList) Render(ctx *tui.Ctx, w, h int) string {
	if len(l.Items) <= 1 {
		return faint.Render("No feeds yet.\n\nPress a to add one.")
	}
	return l.List.Render(ctx, w, h)
}

type ItemList struct {
	widget.List[rss.Item]
	b      *backend
	src    source
	loaded bool
}

func (l *ItemList) Title() string { return l.src.label }

func newItemList(b *backend) *ItemList {
	l := &ItemList{b: b}
	l.Row = func(it rss.Item, w int) string {
		// Read items keep a faint dot when their feed has a colour, so the
		// colour still shows which feed they came from.
		mark := tint(it.FeedColor, "•") + " "
		switch {
		case it.Read && it.FeedColor != 0:
			mark = faint.Render(tint(it.FeedColor, "·")) + " "
		case it.Read:
			mark = "  "
		}
		return widget.Line(mark+it.Title, listDate(it.Published), w)
	}
	l.OnMove = func(*tui.Ctx, rss.Item) tea.Cmd { return tea.Batch(l.preview(), l.markHovered()) }
	l.OnEnter = func(ctx *tui.Ctx, _ rss.Item) tea.Cmd { return l.open(ctx) }
	return l
}

func (l *ItemList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case itemsMsg:
		if l.loaded && m.src.same(l.src) {
			l.src = m.src
			l.SetItems(m.items, sameItem)
			return nil
		}
		l.src, l.loaded = m.src, true
		l.SetItems(m.items, nil)
		return l.preview()
	case tui.FocusMsg:
		return l.markHovered()
	case pageMsg:
		for i := range l.Items {
			if l.Items[i].ID == m.item && m.err == nil {
				l.Items[i].Page = m.page
			}
		}
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "esc", "h", "left":
			ctx.Stop()
			ctx.Focus("feeds")
			return nil
		case "l", "right":
			ctx.Stop()
			return l.open(ctx)
		}
	}
	return l.List.Update(ctx, msg)
}

// Render puts the selected feed's last fetch error above its items, so the
// "!" in the feeds pane has an explanation one step away.
func (l *ItemList) Render(ctx *tui.Ctx, w, h int) string {
	f := l.src.feed
	if !l.src.isFeed || f.Error == "" {
		return l.List.Render(ctx, w, h)
	}
	detail := "Failed once"
	if f.Fails > 1 {
		detail = fmt.Sprintf("Failed %d× in a row", f.Fails)
	}
	if !f.NextFetch.IsZero() {
		detail += " · next try " + f.NextFetch.Format("15:04")
	}
	box := widget.Notice{Level: widget.Error, Text: f.Error, Detail: detail}.View(w, 4)
	rest := h - lipgloss.Height(box)
	if rest <= 0 {
		return box
	}
	return box + "\n" + l.List.Render(ctx, w, rest)
}

func (l *ItemList) preview() tea.Cmd {
	it, ok := l.Selected()
	if !ok {
		return tui.Send("article", previewMsg{})
	}
	return tui.Send("article", previewMsg{&it})
}

func (l *ItemList) open(ctx *tui.Ctx) tea.Cmd {
	if len(l.Items) > 0 {
		ctx.Focus("article")
	}
	return nil
}

// markHovered marks the item under the cursor read. It runs only while this
// pane has focus: a cursor resting here while browsing feeds is not reading.
func (l *ItemList) markHovered() tea.Cmd {
	if len(l.Items) == 0 {
		return nil
	}
	it := &l.Items[l.Index()]
	if it.Read {
		return nil
	}
	it.Read = true
	return l.b.markRead(it.ID)
}

// Article shows the selected item: its page if one was loaded before, else the
// feed's summary. Enter in this pane loads the page; the summary stays if that
// fails.
type Article struct {
	widget.Viewport
	b       *backend
	item    *rss.Item
	open    bool
	loading bool
	pageErr error
}

func (a *Article) Title() string {
	switch {
	case a.item == nil:
		return ""
	case a.loading:
		return "Loading page…"
	case a.open && a.item.Page != "":
		return "Page"
	}
	return "Summary"
}

func (a *Article) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case previewMsg:
		a.item, a.loading, a.pageErr = m.item, false, nil
		a.open = m.item != nil && m.item.Page != ""
		a.refresh()
	case pageMsg:
		if a.item == nil || a.item.ID != m.item || !a.open {
			return nil
		}
		a.loading, a.pageErr = false, m.err
		if m.err == nil {
			a.item.Page = m.page
		}
		a.refresh()
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "enter":
			ctx.Stop()
			if a.item == nil || a.open {
				return nil
			}
			a.open = true
			var cmd tea.Cmd
			if a.item.Page == "" && a.item.Link != "" {
				a.loading = true
				cmd = tea.Batch(a.b.loadPage(*a.item), busy)
			}
			a.refresh()
			return cmd
		case "esc", "h", "left":
			ctx.Stop()
			ctx.Focus("items")
			return nil
		}
	}
	return a.Viewport.Update(ctx, msg)
}

func (a *Article) refresh() {
	it := a.item
	if it == nil {
		a.SetContent("")
		return
	}
	head := bold.Render(it.Title) + "\n" +
		tint(it.FeedColor, it.FeedTitle) + faint.Render(" · "+it.Published.Format("02.01.2006 15:04")) + "\n" +
		faint.Render(it.Link)
	var body string
	switch {
	case a.open && it.Page != "":
		body = rss.Text(it.Page)
	case a.loading:
		body = faint.Render("Loading page…") + "\n\n"
	case a.pageErr != nil:
		body = faint.Render("Page not loaded ("+a.pageErr.Error()+").") + "\n\n"
	case !a.open && it.Link != "":
		body = faint.Render("enter to read") + "\n\n"
	}
	if !a.open || it.Page == "" {
		body += rss.Text(it.Content)
	}
	a.SetContent(head + "\n\n" + body)
}

func tree(b *backend) *tui.Node {
	shell := &Shell{b: b, lastPane: "feeds", popup: widget.NewPopupMenu("context")}
	pane := tui.With(func(s *tui.Style) { s.Border = true; s.Padding = tui.Edges{Left: 1, Right: 1} })
	shell.panes = [3]*tui.Node{
		tui.El(newFeedList(b), tui.ID("feeds"), tui.Title("Feeds"), pane),
		tui.El(newItemList(b), tui.ID("items"), tui.Title("Items"), pane),
		tui.El(&Article{b: b}, tui.ID("article"), tui.Title("Article"), pane),
	}
	shell.menu = tui.El(shell.newMenu(), tui.ID("menu"), tui.Title("Commands"), tui.With(func(s *tui.Style) {
		s.Float, s.Display, s.Border = true, tui.DisplayNone, true
		s.Padding = tui.Edges{Left: 1, Right: 1}
	}))
	return tui.El(shell, tui.Kids(
		tui.El(&tui.Box{}, tui.With(func(s *tui.Style) { s.Direction = tui.Row; s.Grow = 1 }), tui.Kids(shell.panes[:]...)),
		tui.El(newStatus(shell), tui.ID("status"), tui.With(func(s *tui.Style) { s.Padding = tui.Edges{Left: 1, Right: 1} })),
		shell.menu, shell.popup.Node(),
	))
}

// defaultDB is rss.db in the user's config folder (%AppData%\tui on Windows,
// ~/Library/Application Support/tui on macOS, ~/.config/tui on Linux), beside
// gitt's workspaces.
func defaultDB() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "rss.db"
	}
	return filepath.Join(dir, "tui", "rss.db")
}

func main() {
	db := flag.String("db", defaultDB(), "database file")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: rss [-db file] [add URL... | import FILE | export [FILE]]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := os.MkdirAll(filepath.Dir(*db), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	st, err := rss.Open(*db)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer st.Close()
	b := &backend{st, rss.NewFetcher(st)}

	switch args := flag.Args(); {
	case len(args) == 0:
		_, err = tea.NewProgram(tui.New(tree(b))).Run()
	case args[0] == "add" && len(args) > 1:
		err = add(b, args[1:])
	case args[0] == "import" && len(args) == 2:
		var n int
		if n, err = importOPML(st, args[1]); err == nil {
			fmt.Printf("imported %d feeds\n", n)
		}
	case args[0] == "export" && len(args) == 2:
		var n int
		if n, err = exportOPML(st, args[1]); err == nil {
			fmt.Fprintf(os.Stderr, "exported %d feeds\n", n)
		}
	case args[0] == "export" && len(args) == 1:
		var fs []rss.Feed
		if fs, err = st.Feeds(); err == nil {
			err = rss.WriteOPML(os.Stdout, fs)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func add(b *backend, raws []string) error {
	ctx := context.Background()
	failed := false
	for _, raw := range raws {
		u, err := b.fe.Discover(ctx, raw, "")
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", raw, err)
			failed = true
			continue
		}
		if _, err := b.st.AddFeed(u); err != nil {
			return err
		}
		fmt.Println("added", u)
	}
	if failed {
		return fmt.Errorf("some feeds were not added")
	}
	return nil
}
