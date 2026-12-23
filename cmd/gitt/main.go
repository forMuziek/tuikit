// Command gitt is a multi-repo git client: workspaces of repositories, their
// status, branches, changes and history, fetched together.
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
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/repo"
	"tui/widget"
)

var (
	faint    = lipgloss.NewStyle().Faint(true)
	bold     = lipgloss.NewStyle().Bold(true)
	errStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
)

type (
	entriesMsg struct{ entries []repo.Entry }
	// nestedMsg carries nested repositories found during a scan to the
	// checklist; done receives the ones the user ticked.
	nestedMsg struct {
		found []string
		done  func(ctx *tui.Ctx, picked []string) tea.Cmd
	}
	initMsg struct {
		path string
		err  error
	}
	statusMsg struct {
		path string
		st   repo.Status
		err  error
	}
	fetchedMsg struct {
		path string
		err  error
	}
	branchesMsg struct {
		path string
		b    repo.Branches
		err  error
	}
	cherryUpdate struct {
		ref            string
		missing, extra int
		picked         int
	}
	cherryBatchMsg struct {
		path    string
		main    string
		gen     int
		updates []cherryUpdate
		rest    []repo.Branch
		ctx     context.Context
	}
	repoLogMsg struct {
		path, up string // up: the upstream it was read against
		unpushed int
		l        repoLog
	}
	logMsg struct {
		path, ref      string
		missing, extra []repo.Commit
		hist           []repo.LogEntry
		err            error
	}
	changesMsg struct {
		path string
		cs   []repo.Change
		err  error
	}
	diffMsg struct {
		path, key, text string
		err             error
	}
	stagedMsg struct {
		path, note string
		err        error
	}
	committedMsg struct {
		path, msg, out string
		amend          bool
		err            error
	}
	mergedMsg struct {
		found         []string // path, tab, branch
		repos, failed int
	}
	cleanedMsg struct{ deleted, repos, failed int }
	opMsg      struct {
		path, done, out string
		err             error
		warn            bool
		showChanges     bool
	}
	historyMsg struct {
		path, ref string
		es        []repo.LogEntry
		err       error
	}
	shownMsg struct {
		path, hash string
		s          repo.Shown
		err        error
	}
	// unlockedMsg: the held command ran on the terminal; then is what its
	// result means to the shell.
	unlockedMsg struct {
		err  error
		then tea.Msg
	}
	tickMsg struct{}
	spinMsg struct{}
)

// logLimit caps each commit list in the details; the count says how many
// there are in all.
const logLimit = 100

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// gitJobs bounds how many git processes run at once: a workspace of fifty
// repositories would otherwise start a hundred and fifty on every refresh.
const gitJobs = 8

// Shell is the root: the open workspace, the keys that act on it, and the
// popups (workspace picker, nested-repo checklist, menu).
type Shell struct {
	cfgPath string
	cfg     repo.Config
	cwd     string
	ws      repo.Workspace
	opened  bool
	start   tea.Cmd // what setup chose to open; nil shows the picker

	stat        map[string]repo.Status
	statErr     map[string]error
	fetching    map[string]bool
	fetchErr    map[string]error
	baseEntries []repo.Entry
	worktrees   map[string][]repo.Worktree
	wtFilter    string
	wtHidden    bool
	// tried is when a fetch was last started, so a failing one waits a full
	// autofetch interval like a good one.
	tried     map[string]time.Time
	fetchN    int
	fetchDone int
	fetchFail int
	// fetchAsked: a fetch the user started is in the batch, so its end is
	// reported; autofetch alone only reports failures.
	fetchAsked bool
	// Fetches start from waiting. Until one has got through without ssh or
	// git asking anything (probed), they go one at a time (probe), so a
	// locked key asks once rather than once per repository. A question
	// holds every fetch (held) until the user answers it on the terminal
	// or skips it; heldThen is what the held command's result becomes.
	waiting  []string
	probe    string
	probed   bool
	held     *repo.PromptError
	heldThen func(error) tea.Msg
	// unlocked: the held command was answered and no fetch has got through
	// since; a question now means the answer is not kept (no ssh-agent).
	unlocked bool
	frame    int
	jobs     chan struct{}

	// moving is move mode: arrows move the selected directory in a listed
	// workspace; before is the order to put back on esc.
	moving bool
	before []string

	list    *EntryList
	details *widget.Viewport
	// editing is the file open in the editor, in the details pane; nil when none.
	editing  *Editing
	bar      *widget.StatusBar
	branches *BranchList
	changes  *ChangeList
	history  *HistoryList
	files    *FileTree
	hPath    string
	hRef     string // what the history shows: HEAD or a branch
	hErr     error
	shown    repo.Shown
	shownErr error
	// mid is the view in the middle pane: "changes" or "branches".
	mid        string
	chPath     string
	chErr      error
	diff       string
	loadedDiff string
	// diffMode is the form diffs take (diffWhole, diffHunks, diffUnified),
	// cycled by v; expanded is how far e opened each gap in the hunks form.
	diffMode int
	expanded map[int]int
	// marks and gaps are the details lines where changes start and where
	// gaps sit, from the last render.
	marks, gaps []int
	diffErr     error
	// keepRow, when not -1, is the changes row the cursor stays on after the
	// next reload: staging moves a file to another group, and the next file
	// should come under the cursor.
	keepRow int
	// keepScroll: the next diff answer replaces the details in place, the
	// file having just been changed from them (a conflict resolved).
	keepScroll bool
	// repoLogs are the commits a repository's details list, by path: kept
	// while re-read, so the details do not flicker.
	repoLogs map[string]repoLog

	commit    *CommitBox
	commitBox *tui.Node
	shells    *ShellPane
	// The stashes view: its list, the repository it is of, and the diff of
	// the selected stash (by hash).
	stashes          *StashList
	stPath, stDiff   string
	stHash           string
	stErr, stDiffErr error
	shellBox         *tui.Node
	drafts           map[string]string
	panes            [7]*tui.Node
	// lastList is the list pane focused last, entries, changes or branches: it decides
	// what the details pane shows and where esc in details goes back to.
	lastList string
	// lastPane is the pane focused last, details included: the palette and
	// status line prompts give focus back to it.
	lastPane string

	br        repo.Branches
	brPath    string
	brErr     error
	brCache   map[string]repo.Branches
	brDirty   map[string]bool
	brRefined map[string]bool
	brGen     int
	brCancel  context.CancelFunc
	missing   []repo.Commit
	extra     []repo.Commit
	brHist    []repo.LogEntry
	// brWidths are the branch rows' column widths, from the widest values.
	brWidths [4]int
	logRef   string
	logErr   error

	picker    *widget.Menu
	popup     *widget.PopupMenu
	pickerBox *tui.Node
	check     *widget.Checklist[string]
	checkBox  *tui.Node
	menu      *widget.Menu
	menuBox   *tui.Node
	dirs      *widget.DirPicker
	dirsBox   *tui.Node
}

func (s *Shell) Render(*tui.Ctx, int, int) string { return "" }

// Arrange uses the RSS reader's proportions: from 120 columns repositories
// (30), middle pane (40%) and details; from 80 the last focused list (40%)
// beside the details, which belong to it; under 80 the focused pane alone.
func (s *Shell) Arrange(ctx *tui.Ctx, w, _ int) {
	focused := ctx.FocusedID()
	entries, mid, det := s.panes[0], s.midPane(), s.panes[6]
	set := func(n *tui.Node, width tui.Size, grow int) { n.Style.Width, n.Style.Grow = width, grow }
	fill, hide := tui.Size{}, tui.C(0)
	list := entries
	if s.lastList != "entries" {
		list = mid
	}
	switch {
	case w >= 120:
		set(entries, tui.C(30), 0)
		set(mid, tui.Pct(40), 0)
		set(det, fill, 1)
	case w >= 80:
		other := mid
		if list == mid {
			other = entries
		}
		set(list, tui.Pct(40), 0)
		set(other, hide, 0)
		set(det, fill, 1)
	default:
		for _, n := range s.panes {
			set(n, hide, 0)
		}
		switch focused {
		case "details":
			set(det, fill, 1)
		default:
			set(list, fill, 1)
		}
	}
}

func (s *Shell) open(ws repo.Workspace) tea.Cmd {
	s.ws, s.opened = ws, true
	return s.rescan()
}

func (s *Shell) rescan() tea.Cmd {
	ws := s.ws
	return func() tea.Msg { return entriesMsg{ws.Entries()} }
}

// save writes the workspace to the config when it is a saved one; browsing
// changes nothing on disk.
func (s *Shell) save() error {
	if !s.ws.Saved() {
		return nil
	}
	s.cfg.Put(s.ws)
	return s.cfg.Save(s.cfgPath)
}

// changed saves, reports and rescans after an edit to the workspace.
func (s *Shell) changed(note string) tea.Cmd {
	if err := s.save(); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	return tea.Batch(s.bar.Say(note), s.rescan())
}

func (s *Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if cmd, ok := s.stashMsg(msg); ok {
		return cmd
	}
	switch m := msg.(type) {
	case tui.ContextMenu:
		return s.popup.Open(ctx, m)
	case tea.KeyPressMsg:
		if cmd, ok := s.act(ctx, m.String()); ok {
			ctx.Stop()
			return cmd
		}
	case startMsg:
		s.showPicker(ctx)
	case entriesMsg:
		s.baseEntries = m.entries
		s.rebuildEntries()
		s.dirtyAllBranches()
		cmds := []tea.Cmd{s.refresh(), s.refreshWorktrees(), s.loadChanges()}
		if s.mid == "branches" {
			cmds = append(cmds, s.loadBranches(false))
		}
		return tea.Batch(cmds...)
	case worktreesMsg:
		return s.handleWorktrees(m)
	case statusMsg:
		prev, had := s.stat[m.path]
		if m.err != nil {
			s.statErr[m.path] = m.err
		} else {
			delete(s.statErr, m.path)
			s.stat[m.path] = m.st
		}
		s.showDetails()
		var cmds []tea.Cmd
		if m.err == nil && had && (prev.Branch != m.st.Branch || prev.Upstream != m.st.Upstream ||
			prev.Ahead != m.st.Ahead || prev.Behind != m.st.Behind || prev.Unpushed != m.st.Unpushed ||
			!prev.Fetched.Equal(m.st.Fetched)) {
			s.dirtyBranch(m.path)
		}
		if e, ok := s.list.Selected(); ok && e.Path == m.path {
			cmds = append(cmds, s.loadChanges(), s.loadRepoLog(m.path))
			switch s.mid {
			case "branches":
				if s.brDirty[m.path] {
					cmds = append(cmds, s.loadBranches(true))
				}
			case "history":
				cmds = append(cmds, s.loadHistory())
			case "files":
				s.files.Rebuild()
			case "stashes":
				cmds = append(cmds, s.loadStashes())
			}
		}
		if s.due(m.path) {
			cmds = append(cmds, s.fetch(m.path))
		}
		return tea.Batch(cmds...)
	case fetchedMsg:
		if m.path == s.probe {
			s.probe = ""
		}
		if pe := (*repo.PromptError)(nil); errors.As(m.err, &pe) {
			if s.held != nil {
				s.waiting = append(s.waiting, m.path)
				return nil
			}
			path := m.path
			return s.hold(ctx, pe, func(err error) tea.Msg { return fetchedMsg{path, err} })
		}
		if m.err == nil && !s.probed {
			s.probed, s.unlocked = true, false
		}
		delete(s.fetching, m.path)
		s.fetchDone++
		s.fetchErr[m.path] = m.err
		if m.err != nil {
			s.fetchFail++
		}
		var note tea.Cmd
		if len(s.fetching) == 0 {
			switch {
			case s.fetchFail > 0:
				note = s.bar.Say(fmt.Sprintf("Fetch failed in %d of %d; the details pane says why", s.fetchFail, s.fetchN))
			case s.fetchAsked && s.fetchN == 1:
				note = s.bar.Say("Fetched " + s.label(repo.Entry{Path: m.path}))
			case s.fetchAsked:
				note = s.bar.Say(fmt.Sprintf("Fetched %d repos", s.fetchN))
			}
			s.fetchN, s.fetchDone, s.fetchFail, s.fetchAsked = 0, 0, 0, false
		}
		s.showDetails()
		s.dirtyBranch(m.path)
		var reload tea.Cmd
		if s.mid == "branches" {
			if e, ok := s.list.Selected(); ok && e.Path == m.path {
				reload = s.loadBranches(true)
			}
		}
		cmds := []tea.Cmd{note, s.status(m.path), s.loadWorktrees(m.path), reload, s.release()}
		for _, wt := range s.worktrees[m.path] {
			if !wt.Prunable {
				cmds = append(cmds, s.status(wt.Path))
			}
		}
		return tea.Batch(cmds...)
	case unlockedMsg:
		s.held, s.heldThen, s.probed = nil, nil, false
		s.unlocked = m.err == nil
		var note tea.Cmd
		if m.err != nil {
			note = s.bar.Say("git failed on the terminal: " + m.err.Error())
		}
		return tea.Batch(note, func() tea.Msg { return m.then }, s.release())
	case branchesMsg:
		if m.err == nil {
			s.brCache[m.path] = m.b
			delete(s.brDirty, m.path)
			delete(s.brRefined, m.path)
		}
		if e, ok := s.list.Selected(); !ok || e.Path != m.path {
			return nil
		}
		s.applyBranches(m.path, m.b, m.err)
		if m.err != nil {
			return s.loadLog()
		}
		return tea.Batch(s.loadLog(), s.startCherry(m.path, m.b))
	case cherryBatchMsg:
		if m.gen != s.brGen || m.path != s.brPath {
			return nil
		}
		if len(m.updates) > 0 {
			byRef := map[string]cherryUpdate{}
			for _, u := range m.updates {
				byRef[u.ref] = u
			}
			selRef := ""
			if x, ok := s.branches.Selected(); ok {
				selRef = x.Ref
			}
			selChanged := false
			for i := range s.br.List {
				if u, ok := byRef[s.br.List[i].Ref]; ok {
					s.br.List[i].Missing = u.missing
					s.br.List[i].Extra = u.extra
					s.br.List[i].Picked = u.picked
					if s.br.List[i].Ref == selRef {
						selChanged = true
					}
				}
			}
			s.brCache[m.path] = s.br
			s.setBranchList(s.br.List)
			if selChanged {
				s.showDetails()
			}
		}
		if len(m.rest) == 0 {
			s.brRefined[m.path] = true
			return nil
		}
		return s.cherryStep(m.path, m.main, m.gen, m.rest, m.ctx)
	case repoLogMsg:
		if st, ok := s.stat[m.path]; ok && (st.Upstream != m.up || (st.Upstream == "" && st.Unpushed != m.unpushed)) {
			return s.loadRepoLog(m.path)
		}
		s.repoLogs[m.path] = m.l
		if e, ok := s.list.Selected(); ok && e.Path == m.path {
			s.showDetails()
		}
	case logMsg:
		if x, ok := s.branches.Selected(); !ok || m.path != s.brPath || m.ref != x.Ref {
			return nil
		}
		s.missing, s.extra, s.brHist, s.logRef, s.logErr = m.missing, m.extra, m.hist, m.ref, m.err
		s.showDetails()
	case changesMsg:
		if e, ok := s.list.Selected(); !ok || e.Path != m.path {
			return nil
		}
		s.chPath, s.chErr = m.path, m.err
		if s.keepRow >= 0 {
			s.changes.SetItems(changeRows(m.cs), nil)
			s.changes.Select(s.keepRow)
			s.keepRow = -1
		} else {
			s.changes.SetItems(changeRows(m.cs), func(a, b changeRow) bool { return a.header == "" && b.header == "" && a.c == b.c })
		}
		return s.loadDiff()
	case ignoredMsg:
		if m.root == s.files.Root {
			s.files.ignored = m.ignored
			s.showDetails()
		}
	case fileMsg:
		if n, ok := s.files.Selected(); ok && n.Path == m.path {
			if m.path != s.files.shown.path {
				s.expanded = map[int]int{}
			}
			s.files.shown = m
			s.showDetails()
		}
	case historyMsg:
		if e, ok := s.list.Selected(); !ok || e.Path != m.path || m.ref != s.hRef {
			return nil
		}
		s.hPath, s.hErr = m.path, m.err
		s.history.SetItems(m.es, func(a, b repo.LogEntry) bool { return a.Hash == b.Hash })
		return s.loadShown()
	case shownMsg:
		if c, ok := s.history.Selected(); !ok || m.path != s.hPath || !strings.HasPrefix(m.s.Hash, c.Hash) {
			return nil
		}
		s.shown, s.shownErr = m.s, m.err
		s.showDetails()
	case mergedMsg:
		if len(m.found) == 0 {
			note := "No merged branches to clean"
			if m.failed > 0 {
				note += fmt.Sprintf("; %d repos could not be read", m.failed)
			}
			return s.bar.Say(note)
		}
		single := m.repos == 1
		s.checkBox.Title = "Delete merged branches?"
		s.check.Label = func(it string) string {
			path, branch, _ := strings.Cut(it, "\t")
			if single {
				return branch
			}
			return s.label(repo.Entry{Path: path}) + ": " + branch
		}
		s.check.Reset(m.found, true)
		s.check.OnDone = func(ctx *tui.Ctx, picked []string) tea.Cmd {
			s.checkBox.Style.Display = tui.DisplayNone
			ctx.Focus(s.lastPane)
			if len(picked) == 0 {
				return s.bar.Say("Nothing deleted")
			}
			return tea.Batch(s.bar.Say("Deleting…"), s.job(func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				var c cleanedMsg
				repos := map[string]bool{}
				for _, it := range picked {
					path, branch, _ := strings.Cut(it, "\t")
					if _, err := repo.DeleteBranch(ctx, path, branch); err != nil {
						c.failed++
						continue
					}
					c.deleted++
					repos[path] = true
				}
				c.repos = len(repos)
				return c
			}))
		}
		s.checkBox.Style.Display = tui.DisplayFlex
		ctx.Focus("nested")
		return s.bar.Say(fmt.Sprintf("%d merged %s · space unticks, enter deletes the ticked, esc none",
			len(m.found), plural(len(m.found), "branch", "branches")))
	case cleanedMsg:
		note := fmt.Sprintf("Deleted %d merged %s in %d %s", m.deleted, plural(m.deleted, "branch", "branches"), m.repos, plural(m.repos, "repo", "repos"))
		if m.failed > 0 {
			note += fmt.Sprintf("; %d failed", m.failed)
		}
		s.dirtyAllBranches()
		cmds := []tea.Cmd{s.bar.Say(note), s.refresh()}
		if s.mid == "branches" {
			cmds = append(cmds, s.loadBranches(true))
		}
		return tea.Batch(cmds...)
	case resolvedMsg:
		return s.resolved(m)
	case opMsg:
		if pe := (*repo.PromptError)(nil); errors.As(m.err, &pe) && s.held == nil {
			op := m
			return s.hold(ctx, pe, func(err error) tea.Msg {
				op.err = err
				return op
			})
		}
		note := m.done
		isErr := m.err != nil || m.warn
		if m.err != nil {
			first, _, _ := strings.Cut(m.err.Error(), "\n")
			note = "Failed: " + first
		}
		if m.showChanges {
			if e, ok := s.list.Selected(); ok && e.Path == m.path {
				s.setMid("changes")
			}
		}
		s.dirtyBranch(m.path)
		parent := s.worktreeParent(m.path)
		say := s.bar.Say(note)
		if isErr {
			say = s.sayErr(note)
		}
		cmds := []tea.Cmd{say, s.status(m.path), s.loadWorktrees(parent)}
		if parent != m.path {
			cmds = append(cmds, s.status(parent))
		}
		if s.mid == "branches" {
			if e, ok := s.list.Selected(); ok && e.Path == m.path {
				cmds = append(cmds, s.loadBranches(true))
			}
		}
		if s.mid == "stashes" {
			cmds = append(cmds, s.loadStashes())
		}
		return tea.Batch(cmds...)
	case stagedMsg:
		if m.err != nil {
			s.keepRow = -1
			return tea.Batch(s.bar.Say(m.err.Error()), s.status(m.path))
		}
		if m.note != "" {
			return tea.Batch(s.bar.Say(m.note), s.status(m.path))
		}
		return s.status(m.path)
	case committedMsg:
		if m.err != nil {
			s.commit.err = m.err.Error()
			s.openCommit(ctx, m.path, m.msg, -1, m.amend)
			return nil
		}
		delete(s.drafts, m.path)
		s.dirtyBranch(m.path)
		first, _, _ := strings.Cut(m.out, "\n")
		cmds := []tea.Cmd{s.bar.Say(first), s.status(m.path)}
		if s.mid == "branches" {
			if e, ok := s.list.Selected(); ok && e.Path == m.path {
				cmds = append(cmds, s.loadBranches(true))
			}
		}
		return tea.Batch(cmds...)
	case diffMsg:
		if r, ok := s.changes.Selected(); !ok || m.path != s.chPath || m.key != s.diffKey(r.c) {
			return nil
		}
		if m.key != s.loadedDiff {
			s.expanded = map[int]int{}
		}
		s.diff, s.loadedDiff, s.diffErr = m.text, m.key, m.err
		if s.keepScroll {
			s.keepScroll = false
			s.details.Replace(s.detailsText())
			s.details.SetMarks(s.marks)
			return nil
		}
		s.showDetails()
	case tickMsg:
		return tea.Batch(s.refresh(), tick())
	case spinMsg:
		s.frame++
		if len(s.fetching) > 0 {
			return spin()
		}
	case tea.FocusMsg:
		return s.refresh()
	case nestedMsg:
		if len(m.found) == 0 {
			return m.done(ctx, nil)
		}
		s.checkBox.Title = "Include nested repositories?"
		s.check.Label = func(p string) string { return s.label(repo.Entry{Path: p, Nested: true}) }
		s.check.Reset(m.found, false)
		s.check.OnDone = func(ctx *tui.Ctx, picked []string) tea.Cmd {
			s.checkBox.Style.Display = tui.DisplayNone
			ctx.Focus("entries")
			return m.done(ctx, picked)
		}
		s.checkBox.Style.Display = tui.DisplayFlex
		ctx.Focus("nested")
		return s.bar.Say(fmt.Sprintf("Found %d nested · space ticks, enter confirms, esc includes none", len(m.found)))
	case initMsg:
		if m.err != nil {
			return s.bar.Say("git init failed: " + m.err.Error())
		}
		return tea.Batch(s.bar.Say("Initialised "+filepath.Base(m.path)), s.rescan())
	}
	return nil
}

// act runs one of the workspace keys, from the keyboard or the menu, and says
// whether key was one.
func (s *Shell) act(ctx *tui.Ctx, key string) (tea.Cmd, bool) {
	e, have := s.list.Selected()
	switch key {
	case "q":
		if e := s.editing; e != nil && e.ed.Modified() {
			s.bar.Confirm(ctx, "Unsaved changes to "+e.rel+". Quit and lose them?", func(*tui.Ctx) tea.Cmd { return tea.Quit })
			return nil, true
		}
		return tea.Quit, true
	case "o":
		return s.openEditor(ctx), true
	case "ctrl+p", "?":
		s.menu.SetGroups(ctx.Commands())
		s.menuBox.Title = "Commands"
		s.menuBox.Style.Display = tui.DisplayFlex
		ctx.Focus("menu")
	case "w":
		s.showPicker(ctx)
	case "r":
		// The full refresh, as r is in the RSS reader: folders, statuses
		// (which come with the rescan) and a fetch of every repo with a
		// remote.
		var paths []string
		for _, e := range s.list.Items {
			if st, ok := s.stat[e.Path]; e.Kind == repo.Repo && !e.Excluded && !e.Worktree && (!ok || len(st.Remotes) > 0) {
				paths = append(paths, e.Path)
			}
		}
		if len(paths) == 0 {
			return tea.Batch(s.rescan(), s.bar.Say("Rescanned; no repository here has a remote to fetch")), true
		}
		s.fetchAsked = true
		return tea.Batch(s.rescan(), s.fetch(paths...), s.askHeld(ctx)), true
	case "f":
		if !have || e.Kind != repo.Repo {
			return s.bar.Say("Only a repository can be fetched"), true
		}
		if st, ok := s.stat[e.Path]; ok && len(st.Remotes) == 0 {
			return s.bar.Say(s.label(e) + " has no remote"), true
		}
		s.fetchAsked = true
		return tea.Batch(s.fetch(e.Path), s.askHeld(ctx)), true
	case "M":
		switch {
		case s.ws.DirectoryMode():
			return s.bar.Say("A directory workspace is sorted by name; order is for listed workspaces"), true
		case len(s.ws.Dirs) < 2:
			return s.bar.Say("Nothing to reorder"), true
		case !have || s.ws.Holder(e) == "":
			return nil, true
		}
		s.moving, s.before = true, slices.Clone(s.ws.Dirs)
		ctx.Focus("entries")
	case "c", "b":
		s.setMid(map[string]string{"c": "changes", "b": "branches"}[key])
		ctx.Focus(s.mid)
		if key == "b" {
			return s.loadBranches(false), true
		}
	case "L":
		return s.showHistory(ctx), true
	case "S":
		return s.showStashes(ctx), true
	case "forcepush":
		e, ok := s.list.Selected()
		if !ok || e.Kind != repo.Repo {
			return s.bar.Say("Select a repository first"), true
		}
		gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		main := repo.Mainline(gctx, e.Path)
		cancel()
		st := s.stat[e.Path]
		return s.forcePush(ctx, e.Path, s.label(e), st, main, slices.Contains(s.ws.Protected, st.Branch)), true
	case "F":
		if !have || e.Kind == repo.Missing {
			return s.bar.Say("Select a repository or folder first"), true
		}
		s.setMid("files")
		ctx.Focus("files")
		return s.files.reset(e.Path), true
	case "v":
		s.diffMode = (s.diffMode + 1) % diffModes
		s.expanded = map[int]int{}
		return tea.Batch(s.bar.Say("Diffs: "+diffModeNames[s.diffMode]), s.loadDiff(), s.files.loadFile()), true
	case "]", "[":
		d, where := 1, "below"
		if key == "[" {
			d, where = -1, "above"
		}
		if len(s.marks) == 0 {
			return s.bar.Say("No changes here to jump to"), true
		}
		i, ok := s.details.Jump(d)
		if !ok {
			return s.bar.Say("No more changes " + where), true
		}
		return s.bar.Say(fmt.Sprintf("Change %d of %d", i+1, len(s.marks))), true
	case "e":
		if len(s.gaps) == 0 {
			return s.bar.Say("Nothing hidden: e shows more of the unchanged lines in the changes-only form (v)"), true
		}
		top, k := s.details.Top(), len(s.gaps)-1
		for i, g := range s.gaps {
			if g >= top {
				k = i
				break
			}
		}
		s.expanded[k] += gapStep
		text := s.detailsText()
		s.details.Replace(text)
		s.details.SetMarks(s.marks)
	case "C":
		return s.startCommit(ctx, false), true
	case "+", "-":
		return s.stageKey(ctx, key), true
	case "discardall":
		return s.discard(ctx, true), true
	case shellKey:
		return s.toggleShell(ctx), true
	case "closeshell":
		e, ok := s.list.Selected()
		t := s.shells.terms[e.Path]
		if !ok || t == nil {
			return s.bar.Say("No shell in this repository"), true
		}
		t.Close()
		delete(s.shells.terms, e.Path)
		if ctx.FocusedID() == "shell" {
			ctx.Focus(s.lastPane)
		}
		return s.bar.Say("Closed the shell in " + s.label(e)), true
	case "hideshell":
		if ctx.FocusedID() == "shell" {
			ctx.Focus(s.lastPane)
		}
		s.shellBox.Style.Display = tui.DisplayNone
	case "1", "2", "3":
		return s.resolve(ctx, key), true
	case "p", "P", "z", "Z", "n", ">", "<", "addremote":
		return s.repoOp(ctx, key), true
	case "D":
		if !have || e.Kind != repo.Repo {
			return s.bar.Say("Select a repository first"), true
		}
		return s.cleanMerged([]string{e.Path}), true
	case "cleanall":
		var paths []string
		for _, e := range s.baseEntries {
			if e.Kind == repo.Repo && !e.Excluded {
				paths = append(paths, e.Path)
			}
		}
		return s.cleanMerged(paths), true
	case "amend":
		return s.startCommit(ctx, true), true
	case "E":
		cur := strings.Join(s.ws.Envs, ", ")
		s.bar.Ask(ctx, "Environment branches: ", strings.Join(repo.DefaultEnvs, ", "), cur, 0,
			func(_ *tui.Ctx, v string) tea.Cmd { return s.setEnvs(v) })
	case "A":
		cur := ""
		if s.ws.Autofetch > 0 {
			cur = shortDur(s.ws.Autofetch)
		}
		s.bar.Ask(ctx, "Autofetch every: ", "e.g. 15m or 1h; empty turns it off", cur, 0,
			func(_ *tui.Ctx, v string) tea.Cmd { return s.setAutofetch(v) })
	case "i":
		if !have || e.Kind != repo.Plain {
			return s.bar.Say("Only a plain directory can be initialised"), true
		}
		s.bar.Confirm(ctx, "Run git init in "+e.Path+"?", func(*tui.Ctx) tea.Cmd {
			return func() tea.Msg { return initMsg{e.Path, repo.Init(context.Background(), e.Path)} }
		})
	case "x":
		if have && e.Worktree {
			return s.bar.Say("Worktrees belong to their parent repository; d removes this worktree"), true
		}
		if !have || !s.ws.DirectoryMode() || e.Nested {
			return s.bar.Say("Exclude works on a directory's own entries; d removes nested ones"), true
		}
		if i := slices.Index(s.ws.Exclude, e.Path); i >= 0 {
			s.ws.Exclude = slices.Delete(s.ws.Exclude, i, i+1)
			return s.changed("Included " + s.label(e)), true
		}
		s.ws.Exclude = append(s.ws.Exclude, e.Path)
		return s.changed("Excluded " + s.label(e)), true
	case "d":
		switch {
		case !have:
			return nil, true
		case e.Worktree:
			return s.removeWorktree(ctx, e), true
		case e.Nested:
			s.bar.Confirm(ctx, "Stop including nested "+s.label(e)+"?", func(*tui.Ctx) tea.Cmd {
				s.ws.Nested = slices.DeleteFunc(s.ws.Nested, func(p string) bool { return p == e.Path })
				return s.changed("Removed " + s.label(e))
			})
		case s.ws.DirectoryMode():
			return s.bar.Say("A directory's entries are excluded with x, not removed"), true
		default:
			s.bar.Confirm(ctx, "Remove "+e.Path+" from "+s.ws.Name+"? (nothing is deleted on disk)", func(*tui.Ctx) tea.Cmd {
				s.ws.Dirs = slices.DeleteFunc(s.ws.Dirs, func(p string) bool { return p == e.Path })
				return s.changed("Removed " + s.label(e))
			})
		}
	case "a":
		if s.ws.DirectoryMode() {
			return s.bar.Say("A directory workspace takes in its own entries; a adds to a listed workspace"), true
		}
		from := s.cwd
		if n := len(s.ws.Dirs); n > 0 {
			from = filepath.Dir(s.ws.Dirs[n-1])
		}
		s.browse(ctx, "Add", from, repo.IsRepo, s.addDir)
	case "s":
		switch {
		case !s.ws.DirectoryMode():
			return s.bar.Say("Listed workspaces save as you change them"), true
		case s.ws.Saved():
			return s.bar.Say(s.ws.Name + " is already saved"), true
		}
		s.bar.Ask(ctx, "Save as workspace: ", "name", filepath.Base(s.ws.Root), 0,
			func(ctx *tui.Ctx, v string) tea.Cmd { return s.saveAs(v) })
	default:
		return nil, false
	}
	return nil, true
}

func (s *Shell) setProtected(v string) tea.Cmd {
	s.ws.Protected = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
	note := "Protected: " + strings.Join(s.ws.Protected, ", ") + ", and each repo's mainline"
	if len(s.ws.Protected) == 0 {
		note = "Protected: only each repo's mainline"
	}
	if !s.ws.Saved() {
		note += " (while browsing; s saves it with the workspace)"
	}
	if err := s.save(); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	return s.bar.Say(note)
}

func (s *Shell) setEnvs(v string) tea.Cmd {
	var envs []string
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		envs = append(envs, f)
	}
	s.ws.Envs = envs
	note := "Environment branches: " + strings.Join(envs, ", ")
	if len(envs) == 0 {
		note = "Environment branches back to the defaults"
	}
	if !s.ws.Saved() {
		note += " while browsing; s saves them with the workspace"
	}
	if err := s.save(); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	s.brCache, s.brDirty, s.brRefined = map[string]repo.Branches{}, map[string]bool{}, map[string]bool{}
	if s.mid == "branches" {
		return tea.Batch(s.bar.Say(note), s.loadBranches(true))
	}
	return s.bar.Say(note)
}

// cleanMerged looks for fully merged local branches in paths and offers them
// for deletion in the checklist, all ticked.
func (s *Shell) cleanMerged(paths []string) tea.Cmd {
	envs, keep := s.ws.Envs, s.ws.Protected
	return tea.Batch(s.bar.Say("Looking for merged branches…"), s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		m := mergedMsg{repos: len(paths)}
		for _, p := range paths {
			names, err := repo.MergedBranches(ctx, p, envs, keep)
			if err != nil {
				m.failed++
			}
			for _, n := range names {
				m.found = append(m.found, p+"\t"+n)
			}
		}
		return m
	}))
}

func (s *Shell) sayErr(text string) tea.Cmd {
	return s.bar.Say(errStyle.Render(text))
}

// op runs a git command on a repository in the background, says doing at
// once and done (or the error) when it ends, then re-reads the repository.
func (s *Shell) op(path, doing, done string, f func(context.Context) (string, error)) tea.Cmd {
	return tea.Batch(s.bar.Say(doing), s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		out, err := f(ctx)
		return opMsg{path: path, done: done, out: out, err: err}
	}))
}

// stashOpRun runs a stash apply or pop; a conflict leaves the stash in place
// and switches the middle pane to changes with a bold red warning.
func (s *Shell) stashOpRun(path, doing, done, kind string, f func(context.Context) (string, error)) tea.Cmd {
	return tea.Batch(s.bar.Say(doing), s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		out, err := f(ctx)
		if err != nil {
			if st, e := repo.ReadStatus(ctx, path); e == nil && st.Conflicts > 0 {
				note := fmt.Sprintf("Stash %s hit %d %s (stash kept): resolve in changes (c), 1 2 3 pick sides",
					kind, st.Conflicts, plural(st.Conflicts, "conflict", "conflicts"))
				return opMsg{path: path, done: note, out: out, warn: true, showChanges: true}
			}
		}
		return opMsg{path: path, done: done, out: out, err: err}
	}))
}

// repoOp runs the repository keys: p pull, P push, z stash, Z pop the
// stash, n new branch, > go on with a stopped merge or rebase, < abort it.
func (s *Shell) repoOp(ctx *tui.Ctx, key string) tea.Cmd {
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		return s.bar.Say("Select a repository first")
	}
	path, name, st := e.Path, s.label(e), s.stat[e.Path]
	switch key {
	case "p":
		return s.op(path, "Pulling "+name+"…", "Pulled "+name, func(ctx context.Context) (string, error) { return repo.Pull(ctx, path) })
	case "P":
		if st.Branch == "" {
			return s.bar.Say("Detached HEAD: switch to a branch to push")
		}
		// No upstream, or one of another name (a branch made from
		// origin/main tracks it): push to the same name and make that the
		// upstream, as git's own push would refuse.
		remote := ""
		if upRemote, upBranch, _ := strings.Cut(st.Upstream, "/"); upBranch != st.Branch {
			if len(st.Remotes) == 0 {
				return s.bar.Say(name + " has no remote to push to: Add remote… in the palette (Ctrl+P)")
			}
			remote = st.Remotes[0].Name
			for _, r := range st.Remotes {
				if r.Name == "origin" || r.Name == upRemote {
					remote = r.Name
				}
			}
		}
		if remote == "" && st.Ahead > 0 && st.Behind > 0 {
			gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			main := repo.Mainline(gctx, path)
			cancel()
			return s.forcePush(ctx, path, name, st, main, slices.Contains(s.ws.Protected, st.Branch))
		}
		done := "Pushed " + st.Branch
		if remote != "" {
			done += " to " + remote + "/" + st.Branch + ", now its upstream"
		}
		branch := st.Branch
		push := func(*tui.Ctx) tea.Cmd {
			return s.op(path, "Pushing "+branch+"…", done, func(ctx context.Context) (string, error) { return repo.Push(ctx, path, remote, branch) })
		}
		// Servers should protect these; this catches the ones that do not.
		gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		main := repo.Mainline(gctx, path)
		cancel()
		switch {
		case branch == main:
			s.bar.Confirm(ctx, branch+" is the mainline of "+name+". Push to it anyway?", push)
			return nil
		case slices.Contains(s.ws.Protected, branch):
			s.bar.Confirm(ctx, branch+" is protected in this workspace. Push to it anyway?", push)
			return nil
		}
		return push(ctx)
	case "z":
		return s.op(path, "Stashing…", "Stashed every change in "+name, func(ctx context.Context) (string, error) { return repo.Stash(ctx, path) })
	case "Z":
		return s.stashOpRun(path, "Popping the stash…", "Popped the latest stash", "pop", func(ctx context.Context) (string, error) { return repo.StashPop(ctx, path) })
	case ">", "<":
		doing := st.Doing
		switch {
		case doing == "":
			return s.bar.Say("No merge or rebase is stopped in " + name)
		case key == ">" && st.Conflicts > 0:
			return s.bar.Say(fmt.Sprintf("%d %s left: resolve, then space in changes (c) marks each resolved",
				st.Conflicts, plural(st.Conflicts, "conflict", "conflicts")))
		case key == ">":
			return s.stoppable(path, "Going on with the "+doing+"…", func(string) string { return "Finished the " + doing + " in " + name },
				func(ctx context.Context) (string, error) { return repo.Continue(ctx, path, doing) })
		}
		s.bar.Confirm(ctx, "Abort the "+doing+"? "+branchName(st)+" goes back to before it; conflict resolutions are lost.", func(*tui.Ctx) tea.Cmd {
			return s.op(path, "Aborting the "+doing+"…", "Aborted the "+doing+"; "+name+" is as it was",
				func(ctx context.Context) (string, error) { return repo.Abort(ctx, path, doing) })
		})
	case "n":
		if st.Conflicts > 0 {
			s.setMid("changes")
			return s.sayErr(fmt.Sprintf("Cannot create a branch with %d %s: resolve in changes (c) first",
				st.Conflicts, plural(st.Conflicts, "conflict", "conflicts")))
		}
		from, shown := "HEAD", branchName(st)
		if x, ok := s.branches.Selected(); ok && s.lastList == "branches" && s.brPath == path {
			from, shown = x.Ref, x.Ref
		}
		s.bar.Ask(ctx, "New branch from "+shown+": ", "name", "", 0, func(_ *tui.Ctx, v string) tea.Cmd {
			if v == "" {
				return nil
			}
			return s.op(path, "Creating "+v+"…", "Created and switched to "+v,
				func(ctx context.Context) (string, error) { return repo.CreateBranch(ctx, path, v, from) })
		})
	case "addremote":
		cur := ""
		if len(st.Remotes) == 0 {
			cur = "origin"
		}
		s.bar.Ask(ctx, "Remote name: ", "name", cur, 0, func(ctx *tui.Ctx, rname string) tea.Cmd {
			if rname == "" {
				return nil
			}
			s.bar.Ask(ctx, "URL of "+rname+": ", "url", "", 0, func(_ *tui.Ctx, url string) tea.Cmd {
				if url == "" {
					return nil
				}
				return s.op(path, "Adding "+rname+"…", "Added "+rname+" to "+name+": f fetches it, P pushes to it",
					func(ctx context.Context) (string, error) { return repo.AddRemote(ctx, path, rname, url) })
			})
			return nil
		})
	}
	return nil
}

// stoppable runs a merge, rebase or the continuing of one. Stopping at
// conflicts is not a failure: it says so and what to do next. done makes the
// note from git's output.
func (s *Shell) stoppable(path, doing string, done func(out string) string, f func(context.Context) (string, error)) tea.Cmd {
	return tea.Batch(s.bar.Say(doing), s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		out, err := f(ctx)
		if err == nil {
			return opMsg{path: path, done: done(out), out: out}
		}
		if st, e := repo.ReadStatus(ctx, path); e == nil && st.Doing != "" {
			note := fmt.Sprintf("%s stopped at %d %s: c shows them, 1 2 3 pick sides, > goes on, < aborts",
				capital(doingText(st)), st.Conflicts, plural(st.Conflicts, "conflict", "conflicts"))
			return opMsg{path: path, done: note, out: out, warn: true}
		}
		return opMsg{path: path, out: out, err: err}
	}))
}

// mergeBranch merges the selected branch into the current one, or with
// rebase replays the current one on top of it, after asking. A branch with
// both a local and a remote copy is taken as the remote one (what was last
// fetched), unless the local one has commits not pushed.
func (s *Shell) mergeBranch(ctx *tui.Ctx, rebase bool) tea.Cmd {
	x, ok := s.branches.Selected()
	if !ok || s.brPath == "" {
		return nil
	}
	ref := x.Ref
	if x.Local && (!x.Remote || x.Ahead > 0) {
		ref = x.Name
	}
	if x.Current {
		return s.bar.Say(x.Name + " is checked out: select the branch to take from")
	}
	return s.mergeRef(ctx, s.brPath, ref, rebase)
}

// mergeRef merges ref into path's current branch, or rebases that onto ref,
// after asking.
func (s *Shell) mergeRef(ctx *tui.Ctx, path, ref string, rebase bool) tea.Cmd {
	st := s.stat[path]
	switch {
	case st.Doing != "":
		return s.bar.Say(capital(doingText(st)) + " is stopped here: > goes on with it, < aborts it")
	case st.Branch == "":
		return s.bar.Say("Detached HEAD: switch to a branch first")
	}
	cur := st.Branch
	if rebase {
		q := "Rebase " + cur + " onto " + ref + "?"
		if st.Upstream != "" {
			q += " Its commits get new hashes, so " + st.Upstream + " would then need a force push."
		}
		s.bar.Confirm(ctx, q, func(*tui.Ctx) tea.Cmd {
			return s.stoppable(path, "Rebasing "+cur+" onto "+ref+"…", func(out string) string {
				if strings.Contains(out, "is up to date") {
					return cur + " is already on top of " + ref
				}
				return "Rebased " + cur + " onto " + ref
			}, func(ctx context.Context) (string, error) { return repo.Rebase(ctx, path, ref) })
		})
		return nil
	}
	s.bar.Confirm(ctx, "Merge "+ref+" into "+cur+"?", func(*tui.Ctx) tea.Cmd {
		return s.stoppable(path, "Merging "+ref+" into "+cur+"…", func(out string) string {
			switch {
			case repo.IsUpToDate(out):
				return cur + " already has everything in " + ref
			case repo.IsFastForward(out):
				return "Fast-forwarded " + cur + " to " + ref
			}
			return "Merged " + ref + " into " + cur
		}, func(ctx context.Context) (string, error) { return repo.Merge(ctx, path, ref) })
	})
	return nil
}

// doingText says what git stopped in: "merging into main".
func doingText(st repo.Status) string {
	switch st.Doing {
	case repo.DoingMerge:
		return "merging into " + branchName(st)
	case repo.DoingRebase:
		if st.RebaseStep > 0 && st.RebaseTotal > 0 {
			return fmt.Sprintf("rebasing %s (%d/%d)", st.Rebasing, st.RebaseStep, st.RebaseTotal)
		}
		return "rebasing " + st.Rebasing
	case repo.DoingCherryPick:
		return "cherry-picking onto " + branchName(st)
	case repo.DoingRevert:
		return "reverting on " + branchName(st)
	}
	return ""
}

func capital(t string) string {
	if t == "" {
		return t
	}
	return strings.ToUpper(t[:1]) + t[1:]
}

// switchBranch checks out the selected branch.
func (s *Shell) switchBranch() tea.Cmd {
	x, ok := s.branches.Selected()
	switch {
	case !ok || s.brPath == "":
		return nil
	case x.Current:
		return s.bar.Say("Already on " + x.Name)
	}
	path := s.brPath
	return s.op(path, "Switching to "+x.Name+"…", "Switched to "+x.Name,
		func(ctx context.Context) (string, error) { return repo.Switch(ctx, path, x.Name) })
}

// deleteBranch deletes the selected local branch: merged into mainline at
// once, unmerged after a warning. The current branch, mainline and branches
// only on a remote are refused.
func (s *Shell) deleteBranch(ctx *tui.Ctx) tea.Cmd {
	x, ok := s.branches.Selected()
	if !ok || s.brPath == "" {
		return nil
	}
	path, remote, main := s.brPath, s.br.Remote, s.br.Main
	switch {
	case x.Ref == main || x.Local && remote+"/"+x.Name == main:
		return s.bar.Say(x.Name + " is the mainline; not deleted from here")
	case x.Current:
		return s.bar.Say(x.Name + " is checked out: switch to another branch first")
	case !x.Local:
		return s.bar.Say(remote + "/" + x.Name + " is only on the remote; gitt does not delete remote branches")
	}
	done := "Deleted " + x.Name
	if x.Remote {
		done += "; " + remote + "/" + x.Name + " is kept"
	}
	del := func(*tui.Ctx) tea.Cmd {
		return s.op(path, "Deleting "+x.Name+"…", done,
			func(ctx context.Context) (string, error) { return repo.DeleteBranch(ctx, path, x.Name) })
	}
	if main == "" {
		s.bar.Confirm(ctx, "No mainline to check "+x.Name+" against. Delete it anyway?", del)
		return nil
	}
	gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n, err := repo.Unmerged(gctx, path, x.Name, main)
	if err != nil {
		return s.bar.Say("Failed: " + err.Error())
	}
	if n == 0 {
		return del(ctx)
	}
	s.bar.Confirm(ctx, fmt.Sprintf("%s has %d %s not on %s. Delete anyway?", x.Name, n, plural(n, "commit", "commits"), main), del)
	return nil
}

// stageKey runs a staging key: space toggles the selected file in the changes
// pane; + stages all and - unstages all for the selected repository.
func (s *Shell) stageKey(ctx *tui.Ctx, key string) tea.Cmd {
	if key == "+" || key == "-" {
		e, ok := s.list.Selected()
		if !ok || e.Kind != repo.Repo {
			return s.bar.Say("Select a repository first")
		}
		path, name := e.Path, s.label(e)
		if s.chPath == path {
			s.keepRow = s.changes.Index()
		}
		f, note := repo.StageAll, "Staged all in "+name
		if key == "-" {
			f, note = repo.UnstageAll, "Unstaged all in "+name
		}
		return s.job(func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return stagedMsg{path, note, f(ctx, path)}
		})
	}
	path := s.chPath
	if path == "" {
		return nil
	}
	run := func(f func(context.Context) error) tea.Cmd {
		s.keepRow = s.changes.Index()
		return s.job(func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return stagedMsg{path, "", f(ctx)}
		})
	}
	r, ok := s.changes.Selected()
	if !ok || r.header != "" {
		return nil
	}
	c := r.c
	switch c.Kind {
	case repo.Staged:
		return run(func(ctx context.Context) error { return repo.Unstage(ctx, path, c) })
	case repo.Conflicted:
		s.bar.Confirm(ctx, "Mark "+c.Path+" resolved? (stages it as it is now)", func(*tui.Ctx) tea.Cmd {
			return run(func(ctx context.Context) error { return repo.Stage(ctx, path, c) })
		})
		return nil
	}
	return run(func(ctx context.Context) error { return repo.Stage(ctx, path, c) })
}

// discard throws away the selected change, or with all every change in the
// repository, after a y/n that says exactly what goes.
func (s *Shell) discard(ctx *tui.Ctx, all bool) tea.Cmd {
	path := s.chPath
	if all {
		e, ok := s.list.Selected()
		if !ok || e.Kind != repo.Repo {
			return s.bar.Say("Select a repository first")
		}
		path = e.Path
	}
	if path == "" {
		return nil
	}
	run := func(f func(context.Context) error) func(*tui.Ctx) tea.Cmd {
		return func(*tui.Ctx) tea.Cmd {
			if s.chPath == path {
				s.keepRow = s.changes.Index()
			}
			return s.job(func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				return stagedMsg{path, "", f(ctx)}
			})
		}
	}
	if all {
		var cs []repo.Change
		if s.chPath == path {
			for _, r := range s.changes.Items {
				if r.header == "" {
					cs = append(cs, r.c)
				}
			}
		} else {
			gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			var err error
			cs, err = repo.ReadChanges(gctx, path)
			cancel()
			if err != nil {
				return s.bar.Say("Reading changes failed: " + err.Error())
			}
		}
		files, loose := map[string]bool{}, 0
		for _, c := range cs {
			if c.Kind == repo.Untracked {
				loose++
			} else {
				files[c.Path] = true
			}
		}
		if len(files)+loose == 0 {
			return s.bar.Say("Nothing to discard")
		}
		s.bar.Confirm(ctx, fmt.Sprintf("Discard every change: %d %s back to the last commit, %d untracked %s deleted? Cannot be undone.",
			len(files), plural(len(files), "file", "files"), loose, plural(loose, "file", "files")),
			run(func(ctx context.Context) error { return repo.DiscardAll(ctx, path) }))
		return nil
	}
	r, ok := s.changes.Selected()
	if !ok || r.header != "" {
		return nil
	}
	c := r.c
	var what string
	switch {
	case c.Kind == repo.Conflicted:
		return s.bar.Say("A conflict is resolved (space marks it) or the merge aborted (<), not discarded")
	case c.Kind == repo.Untracked || c.Code == 'A':
		what = "Delete the new file " + c.Path
	case c.Kind == repo.Unstaged:
		what = "Discard the unstaged changes to " + c.Path + " (staged ones stay)"
	case c.Orig != "":
		what = "Undo the rename of " + c.Orig + " to " + c.Path
	default:
		what = "Discard every change to " + c.Path + ", staged and not, back to the last commit"
	}
	s.bar.Confirm(ctx, what+"? Cannot be undone.", run(func(ctx context.Context) error { return repo.Discard(ctx, path, c) }))
	return nil
}

// startCommit opens the message editor for the selected repository: a
// draft if one was left, or for amend the last commit's message.
func (s *Shell) startCommit(ctx *tui.Ctx, amend bool) tea.Cmd {
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		return s.bar.Say("Select a repository first")
	}
	var cs []repo.Change
	if s.chPath == e.Path {
		for _, r := range s.changes.Items {
			if r.header == "" {
				cs = append(cs, r.c)
			}
		}
	} else {
		gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var err error
		cs, err = repo.ReadChanges(gctx, e.Path)
		cancel()
		if err != nil {
			return s.bar.Say("Reading changes failed: " + err.Error())
		}
	}
	staged, conflicts := 0, 0
	for _, c := range cs {
		switch c.Kind {
		case repo.Staged:
			staged++
		case repo.Conflicted:
			conflicts++
		}
	}
	st := s.stat[e.Path]
	switch {
	case conflicts > 0:
		return s.bar.Say("Resolve the conflicts first: space marks a file resolved")
	case st.Doing != "" && !amend:
		s.commit.err = ""
		s.openContinueCommit(ctx, e.Path, s.label(e), st)
		return nil
	case staged == 0 && !amend:
		return s.bar.Say("Nothing staged: space stages the selected file, + stages all")
	}
	s.commit.err = ""
	if !amend {
		s.openCommit(ctx, e.Path, s.drafts[e.Path], staged, false)
		return nil
	}
	gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	last, err := repo.LastMessage(gctx, e.Path)
	if err != nil {
		return s.bar.Say("Nothing to amend: " + err.Error())
	}
	if repo.HeadPushed(gctx, e.Path) {
		s.bar.Confirm(ctx, "The last commit is already pushed; amending rewrites it. Amend anyway?", func(ctx *tui.Ctx) tea.Cmd {
			s.openCommit(ctx, e.Path, last, staged, true)
			return nil
		})
		return nil
	}
	s.openCommit(ctx, e.Path, last, staged, true)
	return nil
}

func (s *Shell) openContinueCommit(ctx *tui.Ctx, path, name string, st repo.Status) {
	doing := st.Doing
	s.commit.title = "Continue " + doingText(st)
	s.commit.footHint = "ctrl+enter continues · esc cancels"
	s.commit.Set(st.DoingMsg)
	s.commit.submit = func(ctx *tui.Ctx, v string) tea.Cmd {
		if strings.TrimSpace(s.commit.subject.Value()) == "" {
			s.commit.err = "The message is empty"
			return nil
		}
		s.closeCommit(ctx)
		return s.stoppable(path, "Going on with the "+doing+"…", func(string) string { return "Finished the " + doing + " in " + name },
			func(ctx context.Context) (string, error) { return repo.ContinueWithMessage(ctx, path, doing, v) })
	}
	s.commit.cancel = func(ctx *tui.Ctx) tea.Cmd {
		s.closeCommit(ctx)
		return nil
	}
	s.commitBox.Style.Display = tui.DisplayFlex
	ctx.Focus("commit")
}

func (s *Shell) openCommit(ctx *tui.Ctx, path, msg string, staged int, amend bool) {
	if staged < 0 {
		staged = 0
		for _, r := range s.changes.Items {
			if r.header == "" && r.c.Kind == repo.Staged {
				staged++
			}
		}
	}
	branch := branchName(s.stat[path])
	s.commit.title = fmt.Sprintf("Commit to %s · %d staged", branch, staged)
	if amend {
		s.commit.title = fmt.Sprintf("Amend last commit on %s · %d more staged", branch, staged)
	}
	s.commit.footHint = ""
	s.commit.Set(msg)
	s.commit.submit = func(ctx *tui.Ctx, v string) tea.Cmd {
		if strings.TrimSpace(s.commit.subject.Value()) == "" {
			s.commit.err = "The message is empty"
			return nil
		}
		s.closeCommit(ctx)
		return s.job(func() tea.Msg {
			gctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := repo.CommitStaged(gctx, path, v, amend)
			return committedMsg{path, v, out, amend, err}
		})
	}
	s.commit.cancel = func(ctx *tui.Ctx) tea.Cmd {
		if !amend {
			s.drafts[path] = s.commit.Value()
		}
		s.closeCommit(ctx)
		return nil
	}
	s.commitBox.Style.Display = tui.DisplayFlex
	ctx.Focus("commit")
}

func (s *Shell) closeCommit(ctx *tui.Ctx) {
	s.commitBox.Style.Display = tui.DisplayNone
	ctx.Focus(s.lastPane)
}

// setMid shows one view in the middle pane and hides the other, so Tab and
// the arrows skip it.
func (s *Shell) setMid(view string) {
	s.mid = view
	for _, n := range s.panes[1:6] {
		n.Style.Display = tui.DisplayNone
	}
	s.midPane().Style.Display = tui.DisplayFlex
}

func (s *Shell) midPane() *tui.Node {
	switch s.mid {
	case "changes":
		return s.panes[2]
	case "history":
		return s.panes[3]
	case "files":
		return s.panes[4]
	case "stashes":
		return s.panes[5]
	}
	return s.panes[1]
}

// showHistory opens the history view: of the branch selected in the
// branches pane when coming from there, else of HEAD.
func (s *Shell) showHistory(ctx *tui.Ctx) tea.Cmd {
	s.hRef = "HEAD"
	if x, ok := s.branches.Selected(); ok && s.lastList == "branches" && s.brPath != "" {
		s.hRef = x.Ref
		if x.Local {
			s.hRef = x.Name
		}
	}
	s.setMid("history")
	ctx.Focus("history")
	return s.loadHistory()
}

func (s *Shell) loadHistory() tea.Cmd {
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		s.hPath, s.hErr = "", nil
		s.history.SetItems(nil, nil)
		return nil
	}
	if e.Path != s.hPath {
		s.hPath, s.hErr = "", nil
		s.history.SetItems(nil, nil)
	}
	ref := s.hRef
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		es, err := repo.History(ctx, e.Path, ref, historyLimit)
		return historyMsg{e.Path, ref, es, err}
	})
}

// historyLimit caps the commits listed; older ones are a git log away.
const historyLimit = 500

func (s *Shell) loadShown() tea.Cmd {
	c, ok := s.history.Selected()
	if !ok {
		s.shown = repo.Shown{}
		s.showDetails()
		return nil
	}
	path := s.hPath
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		sh, err := repo.Show(ctx, path, c.Hash)
		return shownMsg{path, c.Hash, sh, err}
	})
}

// loadChanges reads the selected repository's changes.
func (s *Shell) loadChanges() tea.Cmd {
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		s.chPath, s.chErr = "", nil
		s.changes.SetItems(nil, nil)
		return nil
	}
	if e.Path != s.chPath {
		s.chPath, s.chErr = "", nil
		s.changes.SetItems(nil, nil)
	}
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cs, err := repo.ReadChanges(ctx, e.Path)
		return changesMsg{e.Path, cs, err}
	})
}

// diffKey names a loaded diff: the change and the form it was loaded in.
func (s *Shell) diffKey(c repo.Change) string {
	return fmt.Sprintf("%d %s %t", c.Kind, c.Path, s.diffMode == diffUnified)
}

func (s *Shell) loadDiff() tea.Cmd {
	r, ok := s.changes.Selected()
	if !ok || r.header != "" {
		s.diff, s.loadedDiff = "", ""
		s.showDetails()
		return nil
	}
	path, c, whole, key := s.chPath, r.c, s.diffMode != diffUnified, s.diffKey(r.c)
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if c.Kind == repo.Conflicted {
			// The work-tree file with its markers, not git's combined diff.
			text, _, ok, err := repo.ReadFile(filepath.Join(path, filepath.FromSlash(c.Path)))
			if err == nil && !ok {
				text = binaryFile
			}
			if os.IsNotExist(err) {
				text, err = "", nil
			}
			return diffMsg{path, key, text, err}
		}
		text, err := repo.Diff(ctx, path, c, whole)
		return diffMsg{path, key, text, err}
	})
}

// cherryBatch bounds how many diverged branches are refined per background
// step, so UI updates stream in quickly and repo switches stop promptly.
const cherryBatch = 8

func (s *Shell) dirtyBranch(path string) {
	if _, ok := s.brCache[path]; ok {
		s.brDirty[path] = true
		delete(s.brRefined, path)
	}
}

func (s *Shell) dirtyAllBranches() {
	for path := range s.brCache {
		s.brDirty[path] = true
	}
	s.brRefined = map[string]bool{}
}

func (s *Shell) stopCherry() {
	s.brGen++
	if s.brCancel != nil {
		s.brCancel()
		s.brCancel = nil
	}
}

func (s *Shell) setBranchList(list []repo.Branch) {
	s.branches.SetItems(list, func(a, b repo.Branch) bool { return a.Ref == b.Ref })
	s.brWidths = [4]int{}
	for _, x := range list {
		for i, c := range s.branchCols(x) {
			s.brWidths[i] = max(s.brWidths[i], lipgloss.Width(c))
		}
	}
}

func (s *Shell) applyBranches(path string, b repo.Branches, err error) {
	s.br, s.brPath, s.brErr = b, path, err
	s.setBranchList(b.List)
}

func (s *Shell) startCherry(path string, b repo.Branches) tea.Cmd {
	s.stopCherry()
	if b.Main == "" || s.brRefined[path] {
		return nil
	}
	var pending []repo.Branch
	for _, x := range b.List {
		if x.Missing > 0 && x.Extra > 0 {
			pending = append(pending, x)
		}
	}
	if len(pending) == 0 {
		s.brRefined[path] = true
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.brCancel = cancel
	return s.cherryStep(path, b.Main, s.brGen, pending, ctx)
}

func (s *Shell) cherryStep(path, main string, gen int, pending []repo.Branch, ctx context.Context) tea.Cmd {
	n := min(cherryBatch, len(pending))
	batch, rest := pending[:n], pending[n:]
	return s.job(func() tea.Msg {
		var updates []cherryUpdate
		for _, x := range batch {
			if ctx.Err() != nil {
				return cherryBatchMsg{path: path, main: main, gen: gen, ctx: ctx}
			}
			gctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			m, e, err := repo.BranchCherryPick(gctx, path, main, x.Ref)
			cancel()
			if err == nil {
				updates = append(updates, cherryUpdate{ref: x.Ref, missing: m, extra: e, picked: x.Missing - m})
			}
		}
		return cherryBatchMsg{path: path, main: main, gen: gen, updates: updates, rest: rest, ctx: ctx}
	})
}

// loadBranches shows the selected repository's branches from cache when
// available and reads a fast refresh when uncached, dirty or forced;
// cherry-pick counts then refine lazily in the background.
func (s *Shell) loadBranches(force bool) tea.Cmd {
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		s.stopCherry()
		s.br, s.brPath, s.brErr = repo.Branches{}, "", nil
		s.branches.SetItems(nil, nil)
		s.missing, s.extra, s.logRef = nil, nil, ""
		return nil
	}
	cached, have := s.brCache[e.Path]
	dirty := s.brDirty[e.Path]
	if have && !dirty && !force {
		if s.brPath != e.Path {
			s.applyBranches(e.Path, cached, nil)
			return tea.Batch(s.loadLog(), s.startCherry(e.Path, cached))
		}
		return nil
	}
	if have {
		if s.brPath != e.Path {
			s.applyBranches(e.Path, cached, nil)
		}
	} else if e.Path != s.brPath {
		s.br, s.brPath, s.brErr = repo.Branches{}, "", nil
		s.branches.SetItems(nil, nil)
	}
	s.stopCherry()
	envs := s.ws.Envs
	path := e.Path
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		b, err := repo.ReadBranchesFast(ctx, path, envs)
		return branchesMsg{path, b, err}
	})
}

// loadLog reads, for the selected branch, the mainline commits it lacks and
// its own commits not on mainline.
// Its recent history comes along, from the local branch when there is one,
// where unpushed work is.
func (s *Shell) loadLog() tea.Cmd {
	x, ok := s.branches.Selected()
	if !ok {
		s.missing, s.extra, s.brHist, s.logRef = nil, nil, nil, ""
		s.showDetails()
		return nil
	}
	path, main := s.brPath, s.br.Main
	compare := main != "" && x.Ref != main
	histRef := x.Ref
	if x.Local {
		histRef = x.Name
	}
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		m := logMsg{path: path, ref: x.Ref}
		if compare {
			if m.missing, m.err = repo.Log(ctx, path, x.Ref, main, logLimit); m.err == nil {
				m.extra, m.err = repo.Log(ctx, path, main, x.Ref, logLimit)
			}
		}
		if m.err == nil {
			m.hist, m.err = repo.History(ctx, path, histRef, branchHistory)
		}
		return m
	})
}

type repoLog struct {
	in, out []repo.Commit
	hist    []repo.LogEntry
	err     error
}

// loadRepoLog reads, for a repository's current branch, the commits to pull
// and to push (as of the last fetch) and its recent history.
func (s *Shell) loadRepoLog(path string) tea.Cmd {
	st := s.stat[path]
	up, unpushed := st.Upstream, st.Unpushed
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var l repoLog
		switch {
		case up != "":
			if l.in, l.err = repo.Log(ctx, path, "HEAD", up, logLimit); l.err == nil {
				l.out, l.err = repo.Log(ctx, path, up, "HEAD", logLimit)
			}
		case unpushed > 0:
			l.out, l.err = repo.UnpushedLog(ctx, path, logLimit)
		}
		if l.err == nil {
			l.hist, l.err = repo.History(ctx, path, "HEAD", branchHistory)
			// Before the first commit there is no history, which is no error.
			if l.err != nil && !repo.HasHead(ctx, path) {
				l.err = nil
			}
		}
		return repoLogMsg{path, up, unpushed, l}
	})
}

// commitLine is a commit in the details' lists: hash, subject, author, age.
func commitLine(c repo.Commit) string {
	return faint.Render(c.Hash) + " " + c.Subject + faint.Render(" · "+c.Author+", "+ago(c.Date))
}

// branchHistory is how many recent commits a branch's details list; L
// shows the rest.
const branchHistory = 30

// moveKey handles a key in move mode, which takes every key until enter or
// esc ends it.
func (s *Shell) moveKey(key string) tea.Cmd {
	switch key {
	case "up", "k":
		s.moveBy(-1)
	case "down", "j":
		s.moveBy(1)
	case "enter", "M":
		s.moving = false
		if err := s.save(); err != nil {
			return s.bar.Say("Not saved: " + err.Error())
		}
		return s.bar.Say("Order saved")
	case "esc":
		s.moving, s.ws.Dirs = false, s.before
		s.relist()
		return s.bar.Say("Order unchanged")
	}
	return nil
}

// moveBy swaps the selected directory, with its nested repositories, with the
// next one up or down.
func (s *Shell) moveBy(d int) {
	e, _ := s.list.Selected()
	i := slices.Index(s.ws.Dirs, s.ws.Holder(e))
	if i < 0 || i+d < 0 || i+d >= len(s.ws.Dirs) {
		return
	}
	s.ws.Dirs[i], s.ws.Dirs[i+d] = s.ws.Dirs[i+d], s.ws.Dirs[i]
	s.relist()
}

func (s *Shell) relist() {
	s.baseEntries = s.ws.Entries()
	s.rebuildEntries()
}

func (s *Shell) setAutofetch(v string) tea.Cmd {
	var d time.Duration
	if v != "" && v != "0" && v != "off" {
		var err error
		if d, err = time.ParseDuration(v); err != nil {
			return s.bar.Say("Not a duration: " + v + " (try 15m or 1h)")
		}
		if d < time.Minute {
			return s.bar.Say("Autofetch needs at least 1m")
		}
	}
	s.ws.Autofetch = d
	note := "Autofetch off"
	if d > 0 {
		note = "Autofetch every " + shortDur(d)
	}
	if !s.ws.Saved() {
		note += " while browsing; s saves it with the workspace"
	}
	if err := s.save(); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	return tea.Batch(s.bar.Say(note), s.refresh())
}

// job runs f once a git slot is free.
func (s *Shell) job(f func() tea.Msg) tea.Cmd {
	return func() tea.Msg {
		s.jobs <- struct{}{}
		defer func() { <-s.jobs }()
		return f()
	}
}

func (s *Shell) status(path string) tea.Cmd {
	return s.job(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		st, err := repo.ReadStatus(ctx, path)
		return statusMsg{path, st, err}
	})
}

// refresh re-reads the status of every repository in the list; each answer
// may start an autofetch.
func (s *Shell) refresh() tea.Cmd {
	var cmds []tea.Cmd
	for _, e := range s.list.Items {
		if e.Kind == repo.Repo && !e.Excluded {
			cmds = append(cmds, s.status(e.Path))
		}
	}
	cmds = append(cmds, s.refreshWorktrees())
	return tea.Batch(cmds...)
}

func (s *Shell) fetch(paths ...string) tea.Cmd {
	idle := len(s.fetching) == 0
	added := false
	for _, p := range paths {
		if s.fetching[p] {
			continue
		}
		s.fetching[p], s.tried[p] = true, time.Now()
		s.fetchN++
		s.waiting = append(s.waiting, p)
		added = true
	}
	cmds := []tea.Cmd{s.release()}
	if idle && added {
		cmds = append(cmds, spin())
	}
	return tea.Batch(cmds...)
}

// release starts the waiting fetches: none while held or probing, one (an
// SSH remote first) until probed, then all.
func (s *Shell) release() tea.Cmd {
	if s.held != nil || s.probe != "" || len(s.waiting) == 0 {
		return nil
	}
	start := s.waiting
	if !s.probed {
		i := max(0, slices.IndexFunc(s.waiting, s.overSSH))
		start = []string{s.waiting[i]}
		s.probe = s.waiting[i]
		s.waiting = slices.Delete(s.waiting, i, i+1)
	} else {
		s.waiting = nil
	}
	var cmds []tea.Cmd
	for _, p := range start {
		cmds = append(cmds, s.job(func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			return fetchedMsg{p, repo.Fetch(ctx, p)}
		}))
	}
	return tea.Batch(cmds...)
}

func (s *Shell) overSSH(path string) bool {
	for _, r := range s.stat[path].Remotes {
		if strings.HasPrefix(r.URL, "ssh://") || !strings.Contains(r.URL, "://") && strings.Contains(r.URL, "@") {
			return true
		}
	}
	return false
}

// hold stops every fetch on a question git or ssh asked, and asks the user
// to answer it on the terminal.
func (s *Shell) hold(ctx *tui.Ctx, pe *repo.PromptError, then func(error) tea.Msg) tea.Cmd {
	if s.unlocked {
		s.unlocked = false
		return s.drop(then, errors.New(pe.Prompt+" asked again after it was answered: the answer is not kept. "+
			"Run ssh-agent and set AddKeysToAgent yes in ~/.ssh/config"))
	}
	s.held, s.heldThen = pe, then
	return s.askHeld(ctx)
}

// askHeld puts the held question to the user, unless the status bar is busy
// with another; then the status line says it waits and f or r asks.
func (s *Shell) askHeld(ctx *tui.Ctx) tea.Cmd {
	if s.held == nil || s.bar.Focusable() {
		return nil
	}
	s.bar.Choose(ctx, "Fetches wait: git asks "+strings.TrimSuffix(s.held.Prompt, ":")+" · Enter answers in the terminal · Esc skips",
		map[string]func(*tui.Ctx) tea.Cmd{
			"enter": func(*tui.Ctx) tea.Cmd {
				then := s.heldThen
				return tea.ExecProcess(s.held.Command(), func(err error) tea.Msg { return unlockedMsg{err, then(err)} })
			},
			"esc": func(*tui.Ctx) tea.Cmd {
				then := s.heldThen
				s.held, s.heldThen = nil, nil
				return s.drop(then, errors.New("skipped: git asked a question; f asks again"))
			},
		})
	return nil
}

// drop ends the held command and every waiting fetch with err.
func (s *Shell) drop(then func(error) tea.Msg, err error) tea.Cmd {
	cmds := []tea.Cmd{func() tea.Msg { return then(err) }}
	for _, p := range s.waiting {
		cmds = append(cmds, func() tea.Msg { return fetchedMsg{p, err} })
	}
	s.waiting = nil
	return tea.Batch(cmds...)
}

// due says whether autofetch should fetch path now: on, a repository of the
// open workspace with a remote, and neither fetched nor tried for an interval.
func (s *Shell) due(path string) bool {
	st, ok := s.stat[path]
	if s.ws.Autofetch <= 0 || !ok || len(st.Remotes) == 0 || s.fetching[path] {
		return false
	}
	if !slices.ContainsFunc(s.list.Items, func(e repo.Entry) bool { return e.Path == path && !e.Excluded && !e.Worktree }) {
		return false
	}
	last := st.Fetched
	if t := s.tried[path]; t.After(last) {
		last = t
	}
	return time.Since(last) >= s.ws.Autofetch
}

func tick() tea.Cmd { return tea.Tick(time.Minute, func(time.Time) tea.Msg { return tickMsg{} }) }

func spin() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}

// shortDur writes 15m rather than 15m0s.
func shortDur(d time.Duration) string {
	out := d.String()
	if strings.HasSuffix(out, "m0s") {
		out = strings.TrimSuffix(out, "0s")
	}
	if strings.HasSuffix(out, "h0m") {
		out = strings.TrimSuffix(out, "0m")
	}
	return out
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case t.IsZero():
		return "never"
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

// when is a past time for the details pane: "5m ago, 10.11. 19:36".
func when(t time.Time) string {
	a := ago(t) + " ago"
	if a == "now ago" {
		a = "just now"
	}
	return a + ", " + t.Format("02.01. 15:04")
}

func branchName(st repo.Status) string {
	if st.Branch == "" {
		return "detached"
	}
	return st.Branch
}

// repoRow is a repository's two lines: the name with the fetch age (a
// spinner while fetching, ! when it failed), then the branch, faint, with
// ↑ahead ↓behind ±changed files.
func (s *Shell) repoRow(e repo.Entry, name string, w int) string {
	path := e.Path
	st, ok := s.stat[path]
	var age string
	switch {
	case e.Worktree && e.Prunable:
		age = bold.Render("gone")
	case e.Worktree:
		age = faint.Render("wt")
	case s.fetching[path]:
		age = spinner[s.frame%len(spinner)]
	case s.fetchErr[path] != nil:
		age = bold.Render("!")
	case !ok:
	case len(st.Remotes) == 0:
		age = faint.Render("local")
	default:
		age = faint.Render(ago(st.Fetched))
	}
	var under, marks string
	switch {
	case s.statErr[path] != nil:
		under = "no status"
	case ok:
		under = branchName(st)
		if st.Doing != "" {
			under = doingText(st)
		}
		var m []string
		if st.Conflicts > 0 {
			m = append(m, errStyle.Render(fmt.Sprintf("!%d", st.Conflicts)))
		}
		switch {
		case st.Ahead > 0:
			m = append(m, fmt.Sprintf("↑%d", st.Ahead))
		case st.Unpushed > 0:
			m = append(m, fmt.Sprintf("↑%d*", st.Unpushed))
		}
		if st.Behind > 0 {
			m = append(m, bold.Render(fmt.Sprintf("↓%d", st.Behind)))
		}
		if st.Files > 0 {
			m = append(m, fmt.Sprintf("±%d", st.Files))
		}
		marks = strings.Join(m, " ")
	}
	if e.Nested {
		under = strings.TrimPrefix(under+" · nested", " · ")
	}
	under = faint.Render(under)
	if ok && st.Doing != "" {
		under = bold.Render(doingText(st))
	}
	indent := "  "
	if e.Worktree && s.wtFilter == "" {
		indent = "    "
	}
	return widget.Line(name, age, w) + "\n" + widget.Line(indent+under, marks, w)
}

func padRight(t string, w int) string {
	return t + strings.Repeat(" ", max(0, w-lipgloss.Width(t)))
}

func padLeft(t string, w int) string {
	return strings.Repeat(" ", max(0, w-lipgloss.Width(t))) + t
}

// browse shows the directory picker; leaf marks rows Enter picks instead of
// opening.
func (s *Shell) browse(ctx *tui.Ctx, prompt, from string, leaf func(string) bool, pick func(string) tea.Cmd) {
	s.dirs.Prompt, s.dirs.Leaf = prompt, leaf
	s.dirs.OnPick = func(_ *tui.Ctx, dir string) tea.Cmd { return pick(dir) }
	s.dirs.Open(from)
	s.dirsBox.Style.Display = tui.DisplayFlex
	ctx.Focus("dirs")
}

func (s *Shell) addDir(raw string) tea.Cmd {
	dir, err := filepath.Abs(raw)
	if raw == "" || err != nil {
		return nil
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return s.bar.Say("Not a directory: " + dir)
	}
	if slices.Contains(s.ws.Dirs, dir) {
		return s.bar.Say(dir + " is already in " + s.ws.Name)
	}
	s.ws.Dirs = append(s.ws.Dirs, dir)
	if err := s.save(); err != nil {
		return s.bar.Say("Not saved: " + err.Error())
	}
	done := func(_ *tui.Ctx, picked []string) tea.Cmd {
		s.ws.Nested = append(s.ws.Nested, picked...)
		return s.changed(fmt.Sprintf("Added %s%s", filepath.Base(dir), nestedNote(picked)))
	}
	return tea.Batch(s.rescan(), s.bar.Say("Looking for nested repositories in "+filepath.Base(dir)+"…"),
		func() tea.Msg { return nestedMsg{repo.NestedIn(dir), done} })
}

func (s *Shell) saveAs(name string) tea.Cmd {
	if name == "" {
		return nil
	}
	if _, taken := s.cfg.Find(name); taken {
		return s.bar.Say("A workspace called " + name + " already exists")
	}
	s.ws.Name = name
	ws := s.ws
	done := func(_ *tui.Ctx, picked []string) tea.Cmd {
		s.ws.Nested = append(s.ws.Nested, picked...)
		return s.changed("Saved " + name + nestedNote(picked))
	}
	return tea.Batch(s.bar.Say("Looking for nested repositories…"),
		func() tea.Msg { return nestedMsg{ws.NestedCandidates(), done} })
}

func nestedNote(picked []string) string {
	if len(picked) == 0 {
		return ""
	}
	return fmt.Sprintf(" with %d nested", len(picked))
}

// showPicker lists what can be opened: browsing the current directory (also
// what esc picks the first time), saved workspaces, another directory, or a
// new listed workspace.
func (s *Shell) showPicker(ctx *tui.Ctx) {
	items := []widget.MenuItem{{
		Label: "Browse current directory", Key: shortPath(s.cwd),
		Do: func(*tui.Ctx) tea.Cmd { return s.open(repo.Workspace{Root: s.cwd}) },
	}}
	for _, w := range s.cfg.Workspaces {
		desc := fmt.Sprintf("%d dirs", len(w.Dirs))
		if len(w.Dirs) == 1 {
			desc = "1 dir"
		}
		if w.DirectoryMode() {
			desc = shortPath(w.Root)
		}
		items = append(items, widget.MenuItem{Label: w.Name, Key: desc,
			Do: func(*tui.Ctx) tea.Cmd { return s.open(w) }})
	}
	items = append(items,
		widget.MenuItem{Label: "Open a directory…", Do: func(ctx *tui.Ctx) tea.Cmd {
			s.browse(ctx, "Open", s.cwd, nil, func(dir string) tea.Cmd { return s.open(repo.Workspace{Root: dir}) })
			return nil
		}},
		widget.MenuItem{Label: "New workspace…", Do: func(ctx *tui.Ctx) tea.Cmd {
			s.bar.Ask(ctx, "New workspace: ", "name", "", 0, func(_ *tui.Ctx, v string) tea.Cmd {
				if v == "" {
					return nil
				}
				if _, taken := s.cfg.Find(v); taken {
					return s.bar.Say("A workspace called " + v + " already exists")
				}
				s.ws, s.opened = repo.Workspace{Name: v}, true
				if err := s.save(); err != nil {
					return s.bar.Say("Not saved: " + err.Error())
				}
				return tea.Batch(s.rescan(), s.bar.Say("Created "+v+"; a adds directories"))
			})
			return nil
		}},
	)
	if len(s.cfg.Workspaces) > 0 {
		items = append(items, widget.MenuItem{Label: "Delete workspace…", Do: s.deleteWorkspace})
	}
	s.picker.SetItems(items)
	s.pickerBox.Style.Display = tui.DisplayFlex
	ctx.Focus("picker")
}

func (s *Shell) deleteWorkspace(ctx *tui.Ctx) tea.Cmd {
	if len(s.cfg.Workspaces) == 0 {
		return s.bar.Say("No saved workspaces to delete")
	}
	var items []widget.MenuItem
	for _, w := range s.cfg.Workspaces {
		ws := w
		desc := fmt.Sprintf("%d dirs", len(ws.Dirs))
		if len(ws.Dirs) == 1 {
			desc = "1 dir"
		}
		if ws.DirectoryMode() {
			desc = shortPath(ws.Root)
		}
		items = append(items, widget.MenuItem{
			Label: ws.Name,
			Key:   desc,
			Do: func(ctx *tui.Ctx) tea.Cmd {
				s.bar.Confirm(ctx, "Delete workspace "+ws.Name+"? (nothing is deleted on disk)", func(ctx *tui.Ctx) tea.Cmd {
					s.cfg.Delete(ws.Name)
					if err := s.cfg.Save(s.cfgPath); err != nil {
						return s.bar.Say("Not saved: " + err.Error())
					}
					if s.ws.Name == ws.Name {
						if ws.DirectoryMode() {
							return tea.Batch(s.open(repo.Workspace{Root: ws.Root}), s.bar.Say("Deleted workspace "+ws.Name))
						}
						s.ws, s.opened = repo.Workspace{}, false
						s.baseEntries = nil
						s.rebuildEntries()
						s.showPicker(ctx)
					}
					return s.bar.Say("Deleted workspace " + ws.Name)
				})
				return nil
			},
		})
	}
	s.menu.SetItems(items)
	s.menuBox.Title = "Delete workspace"
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
	return nil
}

// shortPath keeps the last two elements of a path, which is what tells
// directories apart in a narrow column.
func shortPath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) <= 2 {
		return p
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

// label names an entry for lists and messages: relative to the root in
// directory mode; in a listed workspace by its own name, or for a nested
// repository relative to the listed directory holding it.
func (s *Shell) label(e repo.Entry) string {
	if e.Worktree {
		return s.label(repo.Entry{Path: e.Parent}) + " · " + s.worktreeName(e)
	}
	if s.ws.DirectoryMode() {
		return e.Name(s.ws.Root)
	}
	if e.Nested {
		for _, d := range s.ws.Dirs {
			if strings.HasPrefix(e.Path, d+string(os.PathSeparator)) {
				return e.Name(filepath.Dir(d))
			}
		}
	}
	return filepath.Base(e.Path)
}

func (s *Shell) showDetails() {
	s.details.SetContent(s.detailsText())
	s.details.SetMarks(s.marks)
}

// diffBlock appends a diff in the chosen form to b, noting where its changes
// and hidden gaps fall in the details for the scrollbar, ] [ and e.
func (s *Shell) diffBlock(b *strings.Builder, name, d string) {
	text, marks, gaps := renderDiff(d, name, s.diffMode, s.expanded)
	off := strings.Count(b.String(), "\n")
	for _, m := range marks {
		s.marks = append(s.marks, m+off)
	}
	for _, g := range gaps {
		s.gaps = append(s.gaps, g+off)
	}
	b.WriteString(text)
}

// detailsText is what the details pane shows for the last list used.
func (s *Shell) detailsText() string {
	s.marks, s.gaps = nil, nil
	switch s.lastList {
	case "branches":
		return s.branchDetails()
	case "changes":
		return s.changeDetails()
	case "history":
		return s.historyDetails()
	case "files":
		return s.files.details()
	case "stashes":
		return s.stashDetails()
	}
	e, ok := s.list.Selected()
	if !ok {
		return faint.Render(s.emptyHint())
	}
	var b strings.Builder
	b.WriteString(bold.Render(s.label(e)) + "\n" + faint.Render(e.Path) + "\n\n")
	switch e.Kind {
	case repo.Repo:
		if e.Worktree {
			b.WriteString(faint.Render(fmt.Sprintf("%-9s", "Worktree")) + "linked to " + s.label(repo.Entry{Path: e.Parent}) + "\n")
		}
		b.WriteString(s.repoDetails(e.Path))
	case repo.Plain:
		b.WriteString("Plain directory, not under git yet. i runs git init in it.")
	case repo.Missing:
		if e.Worktree {
			b.WriteString("Missing worktree directory. d prunes it.")
		} else {
			b.WriteString("Missing: the directory is gone or moved. d takes it out of the workspace.")
		}
	}
	if e.Nested {
		b.WriteString(", nested inside another entry. d stops including it.")
	}
	if e.Excluded {
		b.WriteString("\n\nExcluded from this workspace. x brings it back.")
	}
	return b.String()
}

func (s *Shell) repoDetails(path string) string {
	if err := s.statErr[path]; err != nil {
		return "git status failed:\n" + err.Error()
	}
	st, ok := s.stat[path]
	if !ok {
		return "Git repository"
	}
	// Outside in: where it syncs with, when it last did, the branch against
	// that, then the work tree.
	var b strings.Builder
	row := func(k, v string) { b.WriteString(faint.Render(fmt.Sprintf("%-9s", k)) + v + "\n") }
	if len(st.Remotes) == 0 {
		row("Remotes", faint.Render("none, local only"))
	}
	nameW := 0
	for _, r := range st.Remotes {
		nameW = max(nameW, len(r.Name))
	}
	for i, r := range st.Remotes {
		k := ""
		if i == 0 {
			k = "Remotes"
		}
		row(k, fmt.Sprintf("%-*s  %s", nameW, r.Name, r.URL))
		if r.Push != "" {
			row("", fmt.Sprintf("%-*s  %s", nameW, "", faint.Render("push ")+r.Push))
		}
	}
	switch {
	case len(st.Remotes) == 0:
	case s.fetching[path]:
		row("Fetched", "fetching now…")
	case st.Fetched.IsZero():
		row("Fetched", "never · f fetches")
	default:
		row("Fetched", when(st.Fetched))
	}
	if err := s.fetchErr[path]; err != nil && !s.fetching[path] {
		row("", bold.Render("last fetch failed:"))
		b.WriteString(err.Error() + "\n")
	}
	branch := branchName(st)
	if st.Upstream != "" {
		branch += " → " + st.Upstream
	}
	row("Branch", branch)
	if st.Doing != "" {
		left := "no conflicts left · > continues, C edits & continues, < aborts"
		if st.Conflicts > 0 {
			left = fmt.Sprintf("%d %s left · < aborts", st.Conflicts, plural(st.Conflicts, "conflict", "conflicts"))
		}
		row("Stopped", bold.Render(doingText(st))+" · "+left)
		if subj, _, _ := strings.Cut(st.DoingMsg, "\n"); subj != "" {
			row("", quoted(subj))
		}
	}
	switch {
	case st.Upstream == "" && st.Unpushed > 0:
		row("", fmt.Sprintf("no upstream · ↑%d not pushed", st.Unpushed))
	case st.Upstream == "":
		row("", faint.Render("no upstream"))
	case st.Ahead == 0 && st.Behind == 0 && st.Fetched.IsZero():
		row("", faint.Render("never fetched, so not known"))
	case st.Ahead == 0 && st.Behind == 0:
		row("", "up to date as of the last fetch")
	default:
		var parts []string
		if st.Ahead > 0 {
			parts = append(parts, fmt.Sprintf("↑%d to push", st.Ahead))
		}
		if st.Behind > 0 {
			parts = append(parts, bold.Render(fmt.Sprintf("↓%d to pull", st.Behind)))
		}
		row("", strings.Join(parts, " · "))
	}
	if st.Files == 0 {
		row("Changes", "clean")
	} else {
		var parts []string
		for _, c := range []struct {
			n    int
			what string
		}{{st.Conflicts, "conflicted"}, {st.Staged, "staged"}, {st.Changed, "changed"}, {st.Untracked, "untracked"}} {
			if c.n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", c.n, c.what))
			}
		}
		row("Changes", strings.Join(parts, " · "))
	}
	if l, ok := s.repoLogs[path]; ok {
		s.repoCommits(&b, st, l)
	}
	return strings.TrimRight(b.String(), "\n")
}

// repoCommits lists the current branch's commits to pull and to push, then
// its recent history.
func (s *Shell) repoCommits(b *strings.Builder, st repo.Status, l repoLog) {
	if l.err != nil {
		b.WriteString("\nReading commits failed:\n" + l.err.Error() + "\n")
		return
	}
	list := func(title, hint string, n int, cs []repo.Commit) {
		if len(cs) == 0 {
			return
		}
		// n is git's count; the list leaves out cherry-picked copies, so it
		// may be shorter without more to show.
		if len(cs) < logLimit {
			n = len(cs)
		}
		b.WriteString("\n" + bold.Render(fmt.Sprintf("%s (%d)", title, n)) + faint.Render(" · "+hint) + "\n")
		for _, c := range cs {
			b.WriteString(commitLine(c) + "\n")
		}
		if n > len(cs) {
			b.WriteString(faint.Render(fmt.Sprintf("… and %d more", n-len(cs))) + "\n")
		}
	}
	if st.Upstream != "" {
		list("Incoming from "+st.Upstream, "p pulls", st.Behind, l.in)
		list("Outgoing to "+st.Upstream, "P pushes", st.Ahead, l.out)
	} else if st.Unpushed > 0 {
		list("Unpushed (no upstream)", "P pushes", st.Unpushed, l.out)
	}
	if len(l.hist) > 0 {
		b.WriteString("\n" + bold.Render("History of "+branchName(st)) + faint.Render(" · L for all") + "\n")
		for _, c := range l.hist {
			b.WriteString(commitLine(c.Commit) + "\n")
		}
	}
}

var (
	added   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	removed = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

var codeWords = map[byte]string{'M': "modified", 'A': "added", 'D': "deleted", 'R': "renamed", 'C': "copied",
	'T': "type changed", 'U': "conflict", '?': "new"}

// historyDetails reads outside in: which commit and its names, who and
// when, the message, the files, then the diff.
func (s *Shell) historyDetails() string {
	c, ok := s.history.Selected()
	switch {
	case s.hErr != nil:
		return "Reading history failed:\n" + s.hErr.Error()
	case s.hPath == "":
		return faint.Render("Select a repository.")
	case !ok:
		return faint.Render("No commits yet.")
	}
	var b strings.Builder
	row := func(k, v string) { b.WriteString(faint.Render(fmt.Sprintf("%-9s", k)) + v + "\n") }
	head := bold.Render(c.Hash)
	if c.Refs != "" {
		head += faint.Render(" (" + c.Refs + ")")
	}
	b.WriteString(head + "\n")
	row("Author", c.Author)
	row("Date", when(c.Date))
	sh := s.shown
	switch {
	case !strings.HasPrefix(sh.Hash, c.Hash):
		b.WriteString("\n" + c.Subject)
	case s.shownErr != nil:
		b.WriteString("\nReading the commit failed:\n" + s.shownErr.Error())
	default:
		b.WriteString("\n" + sh.Message + "\n")
		if sh.Stat != "" {
			b.WriteString("\n" + faint.Render(sh.Stat) + "\n")
		}
		if sh.Patch != "" {
			b.WriteString("\n" + colourDiff(sh.Patch))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// changeDetails: the file, its state, then the diff.
func (s *Shell) changeDetails() string {
	r, ok := s.changes.Selected()
	switch {
	case s.chErr != nil:
		return "Reading changes failed:\n" + s.chErr.Error()
	case s.chPath == "":
		return faint.Render("Select a repository.")
	case !ok:
		return "Clean: nothing to commit."
	}
	c := r.c
	var b strings.Builder
	b.WriteString(bold.Render(c.Path) + "\n")
	state := []string{"Conflicted", "Staged", "Unstaged", "Untracked"}[c.Kind] + " · " + codeWords[c.Code]
	if c.Kind == repo.Conflicted {
		state = "Conflicted · " + repo.ConflictWords(c)
	}
	if c.Orig != "" {
		state += " from " + c.Orig
	}
	b.WriteString(faint.Render(state) + "\n\n")
	switch {
	case s.loadedDiff != s.diffKey(c):
	case s.diffErr != nil:
		b.WriteString("Reading the diff failed:\n" + s.diffErr.Error())
	case c.Kind == repo.Conflicted:
		s.conflictDetails(&b, c)
	default:
		s.diffBlock(&b, c.Path, s.diff)
	}
	return strings.TrimRight(b.String(), "\n")
}

// colourDiff marks added and removed lines with the theme's green and red
// palette slots and fades hunk headers. git's file header lines go: the path
// is above already.
func colourDiff(d string) string {
	var out []string
	for l := range strings.SplitSeq(d, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "), strings.HasPrefix(l, "index "),
			strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "):
			continue
		case strings.HasPrefix(l, "@@"), strings.HasPrefix(l, "new file"), strings.HasPrefix(l, "deleted file"),
			strings.HasPrefix(l, "similarity "), strings.HasPrefix(l, "rename "), strings.HasPrefix(l, "old mode"),
			strings.HasPrefix(l, "new mode"):
			l = faint.Render(l)
		case strings.HasPrefix(l, "+"):
			l = added.Render(l)
		case strings.HasPrefix(l, "-"):
			l = removed.Render(l)
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// branchDetails reads outside in like the repository view: where the
// branch exists and how the two sides differ, its last commit, then how it
// stands against mainline and the commits.
func (s *Shell) branchDetails() string {
	x, ok := s.branches.Selected()
	switch {
	case s.brErr != nil:
		return "Reading branches failed:\n" + s.brErr.Error()
	case s.brPath == "":
		return faint.Render("Select a repository.")
	case !ok:
		return faint.Render("No branches.")
	}
	var b strings.Builder
	row := func(k, v string) { b.WriteString(faint.Render(fmt.Sprintf("%-9s", k)) + v + "\n") }
	title := x.Name
	if x.Current {
		title += faint.Render(" · checked out")
	}
	b.WriteString(bold.Render(title) + "\n")
	remoteRef := s.br.Remote + "/" + x.Name
	switch {
	case x.Local && x.Remote:
		row("Where", "local and "+remoteRef)
		var parts []string
		if x.Ahead > 0 {
			parts = append(parts, fmt.Sprintf("↑%d to push", x.Ahead))
		}
		if x.Behind > 0 {
			parts = append(parts, bold.Render(fmt.Sprintf("↓%d to pull", x.Behind)))
		}
		if len(parts) == 0 {
			parts = append(parts, "in sync")
		}
		row("", strings.Join(parts, " · "))
	case x.Local && x.Gone:
		row("Where", "local; its upstream was deleted on "+s.br.Remote)
	case x.Local && s.br.Remote != "":
		row("Where", "local only, not pushed")
	case x.Local:
		row("Where", "local")
	default:
		row("Where", remoteRef+" only, no local branch")
	}
	if x.Remote {
		if st, ok := s.stat[s.brPath]; ok && !st.Fetched.IsZero() {
			row("Fetched", when(st.Fetched)+faint.Render(" · remote side as of then"))
		} else {
			row("Fetched", "never · f fetches")
		}
	}
	row("Latest", when(x.Date))
	compare := false
	switch {
	case s.br.Main == "":
		row("Mainline", faint.Render("none found: no "+s.br.Remote+"/HEAD, main or master"))
	case x.Ref == s.br.Main:
		row("Mainline", "this is it: "+s.br.Main)
	default:
		compare = true
		vs := s.br.Main
		if x.Local && x.Remote {
			vs += faint.Render(" · comparing " + x.Ref)
		}
		row("Mainline", vs)
		switch {
		case x.Missing == 0 && x.Extra == 0:
			row("", "same as mainline")
		case x.Missing == 0:
			row("", "has all of mainline")
		default:
			row("", bold.Render(fmt.Sprintf("%d mainline %s missing", x.Missing, plural(x.Missing, "commit", "commits"))))
		}
		if x.Picked > 0 {
			row("", faint.Render(fmt.Sprintf("%d more %s here as cherry-picks, not counted", x.Picked, plural(x.Picked, "is", "are"))))
		}
	}
	if s.logErr != nil {
		b.WriteString("\nReading commits failed:\n" + s.logErr.Error())
		return b.String()
	}
	if s.logRef != x.Ref {
		return strings.TrimRight(b.String(), "\n")
	}
	list := func(title string, n int, cs []repo.Commit) {
		if n == 0 {
			return
		}
		b.WriteString("\n" + bold.Render(fmt.Sprintf("%s (%d)", title, n)) + "\n")
		for _, c := range cs {
			b.WriteString(commitLine(c) + "\n")
		}
		if n > len(cs) {
			b.WriteString(faint.Render(fmt.Sprintf("… and %d more", n-len(cs))) + "\n")
		}
	}
	if compare {
		list("Missing from "+x.Name, x.Missing, s.missing)
		list("Only on "+x.Name, x.Extra, s.extra)
	}
	if len(s.brHist) > 0 {
		b.WriteString("\n" + bold.Render("History") + faint.Render(" · L for all") + "\n")
		for _, c := range s.brHist {
			b.WriteString(commitLine(c.Commit) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (s *Shell) emptyHint() string {
	switch {
	case !s.opened:
		return ""
	case s.ws.DirectoryMode():
		return "No directories here."
	}
	return "This workspace is empty. a adds a directory."
}

// statusLine says what is open: a saved workspace, or a directory being
// browsed, with how many entries of each kind.
func (s *Shell) statusLine() string {
	if !s.opened {
		return ""
	}
	if s.moving {
		e, _ := s.list.Selected()
		return "Moving " + bold.Render(s.label(e)) + " · ↑↓ moves · enter keeps · esc puts back"
	}
	repos, plain, excluded, worktrees := 0, 0, 0, 0
	for _, e := range s.list.Items {
		switch {
		case e.Worktree:
			worktrees++
		case e.Excluded:
			excluded++
		case e.Kind == repo.Repo:
			repos++
		case e.Kind == repo.Plain:
			plain++
		}
	}
	counts := fmt.Sprintf("%d repos · %d plain", repos, plain)
	if worktrees > 0 {
		counts += fmt.Sprintf(" · %d %s", worktrees, plural(worktrees, "worktree", "worktrees"))
	}
	if excluded > 0 {
		counts += fmt.Sprintf(" · %d excluded", excluded)
	}
	if s.wtFilter != "" {
		counts = "worktree: " + bold.Render(s.wtFilter) + " · " + counts
	}
	if s.ws.Autofetch > 0 {
		counts += " · autofetch " + shortDur(s.ws.Autofetch)
	}
	line := s.ws.Name + " · " + counts
	if !s.ws.Saved() {
		line = "Browsing · " + counts + faint.Render(" · s saves as a workspace")
	}
	if s.held != nil {
		return "Fetches wait for an answer to git: f asks · " + line
	}
	if len(s.fetching) > 0 {
		line = fmt.Sprintf("%s Fetching %d/%d · ", spinner[s.frame%len(spinner)], s.fetchDone, s.fetchN) + line
	}
	return line
}

// EntryList is the workspace pane: one row per repository or directory.
type EntryList struct {
	widget.List[repo.Entry]
	shell *Shell
}

func (l *EntryList) Title() string {
	s := l.shell
	var title string
	switch {
	case !s.opened:
		return "Workspace"
	case s.ws.Saved():
		title = s.ws.Name
	default:
		title = "Browse " + shortPath(s.ws.Root)
	}
	if s.wtFilter != "" {
		return title + " · " + s.wtFilter
	}
	return title
}

func newEntryList(s *Shell) *EntryList {
	l := &EntryList{shell: s}
	l.Lines = 2
	l.Row = func(e repo.Entry, w int) string {
		var kind string
		switch {
		case e.Excluded:
			kind = "excluded"
		case e.Kind == repo.Plain:
			kind = "plain"
		case e.Kind == repo.Missing:
			kind = "missing"
		case e.Nested:
			kind = "nested"
		}
		name := s.label(e)
		if e.Worktree {
			name = s.worktreeRowName(e)
		}
		if sel, ok := s.list.Selected(); s.moving && ok && !e.Worktree && s.ws.Holder(e) == s.ws.Holder(sel) {
			name = "↕ " + name
		}
		if e.Excluded {
			name = faint.Render(name)
		}
		if e.Kind == repo.Repo && !e.Excluded {
			return s.repoRow(e, name, w)
		}
		if e.Worktree && e.Prunable {
			return widget.Line(name, bold.Render("gone"), w) + "\n    " + faint.Render("missing worktree")
		}
		return name + "\n  " + faint.Render(kind)
	}
	l.OnMove = func(_ *tui.Ctx, e repo.Entry) tea.Cmd {
		s.showDetails()
		var log tea.Cmd
		if e.Kind == repo.Repo {
			log = s.loadRepoLog(e.Path)
		}
		s.hRef = "HEAD"
		var view tea.Cmd
		switch s.mid {
		case "branches":
			view = s.loadBranches(false)
		case "history":
			view = s.loadHistory()
		case "files":
			root := e.Path
			if e.Kind == repo.Missing {
				root = ""
			}
			view = s.files.reset(root)
		case "stashes":
			view = s.loadStashes()
		}
		if s.mid != "branches" {
			s.stopCherry()
		}
		return tea.Batch(s.loadChanges(), view, log)
	}
	l.OnEnter = func(ctx *tui.Ctx, _ repo.Entry) tea.Cmd {
		ctx.Focus(s.mid)
		return nil
	}
	return l
}

type changeRow struct {
	header string
	c      repo.Change
}

// changeRows puts a header with a count above each kind of change.
func changeRows(cs []repo.Change) []changeRow {
	var rows []changeRow
	names := []string{"Conflicted", "Staged", "Unstaged", "Untracked"}
	for i, c := range cs {
		if i == 0 || cs[i-1].Kind != c.Kind {
			n := 0
			for _, d := range cs[i:] {
				if d.Kind == c.Kind {
					n++
				}
			}
			rows = append(rows, changeRow{header: fmt.Sprintf("%s (%d)", names[c.Kind], n)})
		}
		rows = append(rows, changeRow{c: c})
	}
	return rows
}

// HistoryList is the history view of the middle pane: commits newest first,
// each with its hash, subject, branch and tag names, and age.
type HistoryList struct {
	widget.List[repo.LogEntry]
	shell *Shell
}

func (l *HistoryList) Title() string {
	s := l.shell
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		return "History"
	}
	of := s.hRef
	if of == "HEAD" {
		of = branchName(s.stat[e.Path])
	}
	return s.label(e) + " · history of " + of
}

func newHistoryList(s *Shell) *HistoryList {
	l := &HistoryList{shell: s}
	l.Row = func(c repo.LogEntry, w int) string {
		text := faint.Render(c.Hash) + " " + c.Subject
		if c.Refs != "" {
			text += bold.Render(" (" + c.Refs + ")")
		}
		return widget.Line(text, faint.Render(ago(c.Date)), w)
	}
	l.OnMove = func(*tui.Ctx, repo.LogEntry) tea.Cmd {
		s.showDetails()
		return s.loadShown()
	}
	l.OnEnter = func(ctx *tui.Ctx, _ repo.LogEntry) tea.Cmd {
		ctx.Focus("details")
		return nil
	}
	return l
}

func (l *HistoryList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.FocusMsg:
		l.shell.lastList, l.shell.lastPane = "history", "history"
		l.shell.showDetails()
	case tea.KeyPressMsg:
		if ctx.Focused() && (m.String() == "esc" || m.String() == "h" || m.String() == "left") {
			ctx.Stop()
			ctx.Focus("entries")
			return nil
		}
		if ctx.Focused() && (m.String() == "p" || m.String() == "u" || m.String() == "x") {
			ctx.Stop()
			return l.shell.historyOp(ctx, m.String())
		}
	}
	return l.List.Update(ctx, msg)
}

func (l *HistoryList) Commands() []tui.CommandGroup {
	s := l.shell
	op := func(k string) func(*tui.Ctx) tea.Cmd {
		return func(ctx *tui.Ctx) tea.Cmd { return s.historyOp(ctx, k) }
	}
	return []tui.CommandGroup{{Name: "Commit", Commands: []tui.Command{
		{Label: "Cherry-pick onto the current branch…", Key: "p", Do: op("p")},
		{Label: "Revert (a new commit undoing it)…", Key: "u", Do: op("u")},
		{Label: "Reset the current branch to here…", Key: "x", Do: op("x")},
	}}}
}

// ChangeList is the changes view of the middle pane: the selected
// repository's work tree, by kind of change.
type ChangeList struct {
	widget.List[changeRow]
	shell *Shell
}

func (l *ChangeList) Title() string {
	if e, ok := l.shell.list.Selected(); ok && e.Kind == repo.Repo {
		return l.shell.label(e) + " · changes"
	}
	return "Changes"
}

func newChangeList(s *Shell) *ChangeList {
	l := &ChangeList{shell: s}
	l.Skip = func(r changeRow) bool { return r.header != "" }
	l.Row = func(r changeRow, w int) string {
		if r.header != "" {
			return bold.Render(r.header)
		}
		return widget.Line("  "+r.c.Path, faint.Render(codeWords[r.c.Code]), w)
	}
	l.OnMove = func(*tui.Ctx, changeRow) tea.Cmd {
		s.showDetails()
		return s.loadDiff()
	}
	l.OnEnter = func(ctx *tui.Ctx, _ changeRow) tea.Cmd {
		ctx.Focus("details")
		return nil
	}
	return l
}

func (l *ChangeList) Render(ctx *tui.Ctx, w, h int) string {
	if len(l.Items) == 0 && l.shell.chPath != "" && l.shell.chErr == nil {
		return faint.Render("Clean")
	}
	return l.List.Render(ctx, w, h)
}

func (l *ChangeList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.FocusMsg:
		l.shell.lastList, l.shell.lastPane = "changes", "changes"
		l.shell.showDetails()
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "esc", "h", "left":
			ctx.Stop()
			ctx.Focus("entries")
			return nil
		case "space":
			ctx.Stop()
			return l.shell.stageKey(ctx, m.String())
		case "d", "D":
			ctx.Stop()
			return l.shell.discard(ctx, m.String() == "D")
		}
	}
	return l.List.Update(ctx, msg)
}

// CommitBox is the commit popup: a one-line message, a description below
// it, and a footer for keys and the last error. Keys go to the field in use;
// Enter, Tab or Down leave the message, Up on the first line or Shift+Tab
// return to it.
type CommitBox struct {
	subject  widget.Input
	body     widget.TextArea
	inBody   bool
	title    string
	footHint string
	err      string
	submit   func(ctx *tui.Ctx, msg string) tea.Cmd
	cancel   func(ctx *tui.Ctx) tea.Cmd
}

func (b *CommitBox) Focusable() bool { return true }

func (b *CommitBox) Title() string { return b.title }

// Value is the full commit message: the message line, then the description
// after a blank line.
func (b *CommitBox) Value() string {
	subject := strings.TrimSpace(b.subject.Value())
	body := strings.TrimSpace(b.body.Value())
	if body == "" {
		return subject + "\n"
	}
	return subject + "\n\n" + body + "\n"
}

// Set splits a commit message into message line and description and starts
// in the first.
func (b *CommitBox) Set(msg string) {
	subject, body, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	b.subject.SetValue(strings.TrimSpace(subject))
	b.body.SetValue(strings.TrimSpace(body))
	b.inBody = false
}

func (b *CommitBox) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	k, isKey := msg.(tea.KeyPressMsg)
	if !ctx.Focused() || isKey && k.String() == "ctrl+c" {
		return nil
	}
	if isKey {
		ctx.Stop()
		switch key := k.String(); {
		case key == "ctrl+enter" || key == "ctrl+s":
			return b.submit(ctx, b.Value())
		case key == "esc":
			return b.cancel(ctx)
		case !b.inBody && (key == "enter" || key == "tab" || key == "down"):
			b.inBody = true
			return nil
		case b.inBody && key == "shift+tab":
			b.inBody = false
			return nil
		case b.inBody && key == "up":
			if row, _ := b.body.Cursor(); row == 0 {
				b.inBody = false
				return nil
			}
		}
	}
	if b.inBody {
		return b.body.Update(ctx, msg)
	}
	return b.subject.Update(ctx, msg)
}

// Render draws the field in use with its cursor and the other as plain
// text.
func (b *CommitBox) Render(ctx *tui.Ctx, w, h int) string {
	label := func(s string, on bool) string {
		if on {
			return bold.Render(s)
		}
		return faint.Render(s)
	}
	subject := faint.Render(b.subject.Placeholder)
	if v := b.subject.Value(); v != "" {
		subject = ansi.Truncate(v, w, "…")
	}
	if !b.inBody {
		subject = b.subject.Render(ctx, w, 1)
	}
	bodyH := max(1, h-5)
	var body string
	if b.inBody {
		body = b.body.Render(ctx, w, bodyH)
	} else if v := b.body.Value(); v != "" {
		lines := strings.Split(v, "\n")
		for i := range lines {
			lines[i] = ansi.Truncate(lines[i], w, "…")
		}
		body = strings.Join(lines[:min(len(lines), bodyH)], "\n")
	} else {
		body = faint.Render(ansi.Truncate(b.body.Placeholder, w, "…"))
	}
	hint := b.footHint
	if hint == "" {
		hint = "ctrl+enter commits · esc keeps the draft"
	}
	foot := faint.Render(hint)
	if n := len([]rune(strings.TrimSpace(b.subject.Value()))); n > 50 {
		foot = faint.Render(fmt.Sprintf("message %d chars, 50 is usual · ", n)) + foot
	}
	if b.err != "" {
		foot = bold.Render("Failed: ") + b.err
	}
	out := label("Message", !b.inBody) + "\n" + subject + "\n" + label("Description", b.inBody) + "\n" + body
	lines := strings.Count(out, "\n") + 1
	return out + strings.Repeat("\n", max(1, h-lines)) + ansi.Truncate(foot, w, "…")
}

func (b *CommitBox) Measure(maxW, maxH int) (int, int) { return min(maxW, 76), min(maxH, 16) }

// branchCols are a branch row's columns: where it is (local, remote, gone,
// or ↑↓ between the two), mainline commits missing (✓ for none), its own
// commits, age.
func (s *Shell) branchCols(x repo.Branch) [4]string {
	var where string
	switch {
	case x.Local && x.Remote:
		var parts []string
		if x.Ahead > 0 {
			parts = append(parts, fmt.Sprintf("↑%d", x.Ahead))
		}
		if x.Behind > 0 {
			parts = append(parts, bold.Render(fmt.Sprintf("↓%d", x.Behind)))
		}
		where = strings.Join(parts, " ")
	case x.Gone:
		where = faint.Render("gone")
	case x.Local && s.br.Remote != "":
		where = faint.Render("local")
	case x.Remote:
		where = faint.Render("remote")
	}
	var missing string
	switch {
	case s.br.Main == "":
	case x.Ref == s.br.Main:
		missing = faint.Render("mainline")
	case x.Missing == 0:
		missing = faint.Render("✓")
	default:
		missing = bold.Render(fmt.Sprintf("%d missing", x.Missing))
	}
	extra := ""
	if x.Extra > 0 && x.Ref != s.br.Main {
		extra = fmt.Sprintf("+%d", x.Extra)
	}
	return [4]string{where, missing, extra, faint.Render(ago(x.Date))}
}

// BranchList is the branches pane: the selected repository's remote
// branches against its mainline.
type BranchList struct {
	widget.List[repo.Branch]
	shell *Shell
}

func (l *BranchList) Title() string {
	if e, ok := l.shell.list.Selected(); ok && e.Kind == repo.Repo {
		return l.shell.label(e) + " · branches"
	}
	return "Branches"
}

func newBranchList(s *Shell) *BranchList {
	l := &BranchList{shell: s}
	// Row: * when checked out, the name (bold for environments), then
	// columns as wide as their widest value across the branches, so long
	// counts stay aligned.
	l.Row = func(x repo.Branch, w int) string {
		name := x.Name
		if x.Env {
			name = bold.Render(name)
		}
		if x.Current {
			name = "* " + name
		} else {
			name = "  " + name
		}
		var cols []string
		for i, c := range s.branchCols(x) {
			cols = append(cols, padLeft(c, s.brWidths[i]))
		}
		return widget.Line(name, strings.Join(cols, " "), w)
	}
	l.OnMove = func(*tui.Ctx, repo.Branch) tea.Cmd {
		s.showDetails()
		return s.loadLog()
	}
	l.OnEnter = func(ctx *tui.Ctx, _ repo.Branch) tea.Cmd {
		ctx.Focus("details")
		return nil
	}
	return l
}

func (l *BranchList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.FocusMsg:
		l.shell.lastList, l.shell.lastPane = "branches", "branches"
		l.shell.showDetails()
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "esc", "h", "left":
			ctx.Stop()
			ctx.Focus("entries")
			return nil
		case "space":
			ctx.Stop()
			return l.shell.switchBranch()
		case "d":
			ctx.Stop()
			return l.shell.deleteBranch(ctx)
		case "m", "R":
			ctx.Stop()
			return l.shell.mergeBranch(ctx, m.String() == "R")
		case "x":
			ctx.Stop()
			return l.shell.resetBranch(ctx)
		}
	}
	return l.List.Update(ctx, msg)
}

func (l *EntryList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tui.FocusMsg); ok {
		l.shell.lastList, l.shell.lastPane = "entries", "entries"
		l.shell.showDetails()
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && l.shell.moving && ctx.Focused() && k.String() != "ctrl+c" {
		ctx.Stop()
		return l.shell.moveKey(k.String())
	}
	return l.List.Update(ctx, msg)
}

type Details struct {
	widget.Viewport
	shell *Shell
}

func (d *Details) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tui.FocusMsg); ok {
		d.shell.lastPane = "details"
	}
	if e := d.shell.editing; e != nil {
		return e.ed.Update(ctx, msg)
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && ctx.Focused() && (k.String() == "esc" || k.String() == "h" || k.String() == "left") {
		ctx.Stop()
		ctx.Focus(d.shell.lastList)
		return nil
	}
	return d.Viewport.Update(ctx, msg)
}

func tree(s *Shell, pickFirst bool) *tui.Node {
	s.list = newEntryList(s)
	s.stat, s.statErr, s.repoLogs = map[string]repo.Status{}, map[string]error{}, map[string]repoLog{}
	s.fetching, s.fetchErr, s.tried = map[string]bool{}, map[string]error{}, map[string]time.Time{}
	s.brCache, s.brDirty, s.brRefined = map[string]repo.Branches{}, map[string]bool{}, map[string]bool{}
	s.worktrees = map[string][]repo.Worktree{}
	s.jobs = make(chan struct{}, gitJobs)
	s.branches = newBranchList(s)
	s.changes = newChangeList(s)
	s.history = newHistoryList(s)
	s.files = newFileTree(s)
	s.stashes = newStashList(s)
	s.expanded = map[int]int{}
	s.hRef = "HEAD"
	s.keepRow = -1
	s.drafts = map[string]string{}
	s.commit = &CommitBox{}
	s.commit.subject.Placeholder = "what the commit does"
	s.commit.body.Placeholder = "optional: why, and anything a reviewer should know"
	s.lastList, s.lastPane = "entries", "entries"
	det := &Details{shell: s}
	s.details = &det.Viewport
	s.details.Hang = gutterHang
	s.details.Fill = diffFill
	s.bar = &widget.StatusBar{ID: "status", HintsFor: shellHints, Line: s.statusLine,
		OnClose: func(ctx *tui.Ctx) { ctx.Focus(s.lastPane) }}

	s.picker = widget.NewMenu()
	s.picker.OnClose = func(ctx *tui.Ctx) {
		s.pickerBox.Style.Display = tui.DisplayNone
		ctx.Focus("entries")
	}
	s.picker.OnCancel = func(*tui.Ctx) tea.Cmd {
		if s.opened {
			return nil
		}
		return s.open(repo.Workspace{Root: s.cwd})
	}
	s.check = &widget.Checklist[string]{}
	s.popup = widget.NewPopupMenu("context")
	s.menu = widget.NewMenu()
	s.menu.OnClose = func(ctx *tui.Ctx) {
		s.menuBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.lastPane)
	}

	pane := tui.With(func(st *tui.Style) { st.Border = true; st.Padding = tui.Edges{Left: 1, Right: 1} })
	popup := func(title, id string, c tui.Component, shown bool) *tui.Node {
		return tui.El(c, tui.ID(id), tui.Title(title), tui.With(func(st *tui.Style) {
			st.Float, st.Border = true, true
			st.Padding = tui.Edges{Left: 1, Right: 1}
			if !shown {
				st.Display = tui.DisplayNone
			}
		}))
	}
	s.panes = [7]*tui.Node{
		tui.El(s.list, tui.ID("entries"), pane),
		tui.El(s.branches, tui.ID("branches"), pane),
		tui.El(s.changes, tui.ID("changes"), pane),
		tui.El(s.history, tui.ID("history"), pane),
		tui.El(s.files, tui.ID("files"), pane),
		tui.El(s.stashes, tui.ID("stashes"), pane),
		tui.El(det, tui.ID("details"), tui.Title("Details"), pane),
	}
	s.setMid("changes")
	s.commitBox = popup("Commit", "commit", s.commit, false)
	s.pickerBox = popup("Open", "picker", s.picker, pickFirst)
	s.checkBox = popup("Include nested repositories?", "nested", s.check, false)
	s.checkBox.Style.Width = tui.Pct(60)
	s.menuBox = popup("Commands", "menu", s.menu, false)
	s.dirs = &widget.DirPicker{
		Mark: func(p string) string {
			switch {
			case !s.ws.DirectoryMode() && slices.Contains(s.ws.Dirs, p):
				return "added"
			case repo.IsRepo(p):
				return "repo"
			}
			return ""
		},
		OnClose: func(ctx *tui.Ctx) {
			s.dirsBox.Style.Display = tui.DisplayNone
			ctx.Focus("entries")
		},
	}
	s.dirsBox = popup("", "dirs", s.dirs, false)
	s.shells = &ShellPane{shell: s, terms: map[string]*widget.Terminal{}}
	s.shellBox = tui.El(s.shells, tui.ID("shell"), tui.Title("Shell"), tui.With(func(st *tui.Style) {
		st.Border, st.Height = true, tui.C(shellRows)
	}))
	return tui.El(s, tui.Kids(
		tui.El(&tui.Box{}, tui.With(func(st *tui.Style) { st.Direction = tui.Row; st.Grow = 1 }), tui.Kids(s.panes[:]...)),
		s.shellBox,
		tui.El(s.bar, tui.ID("status"), tui.With(func(st *tui.Style) { st.Padding = tui.Edges{Left: 1, Right: 1} })),
		s.pickerBox, s.checkBox, s.menuBox, s.dirsBox, s.commitBox, s.popup.Node(),
	))
}

// cmd is a palette command that runs the same as its key.
func (s *Shell) cmd(label, key string) tui.Command {
	return tui.Command{Label: label, Key: key, Do: s.key(key)}
}

// Commands are the palette's global groups, shown after the focused pane's;
// the repository ones only while a repository is selected.
func (s *Shell) Commands() []tui.CommandGroup {
	gs := []tui.CommandGroup{
		s.repoCommands(),
		{Name: "View", Commands: []tui.Command{
			s.cmd("Changes", "c"),
			s.cmd("Branches", "b"),
			s.cmd("History", "L"),
			s.cmd("Files", "F"),
			s.cmd("Stashes", "S"),
			s.cmd("Diff form: whole file, changes only, +/-", "v"),
			s.cmd("Shell in this repository, or back from it", shellKey),
			{Label: "Hide the shell pane (shells keep running)", Do: s.key("hideshell")},
			{Label: "Close this repository's shell", Do: s.key("closeshell")},
		}},
		{Name: "Workspace", Commands: []tui.Command{
			s.cmd("Switch workspace", "w"),
			s.cmd("Refresh: rescan and fetch all", "r"),
			s.cmd("Autofetch…", "A"),
			s.cmd("Environment branches…", "E"),
			{Label: "Protected branches…", Do: func(ctx *tui.Ctx) tea.Cmd {
				s.bar.Ask(ctx, "Protected branches: ", "e.g. dev, test, prod; the mainline always is", strings.Join(s.ws.Protected, ", "), 0,
					func(_ *tui.Ctx, v string) tea.Cmd { return s.setProtected(v) })
				return nil
			}},
			s.cmd("Save as workspace", "s"),
			{Label: "Delete workspace…", Do: s.deleteWorkspace},
			s.cmd("Add directory", "a"),
			{Label: "Worktree filter…", Do: s.pickWorktreeFilter},
			{Label: "Clean merged branches in workspace", Do: s.key("cleanall")},
			s.cmd("Quit", "q"),
		}},
	}
	if len(gs[0].Commands) == 0 {
		return gs[1:]
	}
	return gs
}

// repoCommands act on the selected repository: in the palette everywhere,
// and in the repository list's own menu.
func (s *Shell) repoCommands() tui.CommandGroup {
	g := tui.CommandGroup{Name: "Repository"}
	e, ok := s.list.Selected()
	if !ok || e.Kind != repo.Repo {
		return g
	}
	st := s.stat[e.Path]
	if st.Doing != "" {
		g.Commands = append(g.Commands,
			s.cmd("Go on with the "+st.Doing, ">"),
			s.cmd("Abort the "+st.Doing+"…", "<"))
	}
	g.Commands = append(g.Commands,
		s.cmd("Fetch", "f"),
		s.cmd("Pull (fast-forward only)", "p"),
		s.cmd("Push", "P"),
		tui.Command{Label: "Force push (with lease)…", Do: s.key("forcepush")},
		tui.Command{Label: "Add remote…", Do: s.key("addremote")})
	if s.lastPane != "changes" {
		g.Commands = append(g.Commands,
			s.cmd("Stage all", "+"),
			s.cmd("Unstage all", "-"),
			tui.Command{Label: "Discard every change…", Do: s.key("discardall")})
	}
	commitLabel := "Commit…"
	if st.Doing != "" {
		commitLabel = "Continue " + st.Doing + " (with message)…"
	}
	g.Commands = append(g.Commands,
		s.cmd(commitLabel, "C"),
		tui.Command{Label: "Amend last commit…", Do: s.key("amend")})
	if st.Branch != "" {
		path := e.Path
		g.Commands = append(g.Commands,
			tui.Command{Label: "Reset " + st.Branch + " to…", Do: func(ctx *tui.Ctx) tea.Cmd { return s.pickReset(ctx, path) }},
			tui.Command{Label: "Rebase " + st.Branch + " onto…", Do: func(ctx *tui.Ctx) tea.Cmd { return s.pickRef(ctx, path, true) }},
			tui.Command{Label: "Merge into " + st.Branch + "…", Do: func(ctx *tui.Ctx) tea.Cmd { return s.pickRef(ctx, path, false) }})
	}
	parent := e.Path
	if e.Worktree {
		parent = e.Parent
	}
	extra := []tui.Command{
		s.cmd("New branch…", "n"),
		{Label: "New worktree…", Do: func(ctx *tui.Ctx) tea.Cmd { return s.addWorktree(ctx, parent) }},
	}
	if e.Worktree {
		extra = append(extra, s.cmd("Remove worktree…", "d"))
	}
	if len(s.worktrees[parent]) > 0 {
		extra = append(extra, tui.Command{Label: "Prune stale worktrees", Do: func(*tui.Ctx) tea.Cmd { return s.pruneWorktrees(parent) }})
	}
	extra = append(extra,
		s.cmd("Clean merged branches in this repo", "D"),
		s.cmd("Stash all changes", "z"),
		s.cmd("Pop latest stash", "Z"))
	return tui.CommandGroup{Name: g.Name, Commands: append(g.Commands, extra...)}
}

// pickRef asks which branch to rebase path's current branch onto, or to
// merge into it, in the palette's box: the upstream, the mainline and the
// rest as the branches view orders them, each the copy mergeBranch takes.
func (s *Shell) pickRef(ctx *tui.Ctx, path string, rebase bool) tea.Cmd {
	b, ok := s.brCache[path]
	if !ok || s.brDirty[path] {
		gctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var err error
		b, err = repo.ReadBranchesFast(gctx, path, s.ws.Envs)
		cancel()
		if err != nil {
			return s.bar.Say("Reading branches failed: " + err.Error())
		}
		s.brCache[path] = b
		delete(s.brDirty, path)
		delete(s.brRefined, path)
	}
	st := s.stat[path]
	title := "Merge into " + st.Branch
	if rebase {
		title = "Rebase " + st.Branch + " onto"
	}
	var items []widget.MenuItem
	add := func(ref, note string) {
		for _, it := range items {
			if it.Label == ref {
				return
			}
		}
		items = append(items, widget.MenuItem{Label: ref, Key: note, Do: func(ctx *tui.Ctx) tea.Cmd { return s.mergeRef(ctx, path, ref, rebase) }})
	}
	if st.Upstream != "" {
		add(st.Upstream, "upstream")
	}
	for _, x := range b.List {
		if x.Current {
			continue
		}
		ref := x.Ref
		if x.Local && (!x.Remote || x.Ahead > 0) {
			ref = x.Name
		}
		note := ""
		switch {
		case x.Ref == b.Main:
			note = "mainline"
		case x.Env:
			note = "environment"
		}
		add(ref, note)
	}
	if len(items) == 0 {
		return s.bar.Say("No other branch to take from")
	}
	s.menu.SetItems(items)
	s.menuBox.Title = title
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
	return nil
}

// diffCommands are offered wherever a diff is in the details.
func (s *Shell) diffCommands() tui.CommandGroup {
	return tui.CommandGroup{Name: "Diff", Commands: []tui.Command{
		s.cmd("Next change", "]"),
		s.cmd("Previous change", "["),
		s.cmd("Show more unchanged lines", "e"),
		s.cmd("Diff form: whole file, changes only, +/-", "v"),
	}}
}

// Commands for the selected entry: only those that apply to it.
func (l *EntryList) Commands() []tui.CommandGroup {
	s := l.shell
	e, ok := l.Selected()
	if !ok {
		return nil
	}
	if e.Worktree {
		return []tui.CommandGroup{s.repoCommands(), {Name: s.label(e), Commands: []tui.Command{
			s.cmd("Remove worktree…", "d"),
		}}}
	}
	var cs []tui.Command
	switch {
	case e.Nested || !s.ws.DirectoryMode():
		cs = append(cs, s.cmd("Remove from workspace", "d"))
	}
	if !s.ws.DirectoryMode() && len(s.ws.Dirs) > 1 {
		cs = append(cs, s.cmd("Reorder (move mode)", "M"))
	}
	if s.ws.DirectoryMode() && !e.Nested {
		cs = append(cs, s.cmd("Exclude or include", "x"))
	}
	if e.Kind == repo.Plain {
		cs = append(cs, s.cmd("git init plain directory", "i"))
	}
	return []tui.CommandGroup{s.repoCommands(), {Name: s.label(e), Commands: cs}}
}

func (l *ChangeList) Commands() []tui.CommandGroup {
	s := l.shell
	stage := func(k string) func(*tui.Ctx) tea.Cmd { return func(ctx *tui.Ctx) tea.Cmd { return s.stageKey(ctx, k) } }
	gs := []tui.CommandGroup{
		{Name: "Changes", Commands: []tui.Command{
			{Label: "Stage or unstage file", Key: "space", Do: stage("space")},
			{Label: "Stage all", Key: "+", Do: stage("+")},
			{Label: "Unstage all", Key: "-", Do: stage("-")},
			{Label: "Discard changes to file…", Key: "d", Do: func(ctx *tui.Ctx) tea.Cmd { return s.discard(ctx, false) }},
			{Label: "Discard every change…", Key: "D", Do: func(ctx *tui.Ctx) tea.Cmd { return s.discard(ctx, true) }},
		}},
		s.diffCommands(),
	}
	if r, ok := l.Selected(); ok && r.header == "" && r.c.Kind == repo.Conflicted {
		gs = append([]tui.CommandGroup{s.conflictCommands()}, gs...)
	}
	return gs
}

func (l *BranchList) Commands() []tui.CommandGroup {
	s := l.shell
	return []tui.CommandGroup{{Name: "Branches", Commands: []tui.Command{
		{Label: "Switch to branch", Key: "space", Do: func(*tui.Ctx) tea.Cmd { return s.switchBranch() }},
		s.cmd("New branch from this one…", "n"),
		{Label: "Delete branch", Key: "d", Do: s.deleteBranch},
		{Label: "Merge into the current branch…", Key: "m", Do: func(ctx *tui.Ctx) tea.Cmd { return s.mergeBranch(ctx, false) }},
		{Label: "Rebase the current branch onto this…", Key: "R", Do: func(ctx *tui.Ctx) tea.Cmd { return s.mergeBranch(ctx, true) }},
		{Label: "Reset the current branch to this…", Key: "x", Do: s.resetBranch},
		s.cmd("History of this branch", "L"),
	}}}
}

func (t *FileTree) Commands() []tui.CommandGroup {
	gs := []tui.CommandGroup{{Name: "Files", Commands: []tui.Command{
		{Label: "Open or close folder", Key: "space", Do: func(*tui.Ctx) tea.Cmd {
			if n, ok := t.Selected(); ok {
				t.Toggle(n)
			}
			return nil
		}},
	}}}
	if t.shown.diff {
		gs = append(gs, t.shell.diffCommands())
	}
	return gs
}

// Render draws the open file while editing, else the details.
func (d *Details) Render(ctx *tui.Ctx, w, h int) string {
	if e := d.shell.editing; e != nil {
		return e.ed.Render(ctx, w, h)
	}
	return d.Viewport.Render(ctx, w, h)
}

func (d *Details) Scroll() (offset, visible, total int) {
	if e := d.shell.editing; e != nil {
		return e.ed.Scroll()
	}
	return d.Viewport.Scroll()
}

func (d *Details) Title() string {
	if d.shell.editing != nil {
		return d.shell.editTitle()
	}
	return ""
}

func (d *Details) Commands() []tui.CommandGroup {
	if d.shell.editing != nil {
		return append(d.shell.editing.ed.Commands(), tui.CommandGroup{Name: "File", Commands: []tui.Command{
			{Label: "Save", Key: "ctrl+s", Do: func(ctx *tui.Ctx) tea.Cmd { return d.shell.saveEdit(ctx, nil) }},
			{Label: "Close the editor", Key: "esc", Do: func(ctx *tui.Ctx) tea.Cmd { return d.shell.closeEdit(ctx) }},
		}})
	}
	if r, ok := d.shell.changes.Selected(); d.shell.lastList == "changes" && ok && r.header == "" && r.c.Kind == repo.Conflicted {
		return []tui.CommandGroup{d.shell.conflictCommands(), d.shell.diffCommands()}
	}
	if d.shell.lastList == "changes" || d.shell.lastList == "files" && d.shell.files.shown.diff {
		return []tui.CommandGroup{d.shell.diffCommands()}
	}
	return nil
}

func (s *Shell) key(k string) func(*tui.Ctx) tea.Cmd {
	return func(ctx *tui.Ctx) tea.Cmd {
		cmd, _ := s.act(ctx, k)
		return cmd
	}
}

// Init opens what the command line named. Otherwise the picker, already
// visible, is filled on startMsg: filling it needs a Ctx, which Init lacks.
func (s *Shell) Init() tea.Cmd {
	if s.start != nil {
		return tea.Batch(s.start, tick())
	}
	return tea.Batch(func() tea.Msg { return startMsg{} }, tick())
}

type startMsg struct{}

func main() {
	if mark := os.Getenv(repo.AskPassEnv); mark != "" {
		askPass(mark)
	}
	cfgPath := flag.String("config", "", "workspaces file (default: user config dir, tui/gitt.yaml)")
	name := flag.String("w", "", "open the saved workspace with this name")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: gitt [-config file] [-w workspace | DIR]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*cfgPath, *name, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// askPass is gitt run by ssh or git as their askpass program (repo.AskPass):
// it records the question for the gitt that started git, and fails, so the
// question is never answered behind the user's back.
func askPass(mark string) {
	if f, err := os.OpenFile(mark, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
		f.Close()
	}
	os.Exit(1)
}

func run(cfgPath, name, dir string) error {
	if exe, err := os.Executable(); err == nil {
		repo.AskPass = exe
	}
	s, err := setup(cfgPath, name, dir)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(tui.New(tree(s, s.start == nil))).Run()
	s.shells.closeAll()
	return err
}

// setup loads the config and decides what opens first: a named workspace, a
// directory, or (start nil) the picker.
func setup(cfgPath, name, dir string) (*Shell, error) {
	if cfgPath == "" {
		p, err := repo.DefaultConfigPath()
		if err != nil {
			return nil, err
		}
		cfgPath = p
	}
	cfg, err := repo.LoadConfig(cfgPath)
	if err != nil {
		return nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	s := &Shell{cfgPath: cfgPath, cfg: cfg, cwd: cwd}
	switch {
	case name != "":
		ws, ok := cfg.Find(name)
		if !ok {
			return nil, fmt.Errorf("no workspace called %q in %s", name, cfgPath)
		}
		s.start = s.open(ws)
	case dir != "":
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		s.start = s.open(repo.Workspace{Root: abs})
	}
	return s, nil
}
