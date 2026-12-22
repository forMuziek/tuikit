// Command plan is a personal planner and chore calendar with flexible schedules.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"tui"
	"tui/plan"
	"tui/widget"
)

var (
	faint        = lipgloss.NewStyle().Faint(true)
	bold         = lipgloss.NewStyle().Bold(true)
	strike       = lipgloss.NewStyle().Faint(true).Strikethrough(true)
	redStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	greenStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	yellowStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	blueStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	magentaStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	cyanStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	todayStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	colorNames   = []string{"none", "red", "green", "yellow", "blue", "magenta", "cyan"}
)

func tint(slot int, s string) string {
	if slot <= 0 || slot >= len(colorNames) {
		return s
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(strconv.Itoa(slot))).Render(s)
}

type viewMode int

const (
	viewWeek viewMode = iota
	viewDay
	viewMonth
	viewItems
)

type tickMsg struct{}

type Shell struct {
	st          *plan.Store
	nowFn       func() time.Time
	today       plan.Date
	mode        viewMode
	anchor      plan.Date
	sliding     bool
	filter      string
	showGame    bool
	items       []plan.Item
	completions []plan.Completion
	window      plan.Window
	stats       plan.Stats
	lastPane    string

	agenda      *AgendaView
	agendaNode  *tui.Node
	itemsView   *ItemsView
	itemsNode   *tui.Node
	side        *SideView
	sideNode    *tui.Node
	month       *MonthView
	monthNode   *tui.Node
	dayList     *DayList
	dayListNode *tui.Node
	mainBox     *tui.Node
	monthBox    *tui.Node
	bar         *widget.StatusBar
	menu        *widget.Menu
	menuBox     *tui.Node
	dialog      *ItemDialog
	dialogNode  *tui.Node
	popup       *widget.PopupMenu
}

func newShell(st *plan.Store, nowFn func() time.Time) *Shell {
	if nowFn == nil {
		nowFn = time.Now
	}
	today := plan.DateOf(nowFn())
	showGame := true
	if v, err := st.Setting("gamification"); err == nil && v == "off" {
		showGame = false
	}
	return &Shell{
		st:       st,
		nowFn:    nowFn,
		today:    today,
		mode:     viewWeek,
		anchor:   today.AddDays(-1),
		sliding:  true,
		showGame: showGame,
		lastPane: "agenda",
	}
}

func (s *Shell) Init() tea.Cmd {
	return tea.Tick(time.Minute, func(time.Time) tea.Msg { return tickMsg{} })
}

func (*Shell) Render(*tui.Ctx, int, int) string { return "" }

func (s *Shell) reload() {
	if items, err := s.st.Items(); err == nil {
		s.items = items
	}
	if comps, err := s.st.Completions(); err == nil {
		s.completions = comps
	}
	s.stats = plan.ComputeStats(s.completions, s.today)
	s.rebuildWindow()
	s.syncDayList()
}

func (s *Shell) windowRange() (plan.Date, plan.Date) {
	switch s.mode {
	case viewDay:
		return s.anchor, s.anchor
	case viewMonth:
		return s.month.GridRange()
	default:
		return s.anchor, s.anchor.AddDays(7)
	}
}

func (s *Shell) rebuildWindow() {
	start, end := s.windowRange()
	s.window = plan.BuildWindow(s.items, s.completions, start, end, s.today)
	s.agenda.Rebuild(s.window, s.mode, s.filter)
	s.itemsView.Rebuild(s.items, s.filter)
}

func (s *Shell) syncDayList() {
	cur := s.month.Cursor()
	var entries []plan.Entry
	for _, day := range s.window.Days {
		if day.Date.Equal(cur) {
			entries = day.Entries
			break
		}
	}
	s.dayList.SetDay(cur, entries, s.filter)
}

func (s *Shell) rememberFocus(ctx *tui.Ctx) {
	switch id := ctx.FocusedID(); id {
	case "agenda", "items", "month", "daylist":
		s.lastPane = id
	}
}

func (s *Shell) Arrange(ctx *tui.Ctx, w, _ int) {
	s.rememberFocus(ctx)
	if s.mode == viewMonth {
		s.mainBox.Style.Display = tui.DisplayNone
		s.monthBox.Style.Display = tui.DisplayFlex
		if w >= 100 {
			s.monthBox.Style.Direction = tui.Row
		} else {
			s.monthBox.Style.Direction = tui.Column
		}
		return
	}
	s.monthBox.Style.Display = tui.DisplayNone
	s.mainBox.Style.Display = tui.DisplayFlex
	activePane := s.agendaNode
	if s.mode == viewItems {
		s.agendaNode.Style.Display = tui.DisplayNone
		s.itemsNode.Style.Display = tui.DisplayFlex
		activePane = s.itemsNode
	} else {
		s.itemsNode.Style.Display = tui.DisplayNone
		s.agendaNode.Style.Display = tui.DisplayFlex
	}
	if w >= 105 {
		s.sideNode.Style.Display = tui.DisplayFlex
		activePane.Style.Grow = 3
		s.sideNode.Style.Grow = 2
	} else {
		s.sideNode.Style.Display = tui.DisplayNone
		activePane.Style.Grow = 1
	}
}

func (s *Shell) setMode(ctx *tui.Ctx, mode viewMode, target plan.Date) tea.Cmd {
	s.mode = mode
	switch mode {
	case viewDay:
		s.sliding = false
		if target.IsZero() {
			target = s.today
		}
		s.anchor = target
		s.mainBox.Style.Display = tui.DisplayFlex
		s.monthBox.Style.Display = tui.DisplayNone
		s.agendaNode.Style.Display = tui.DisplayFlex
		s.itemsNode.Style.Display = tui.DisplayNone
		s.lastPane = "agenda"
		ctx.Focus("agenda")
	case viewWeek:
		if target.IsZero() {
			s.sliding = true
			s.anchor = s.today.AddDays(-1)
		} else {
			s.sliding = false
			s.anchor = target
		}
		s.mainBox.Style.Display = tui.DisplayFlex
		s.monthBox.Style.Display = tui.DisplayNone
		s.agendaNode.Style.Display = tui.DisplayFlex
		s.itemsNode.Style.Display = tui.DisplayNone
		s.lastPane = "agenda"
		ctx.Focus("agenda")
	case viewItems:
		s.sliding = false
		s.mainBox.Style.Display = tui.DisplayFlex
		s.monthBox.Style.Display = tui.DisplayNone
		s.agendaNode.Style.Display = tui.DisplayNone
		s.itemsNode.Style.Display = tui.DisplayFlex
		s.lastPane = "items"
		ctx.Focus("items")
	case viewMonth:
		s.sliding = false
		if target.IsZero() {
			target = s.today
		}
		s.anchor = plan.NewDate(target.Year, target.Month, 1)
		s.month.SetMonth(target)
		s.mainBox.Style.Display = tui.DisplayNone
		s.monthBox.Style.Display = tui.DisplayFlex
		s.lastPane = "month"
		ctx.Focus("month")
	}
	s.rebuildWindow()
	if mode == viewWeek {
		if target.IsZero() {
			s.agenda.SelectDate(s.today)
		} else {
			s.agenda.SelectDate(target)
		}
	}
	s.syncDayList()
	return nil
}

func (s *Shell) stepPeriod(dir int) {
	switch s.mode {
	case viewDay:
		s.anchor = s.anchor.AddDays(dir)
		s.rebuildWindow()
	case viewWeek:
		prevDate := s.agenda.SelectedDate(plan.Date{})
		s.sliding = false
		s.anchor = s.anchor.AddDays(dir * 7)
		s.rebuildWindow()
		if !prevDate.IsZero() {
			s.agenda.SelectDate(prevDate.AddDays(dir * 7))
		}
	case viewMonth:
		s.month.stepMonth(dir)
	}
}

func (s *Shell) snapToday(ctx *tui.Ctx) tea.Cmd {
	switch s.mode {
	case viewDay:
		return s.setMode(ctx, viewDay, s.today)
	case viewMonth:
		return s.setMode(ctx, viewMonth, s.today)
	default:
		return s.setMode(ctx, viewWeek, plan.Date{})
	}
}

func (s *Shell) selectedDate() plan.Date {
	switch s.mode {
	case viewMonth:
		return s.month.Cursor()
	case viewItems:
		return s.today
	}
	return s.agenda.SelectedDate(s.today)
}

func (s *Shell) selectedEntry() (plan.Entry, bool) {
	switch s.mode {
	case viewMonth:
		return s.dayList.Selected()
	case viewItems:
		return s.itemsView.SelectedEntry()
	}
	return s.agenda.SelectedEntry()
}

func (s *Shell) openAdd(ctx *tui.Ctx) {
	s.openAddOn(ctx, s.selectedDate())
}

func (s *Shell) openAddOn(ctx *tui.Ctx, ref plan.Date) {
	if ref.IsZero() {
		ref = s.today
	}
	s.rememberFocus(ctx)
	s.dialog.OpenNew(ref, s.today)
	s.dialogNode.Style.Display = tui.DisplayFlex
	ctx.Focus("dialog")
}

func (s *Shell) openEdit(ctx *tui.Ctx, it plan.Item) {
	s.rememberFocus(ctx)
	s.dialog.OpenEdit(it, s.today)
	s.dialogNode.Style.Display = tui.DisplayFlex
	ctx.Focus("dialog")
}

func (s *Shell) confirmDelete(ctx *tui.Ctx, it plan.Item) {
	s.rememberFocus(ctx)
	s.bar.Confirm(ctx, "Delete "+it.Title+"?", func(*tui.Ctx) tea.Cmd {
		if err := s.st.DeleteItem(it.ID); err != nil {
			return s.bar.Say("Delete failed: " + err.Error())
		}
		s.reload()
		return s.bar.Say("Deleted " + it.Title)
	})
}

func (s *Shell) toggleEntry(_ *tui.Ctx, e plan.Entry) tea.Cmd {
	if e.Item.ID == 0 {
		return nil
	}
	if e.Item.Kind.IsEvent() {
		return s.bar.Say(e.Item.Title + " is an event (e to edit)")
	}
	if e.Completion.ID != 0 {
		if err := s.st.Uncomplete(e.Completion.ID); err != nil {
			return s.bar.Say("Undo failed: " + err.Error())
		}
		s.reload()
		return s.bar.Say("Undid " + e.Item.Title)
	}
	prevLv := s.stats.Level
	comp, err := s.st.Complete(e.Item, e.Scheduled, s.today, false)
	if err != nil {
		return s.bar.Say("Failed: " + err.Error())
	}
	s.reload()
	var parts []string
	if !e.Scheduled.IsZero() {
		d := s.today.DaysSince(e.Scheduled)
		switch {
		case d < 0:
			parts = append(parts, fmt.Sprintf("%dd early", -d))
		case d > 0:
			parts = append(parts, fmt.Sprintf("%dd late", d))
		}
	}
	var suffix string
	if s.showGame && comp.XP > 0 {
		extra := ""
		if len(parts) > 0 {
			extra = ", " + strings.Join(parts, ", ")
		}
		suffix = fmt.Sprintf(" (+%d XP%s)", comp.XP, extra)
		if s.stats.Level > prevLv {
			suffix += fmt.Sprintf(" ★ Level %d!", s.stats.Level)
		}
	} else if len(parts) > 0 {
		suffix = " (" + strings.Join(parts, ", ") + ")"
	}
	return s.bar.Say("✓ " + e.Item.Title + suffix)
}

func (s *Shell) skipEntry(_ *tui.Ctx, e plan.Entry) tea.Cmd {
	if e.Item.ID == 0 || e.Item.Kind.IsEvent() {
		return nil
	}
	if e.Item.Rule.Freq == plan.FreqAnytime && e.Completion.ID == 0 {
		return s.bar.Say(e.Item.Title + " is as-needed (space to log)")
	}
	if e.Completion.ID != 0 && e.Completion.Skipped {
		if err := s.st.Uncomplete(e.Completion.ID); err != nil {
			return s.bar.Say("Failed: " + err.Error())
		}
		s.reload()
		return s.bar.Say("Unskipped " + e.Item.Title)
	}
	if _, err := s.st.Complete(e.Item, e.Scheduled, s.today, true); err != nil {
		return s.bar.Say("Skip failed: " + err.Error())
	}
	s.reload()
	return s.bar.Say("Skipped " + e.Item.Title)
}

func (s *Shell) toggleGamification() tea.Cmd {
	s.showGame = !s.showGame
	val := "off"
	note := "Gamification hidden"
	if s.showGame {
		val = "on"
		note = "Gamification on"
	}
	_ = s.st.SetSetting("gamification", val)
	return s.bar.Say(note)
}

func (s *Shell) askFilter(ctx *tui.Ctx) {
	s.rememberFocus(ctx)
	s.bar.Ask(ctx, "Filter: ", "title, category, or schedule", s.filter, 0, func(_ *tui.Ctx, v string) tea.Cmd {
		s.filter = v
		s.rebuildWindow()
		s.syncDayList()
		return nil
	})
}

func (s *Shell) openPalette(ctx *tui.Ctx) {
	s.rememberFocus(ctx)
	s.menu.SetGroups(ctx.Commands())
	s.menuBox.Style.Display = tui.DisplayFlex
	ctx.Focus("menu")
}

func (s *Shell) Commands() []tui.CommandGroup {
	return []tui.CommandGroup{{
		Name: "Planner",
		Commands: []tui.Command{
			{Label: "Day view", Key: "1", Do: func(ctx *tui.Ctx) tea.Cmd { return s.setMode(ctx, viewDay, s.today) }},
			{Label: "Week view (sliding)", Key: "2", Do: func(ctx *tui.Ctx) tea.Cmd { return s.setMode(ctx, viewWeek, plan.Date{}) }},
			{Label: "Month view", Key: "3", Do: func(ctx *tui.Ctx) tea.Cmd { return s.setMode(ctx, viewMonth, s.today) }},
			{Label: "All items list", Key: "4", Do: func(ctx *tui.Ctx) tea.Cmd { return s.setMode(ctx, viewItems, s.today) }},
			{Label: "Jump to today", Key: "t", Do: func(ctx *tui.Ctx) tea.Cmd { return s.snapToday(ctx) }},
			{Label: "Previous period", Key: "[", Do: func(*tui.Ctx) tea.Cmd { s.stepPeriod(-1); return nil }},
			{Label: "Next period", Key: "]", Do: func(*tui.Ctx) tea.Cmd { s.stepPeriod(1); return nil }},
			{Label: "Add item…", Key: "a", Do: func(ctx *tui.Ctx) tea.Cmd { s.openAdd(ctx); return nil }},
			{Label: "Filter items…", Key: "/", Do: func(ctx *tui.Ctx) tea.Cmd { s.askFilter(ctx); return nil }},
			{Label: "Toggle gamification", Key: "g", Do: func(*tui.Ctx) tea.Cmd { return s.toggleGamification() }},
			{Label: "Load Latvia holidays", Do: func(*tui.Ctx) tea.Cmd {
				n, err := s.st.SeedHolidays(plan.LatviaHolidays())
				if err != nil {
					return s.bar.Say("Failed: " + err.Error())
				}
				s.reload()
				if n == 0 {
					return s.bar.Say("Latvia holidays already loaded")
				}
				return s.bar.Say(fmt.Sprintf("Added %d Latvia holidays", n))
			}},
			{Label: "Quit", Key: "q", Do: func(*tui.Ctx) tea.Cmd { return tea.Quit }},
		},
	}}
}

func (s *Shell) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.ContextMenu:
		return s.popup.Open(ctx, m)
	case tickMsg:
		nowToday := plan.DateOf(s.nowFn())
		if !nowToday.Equal(s.today) {
			s.today = nowToday
			if s.mode == viewWeek && s.sliding {
				s.anchor = s.today.AddDays(-1)
			}
			s.stats = plan.ComputeStats(s.completions, s.today)
			s.rebuildWindow()
			s.syncDayList()
		}
		return tea.Tick(time.Minute, func(time.Time) tea.Msg { return tickMsg{} })
	case tea.KeyPressMsg:
		switch ctx.FocusedID() {
		case "status", "menu", "dialog", "context":
			return nil
		}
		switch m.String() {
		case "q":
			return tea.Quit
		case "1":
			ctx.Stop()
			return s.setMode(ctx, viewDay, s.today)
		case "2":
			ctx.Stop()
			return s.setMode(ctx, viewWeek, plan.Date{})
		case "3":
			ctx.Stop()
			return s.setMode(ctx, viewMonth, s.today)
		case "4":
			ctx.Stop()
			return s.setMode(ctx, viewItems, s.today)
		case "[", "<":
			ctx.Stop()
			s.stepPeriod(-1)
			return nil
		case "]", ">":
			ctx.Stop()
			s.stepPeriod(1)
			return nil
		case "t":
			ctx.Stop()
			return s.snapToday(ctx)
		case "a":
			ctx.Stop()
			s.openAdd(ctx)
			return nil
		case "e":
			if e, ok := s.selectedEntry(); ok {
				ctx.Stop()
				s.openEdit(ctx, e.Item)
				return nil
			}
		case "d":
			if e, ok := s.selectedEntry(); ok {
				ctx.Stop()
				s.confirmDelete(ctx, e.Item)
				return nil
			}
		case "/":
			ctx.Stop()
			s.askFilter(ctx)
			return nil
		case "esc":
			if s.filter != "" {
				ctx.Stop()
				s.filter = ""
				s.rebuildWindow()
				s.syncDayList()
				return s.bar.Say("Filter cleared")
			}
		case "g":
			ctx.Stop()
			return s.toggleGamification()
		case "ctrl+p", "?":
			ctx.Stop()
			s.openPalette(ctx)
			return nil
		}
	}
	return nil
}

func (s *Shell) statusLine() string {
	var base string
	if s.showGame {
		base = fmt.Sprintf("Lv %d · %d/%d XP · %d done today", s.stats.Level, s.stats.LevelXP, s.stats.LevelNeed, s.stats.DoneToday)
	} else {
		base = fmt.Sprintf("%d done today", s.stats.DoneToday)
	}
	if s.filter != "" {
		base += faint.Render(" · filter: " + s.filter)
	}
	return base
}

func (s *Shell) hints(ctx *tui.Ctx) string {
	switch s.mode {
	case viewMonth:
		if ctx.FocusedID() == "daylist" {
			return "space done · s skip · a add · e edit · d del · tab calendar · ctrl+p commands · q quit"
		}
		return "arrows/hjkl day · enter open day · [/] month · t today · a add · tab items · ctrl+p commands · q quit"
	case viewItems:
		return "enter/e edit · d del · a add · / filter · 1/2/3/4 view · ctrl+p commands · q quit"
	}
	return "space done · s skip · a add · e edit · d del · ←/→ step · 1/2/3/4 view · / filter · ctrl+p commands · q quit"
}

func tree(s *Shell) *tui.Node {
	s.agenda = newAgendaView(s)
	s.itemsView = newItemsView(s)
	s.side = &SideView{shell: s}
	s.month = newMonthView(s, s.today)
	s.dayList = newDayList(s)
	s.popup = widget.NewPopupMenu("context")

	s.bar = &widget.StatusBar{
		ID:       "status",
		HintsFor: s.hints,
		Line:     s.statusLine,
		OnClose:  func(ctx *tui.Ctx) { ctx.Focus(s.lastPane) },
	}
	s.menu = widget.NewMenu()
	s.menu.OnClose = func(ctx *tui.Ctx) {
		s.menuBox.Style.Display = tui.DisplayNone
		ctx.Focus(s.lastPane)
	}

	s.dialog = newItemDialog()
	s.dialog.OnSave = func(ctx *tui.Ctx, it plan.Item) tea.Cmd {
		isNew := it.ID == 0
		saved, err := s.st.SaveItem(it)
		if err != nil {
			s.dialog.saveErr = err.Error()
			return nil
		}
		s.dialogNode.Style.Display = tui.DisplayNone
		ctx.Focus(s.lastPane)
		s.reload()
		if isNew {
			return s.bar.Say("Added " + saved.Title)
		}
		return s.bar.Say("Saved " + saved.Title)
	}
	s.dialog.OnCancel = func(ctx *tui.Ctx) tea.Cmd {
		s.dialogNode.Style.Display = tui.DisplayNone
		ctx.Focus(s.lastPane)
		return nil
	}

	pane := func(grow int) tui.Option {
		return tui.With(func(st *tui.Style) {
			st.Border, st.Grow = true, grow
			st.Padding = tui.Edges{Left: 1, Right: 1}
		})
	}
	floatBox := func(title, id string, c tui.Component) *tui.Node {
		return tui.El(c, tui.ID(id), tui.Title(title), tui.With(func(st *tui.Style) {
			st.Float, st.Border, st.Display = true, true, tui.DisplayNone
			st.Padding = tui.Edges{Left: 1, Right: 1}
		}))
	}

	s.agendaNode = tui.El(s.agenda, tui.ID("agenda"), pane(3))
	s.itemsNode = tui.El(s.itemsView, tui.ID("items"), pane(3), tui.With(func(st *tui.Style) {
		st.Display = tui.DisplayNone
	}))
	s.sideNode = tui.El(s.side, tui.ID("side"), pane(2))
	s.monthNode = tui.El(s.month, tui.ID("month"), pane(3))
	s.dayListNode = tui.El(s.dayList, tui.ID("daylist"), pane(2))

	s.mainBox = tui.El(&tui.Box{}, tui.With(func(st *tui.Style) {
		st.Direction, st.Grow = tui.Row, 1
	}), tui.Kids(s.agendaNode, s.itemsNode, s.sideNode))
	s.monthBox = tui.El(&tui.Box{}, tui.With(func(st *tui.Style) {
		st.Direction, st.Grow, st.Display = tui.Row, 1, tui.DisplayNone
	}), tui.Kids(s.monthNode, s.dayListNode))

	s.menuBox = floatBox("Commands", "menu", s.menu)
	s.dialogNode = floatBox("Item", "dialog", s.dialog)

	s.reload()

	return tui.El(s, tui.Kids(
		s.mainBox,
		s.monthBox,
		tui.El(s.bar, tui.ID("status"), tui.With(func(st *tui.Style) {
			st.Padding = tui.Edges{Left: 1, Right: 1}
		})),
		s.menuBox,
		s.dialogNode,
		s.popup.Node(),
	))
}

func defaultDB() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "plan.db"
	}
	return filepath.Join(dir, "tui", "plan.db")
}

func main() {
	db := flag.String("db", defaultDB(), "database file")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: plan [-db file]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := os.MkdirAll(filepath.Dir(*db), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	st, err := plan.Open(*db)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer st.Close()
	if err := st.EnsureDefaultHolidays(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	s := newShell(st, nil)
	if _, err := tea.NewProgram(tui.New(tree(s))).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
