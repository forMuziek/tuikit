package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/plan"
)

func run(m tea.Model, msg tea.Msg) tea.Model {
	queue := []tea.Msg{msg}
	for len(queue) > 0 {
		var cmd tea.Cmd
		m, cmd = m.Update(queue[0])
		queue = append(queue[1:], drain(cmd)...)
	}
	return m
}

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
	case <-time.After(100 * time.Millisecond):
		return nil
	}
}

func keyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func typeText(m tea.Model, s string) tea.Model {
	for _, r := range s {
		m = run(m, keyRune(r))
	}
	return m
}

func TestPlanApp(t *testing.T) {
	st, err := plan.Open(filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fixedNow := func() time.Time {
		return time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	}
	app := tui.New(tree(newShell(st, fixedNow)))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}

	w, h := 120, 36
	m = run(m, tea.WindowSizeMsg{Width: w, Height: h})

	screen := func(step string, msgs ...tea.Msg) string {
		for _, msg := range msgs {
			m = run(m, msg)
		}
		out := ansi.Strip(m.View().Content)
		if gw, gh := lipgloss.Width(out), lipgloss.Height(out); gw != w || gh != h {
			t.Errorf("%s: size %dx%d, want %dx%d", step, gw, gh, w, h)
		}
		t.Logf("%s:\n%s", step, out)
		return out
	}
	expect := func(out, step string, want bool, sub string) {
		if strings.Contains(out, sub) != want {
			t.Errorf("%s: contains %q = %v, want %v", step, sub, !want, want)
		}
	}

	// 1. Default sliding Week view (yesterday .. today+6) starts focused on Today + gamification side pane.
	out := screen("initial week")
	expect(out, "initial week", true, "Week · Sun 29 Nov – Sun 06 Dec")
	expect(out, "initial week", true, "Sun 29 Nov · Yesterday")
	expect(out, "initial week", true, "Mon 30 Nov · Today")
	if strings.Count(out, "Mon 30 Nov · Today") < 2 {
		t.Errorf("initial week: expected initial focus on Today (headline + SideView):\n%s", out)
	}
	expect(out, "initial week", true, "Sun 06 Dec")
	expect(out, "initial week", true, "Lv 1")
	expect(out, "initial week", true, "4w activity:")

	// Narrow width hides side panel without clipping.
	w, h = 75, 24
	out = screen("narrow week", tea.WindowSizeMsg{Width: w, Height: h})
	expect(out, "narrow week", true, "Week · Sun 29 Nov – Sun 06 Dec")
	expect(out, "narrow week", false, "4w activity:")

	w, h = 120, 36
	m = run(m, tea.WindowSizeMsg{Width: w, Height: h})

	// 2. View switching (Day, Month) & stepping.
	out = screen("day view", keyRune('1'))
	expect(out, "day view", true, "Day · Mon 30 Nov · Today")
	out = screen("day forward", keyRune(']'))
	expect(out, "day forward", true, "Day · Tue 01 Dec · Tomorrow")
	out = screen("day snap today", keyRune('t'))
	expect(out, "day snap today", true, "Day · Mon 30 Nov · Today")

	out = screen("month view", keyRune('3'))
	expect(out, "month view", true, "November 2026")
	expect(out, "month view", true, "Mon")
	expect(out, "month view", true, "Sun")
	out = screen("month next", keyRune(']'))
	expect(out, "month next", true, "December 2026")
	out = screen("month snap today", keyRune('t'))
	expect(out, "month snap today", true, "November 2026")

	out = screen("back to week", keyRune('2'))
	expect(out, "back to week", true, "Week · Sun 29 Nov – Sun 06 Dec")
	if strings.Count(out, "Mon 30 Nov · Today") < 2 {
		t.Errorf("back to week: expected focus on Today:\n%s", out)
	}
	out = screen("week right arrow", tea.KeyPressMsg{Code: tea.KeyRight})
	expect(out, "week right arrow", true, "Week · Sun 06 Dec – Sun 13 Dec")
	if strings.Count(out, "Mon 07 Dec") < 2 {
		t.Errorf("week right arrow: expected focus shifted +7d to Mon 07 Dec:\n%s", out)
	}
	out = screen("week left arrow", tea.KeyPressMsg{Code: tea.KeyLeft})
	expect(out, "week left arrow", true, "Week · Sun 29 Nov – Sun 06 Dec")
	if strings.Count(out, "Mon 30 Nov · Today") < 2 {
		t.Errorf("week left arrow: expected focus back on Today:\n%s", out)
	}

	// 3. Add item modal via compositional builder ("last mon of month", anchored on Today = Mon 30 Nov).
	m = run(m, keyRune('a'))
	m = typeText(m, "Clean filters")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Repeat
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Once
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Days
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Weeks
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Months
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Every
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // On
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Nth weekday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Ordinal
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Last (Weekday defaults to Mon from Nov 30)
	out = screen("add modal preview")
	expect(out, "add modal preview", true, "New Item")
	expect(out, "add modal preview", true, "Next: Mon 30 Nov · Mon 28 Dec")
	out = screen("saved clean filters", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "saved clean filters", true, "Added Clean filters")
	expect(out, "saved clean filters", true, "Clean filters")
	expect(out, "saved clean filters", true, "last Mon/mo")

	// 4. Add weekly chore (Wed only) via weekday strip, complete early, undo, then skip.
	m = run(m, keyRune('a'))
	m = typeText(m, "Take out trash")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Repeat
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Once
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Days
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Weeks
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Every
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Days strip (starts on Mon=0)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Tue
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Wed
	m = run(m, keyRune('o'))                        // only Wed
	out = screen("saved trash", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "saved trash", true, "Take out trash")

	// Move down 2 rows (Dec 01, Dec 02 -> Take out trash), complete early (+15 XP, 2d early).
	out = screen("complete early", tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeySpace})
	expect(out, "complete early", true, "[✓]")
	expect(out, "complete early", true, "2d early")
	expect(out, "complete early", true, "+15 XP")

	// Undo with Space.
	out = screen("undo complete", tea.KeyPressMsg{Code: tea.KeySpace})
	expect(out, "undo complete", true, "Undid Take out trash")
	expect(out, "undo complete", false, "[✓]")

	// Skip with s (zero XP, no penalty).
	out = screen("skip chore", keyRune('s'))
	expect(out, "skip chore", true, "[–]")
	expect(out, "skip chore", true, "Skipped Take out trash")
	expect(out, "skip chore", true, "0/100 XP")

	// 5. Add birthday (cursor is on Wed Dec 02 -> Kind Birthday pre-fills Dec 2) -> age 34.
	m = run(m, keyRune('a'))
	m = typeText(m, "Alex")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Birthday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Repeat (Years)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Month (Dec)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Nov
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Dec
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Day
	m = typeText(m, "2")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Birth year
	m = typeText(m, "1992")
	out = screen("birthday modal")
	expect(out, "birthday modal", true, "Birthday")
	expect(out, "birthday modal", true, "Dec")
	expect(out, "birthday modal", true, "1992")
	expect(out, "birthday modal", true, "Next: Wed 02 Dec")
	out = screen("birthday saved", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "birthday saved", true, "★")
	expect(out, "birthday saved", true, "Alex (34)")

	// 6. Add deadline with lead window -> appears in Upcoming and completable early.
	m = run(m, keyRune('a'))
	m = typeText(m, "Tax return")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Repeat (As needed)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Once
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Date
	m = typeText(m, "dec 10")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Deadline
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Before date
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Lead
	m = typeText(m, "14")
	out = screen("deadline saved", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "deadline saved", true, "Upcoming")
	expect(out, "deadline saved", true, "Tax return")
	expect(out, "deadline saved", true, "by Dec 10 (10d)")

	out = screen("deadline done early", tea.KeyPressMsg{Code: tea.KeyEnd}, tea.KeyPressMsg{Code: tea.KeySpace})
	expect(out, "deadline done early", true, "10d early")
	expect(out, "deadline done early", true, "+15 XP")

	// 7. Command palette and gamification toggle.
	out = screen("palette open", tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	expect(out, "palette open", true, "Commands")
	expect(out, "palette open", true, "Toggle gamification")
	out = screen("palette close", tea.KeyPressMsg{Code: tea.KeyEscape})
	expect(out, "palette close", false, "Toggle gamification")

	out = screen("gamification off", keyRune('g'))
	expect(out, "gamification off", true, "Gamification hidden")
	expect(out, "gamification off", false, "4w activity:")

	out = screen("gamification on", keyRune('g'))
	expect(out, "gamification on", true, "Gamification on")
	expect(out, "gamification on", true, "4w activity:")
}

func TestBirthdayNeverOverdue(t *testing.T) {
	st, err := plan.Open(filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pr, err := plan.ParseRule("birthday 1992-12-02", plan.NewDate(2026, time.November, 30))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(plan.Item{
		Title:      "Alex",
		Kind:       pr.SuggestKind,
		OriginYear: pr.OriginYear,
		Rule:       pr.Rule,
	}); err != nil {
		t.Fatal(err)
	}

	laterNow := func() time.Time {
		return time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)
	}
	app := tui.New(tree(newShell(st, laterNow)))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	m = run(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	out := ansi.Strip(m.View().Content)
	if strings.Contains(out, "Earlier") {
		t.Fatalf("passed birthday should not carry over to Earlier:\n%s", out)
	}
}

func TestCompositionalBuilderAndHolidays(t *testing.T) {
	st, err := plan.Open(filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fixedNow := func() time.Time {
		return time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	}
	app := tui.New(tree(newShell(st, fixedNow)))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	m = run(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	screen := func(step string, msgs ...tea.Msg) string {
		for _, msg := range msgs {
			m = run(m, msg)
		}
		out := ansi.Strip(m.View().Content)
		t.Logf("%s:\n%s", step, out)
		return out
	}
	expect := func(out, step string, want bool, sub string) {
		if strings.Contains(out, sub) != want {
			t.Errorf("%s: contains %q = %v, want %v", step, sub, !want, want)
		}
	}

	// 1. Compose "every 2 months on the last Saturday" cleanly in the builder.
	m = run(m, keyRune('a'))
	m = typeText(m, "Deep clean")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Repeat
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Once
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Days
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Weeks
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Months
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Every
	m = typeText(m, "2")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // On
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Nth weekday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Ordinal
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Last
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Weekday (Mon)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Sunday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Saturday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Starts (Nov 2026)
	out := screen("bimonthly Dec start", tea.KeyPressMsg{Code: tea.KeyRight})
	expect(out, "bimonthly Dec start", true, "every 2m last sat")
	expect(out, "bimonthly Dec start", true, "Next: Sat 26 Dec · Sat 27 Feb · Sat 24 Apr")
	out = screen("bimonthly Nov start", tea.KeyPressMsg{Code: tea.KeyLeft})
	expect(out, "bimonthly Nov start", true, "Next: Sat 30 Jan · Sat 27 Mar · Sat 29 May")
	out = screen("save bimonthly", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "save bimonthly", true, "Added Deep clean")

	// 2. Yearless birthday: switch Kind to Birthday, Month -> Dec, Day -> 2, Birth year empty.
	m = run(m, keyRune('a'))
	m = typeText(m, "Sam")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Birthday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Repeat (Years)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Month (Nov -> Dec)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Day
	m = typeText(m, "2")
	out = screen("birthday modal")
	expect(out, "birthday modal", true, "Birthday")
	expect(out, "birthday modal", true, "Next: Wed 02 Dec")
	out = screen("yearless birthday saved", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "yearless birthday saved", true, "★")
	expect(out, "yearless birthday saved", true, "Sam")
	expect(out, "yearless birthday saved", false, "Sam (")

	// 3. Multi-month yearly rule: last Sunday of Mar, Oct.
	m = run(m, keyRune('a'))
	m = typeText(m, "DST check")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Repeat
	for range 6 {
		m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Years
	}
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Every
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Months strip (starts Nov=10)
	for range 4 {
		m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // -> Mar=2
	}
	m = run(m, keyRune('o')) // only Mar
	for range 7 {
		m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // -> Oct=9
	}
	m = run(m, tea.KeyPressMsg{Code: tea.KeySpace}) // toggle Oct ON
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // On
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Nth weekday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Ordinal
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Last
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Weekday (Mon)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Sunday
	out = screen("multi-month yearly preview")
	expect(out, "multi-month yearly preview", true, "yearly last sun of mar, oct")
	expect(out, "multi-month yearly preview", true, "Next: Sun 28 Mar · Sun 31 Oct")
	out = screen("save multi-month yearly", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "save multi-month yearly", true, "Added DST check")

	// 4. Compositional quarterly loose: every 2 quarters on the last Saturday.
	m = run(m, keyRune('a'))
	m = typeText(m, "Inventory")
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Kind
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Repeat
	for range 5 {
		m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Quarters
	}
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Every
	m = typeText(m, "2")                            // 2 quarters
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Quarter month (1st)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // On
	m = run(m, tea.KeyPressMsg{Code: tea.KeyRight}) // Nth weekday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Ordinal
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Last -> auto-moves Quarter month to 3rd
	m = run(m, tea.KeyPressMsg{Code: tea.KeyTab})   // Weekday (Mon)
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Sunday
	m = run(m, tea.KeyPressMsg{Code: tea.KeyLeft})  // Saturday
	out = screen("bi-quarterly last sat")
	expect(out, "bi-quarterly last sat", true, "every 2q last sat")
	expect(out, "bi-quarterly last sat", true, "Next: Sat 26 Dec · Sat 26 Jun · Sat 25 Dec")
	out = screen("save bi-quarterly", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "save bi-quarterly", true, "Added Inventory")

	// 5. Load Latvia holidays via command palette and check Christmas Day on Dec 25.
	m = run(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	m = typeText(m, "latvia")
	out = screen("load holidays", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "load holidays", true, "Added 14 Latvia holidays")

	// Switch to Month (3), step to Dec 2026 (cursor Dec 30), move to Dec 25 (Up, Right, Right).
	out = screen("dec 25 holiday",
		keyRune('3'),
		keyRune(']'),
		tea.KeyPressMsg{Code: tea.KeyUp},
		tea.KeyPressMsg{Code: tea.KeyRight},
		tea.KeyPressMsg{Code: tea.KeyRight},
	)
	expect(out, "dec 25 holiday", true, "December 2026")
	expect(out, "dec 25 holiday", true, "✦")
	expect(out, "dec 25 holiday", true, "Christmas Day")
}

func TestAsNeededChoreFlow(t *testing.T) {
	st, err := plan.Open(filepath.Join(t.TempDir(), "anytime_ui.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fixedNow := func() time.Time {
		return time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	}
	app := tui.New(tree(newShell(st, fixedNow)))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	m = run(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	screen := func(step string, msgs ...tea.Msg) string {
		for _, msg := range msgs {
			m = run(m, msg)
		}
		out := ansi.Strip(m.View().Content)
		t.Logf("%s:\n%s", step, out)
		return out
	}
	expect := func(out, step string, want bool, sub string) {
		if strings.Contains(out, sub) != want {
			t.Errorf("%s: contains %q = %v, want %v", step, sub, !want, want)
		}
	}

	m = run(m, keyRune('a'))
	m = typeText(m, "Dishes")
	out := screen("as-needed modal")
	expect(out, "as-needed modal", true, "As needed (repeatable anytime)")
	expect(out, "as-needed modal", true, "as-needed")

	out = screen("save as-needed", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "save as-needed", true, "Added Dishes")
	expect(out, "save as-needed", true, "Ad-hoc")
	expect(out, "save as-needed", true, "[+]")
	expect(out, "save as-needed", true, "as needed")

	out = screen("log dishes first", tea.KeyPressMsg{Code: tea.KeyEnd}, tea.KeyPressMsg{Code: tea.KeySpace})
	expect(out, "log dishes first", true, "✓ Dishes (+10 XP)")
	expect(out, "log dishes first", true, "[✓]")
	expect(out, "log dishes first", true, "done today")
	expect(out, "log dishes first", true, "10/100 XP")
	expect(out, "log dishes first", true, "as needed · done today")

	out = screen("log dishes second", tea.KeyPressMsg{Code: tea.KeySpace})
	expect(out, "log dishes second", true, "✓ Dishes (+10 XP)")
	expect(out, "log dishes second", true, "2x today")
	expect(out, "log dishes second", true, "20/100 XP")
	expect(out, "log dishes second", true, "as needed · 2x today")

	out = screen("skip as-needed", keyRune('s'))
	expect(out, "skip as-needed", true, "Dishes is as-needed (space to log)")
	expect(out, "skip as-needed", true, "2x today")
	expect(out, "skip as-needed", true, "20/100 XP")
}

func TestAllItemsView(t *testing.T) {
	st, err := plan.Open(filepath.Join(t.TempDir(), "all_items.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ref := plan.NewDate(2026, time.November, 30)
	pr, err := plan.ParseRule("every 2 months on the last saturday", ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(plan.Item{
		Title:  "Deep clean",
		Kind:   plan.KindChore,
		Effort: plan.EffortMedium,
		Rule:   pr.Rule,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(plan.Item{
		Title:  "Dishes",
		Kind:   plan.KindChore,
		Effort: plan.EffortSmall,
		Rule:   plan.Rule{Freq: plan.FreqAnytime},
	}); err != nil {
		t.Fatal(err)
	}
	prW, _ := plan.ParseRule("every wed", ref)
	if _, err := st.SaveItem(plan.Item{
		Title:  "Take out trash",
		Kind:   plan.KindChore,
		Effort: plan.EffortSmall,
		Rule:   prW.Rule,
	}); err != nil {
		t.Fatal(err)
	}
	prQ, _ := plan.ParseRule("last sat of quarter", ref)
	if _, err := st.SaveItem(plan.Item{
		Title:  "Inventory",
		Kind:   plan.KindChore,
		Effort: plan.EffortLarge,
		Rule:   prQ.Rule,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(plan.Item{
		Title:      "Alex",
		Kind:       plan.KindBirthday,
		OriginYear: 1992,
		Rule: plan.Rule{
			Freq:     plan.FreqYearly,
			Interval: 1,
			Month:    time.December,
			Day:      2,
			Anchor:   plan.NewDate(1992, time.December, 2),
			LeadDays: 7,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureDefaultHolidays(); err != nil {
		t.Fatal(err)
	}

	fixedNow := func() time.Time {
		return time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	}
	app := tui.New(tree(newShell(st, fixedNow)))
	var m tea.Model = app
	for _, msg := range drain(app.Init()) {
		m = run(m, msg)
	}
	m = run(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	screen := func(step string, msgs ...tea.Msg) string {
		for _, msg := range msgs {
			m = run(m, msg)
		}
		out := ansi.Strip(m.View().Content)
		t.Logf("%s:\n%s", step, out)
		return out
	}
	expect := func(out, step string, want bool, sub string) {
		if strings.Contains(out, sub) != want {
			t.Errorf("%s: contains %q = %v, want %v", step, sub, !want, want)
		}
	}

	out := screen("all items", keyRune('4'))
	expect(out, "all items", true, "All Items (19)")
	expect(out, "all items", true, "As needed (1)")
	expect(out, "all items", true, "Weekly (1)")
	expect(out, "all items", true, "Monthly (1)")
	expect(out, "all items", true, "Quarterly (1)")
	expect(out, "all items", true, "Birthdays (1)")
	expect(out, "all items", true, "Holidays (14)")
	expect(out, "all items", true, "Deep clean")
	expect(out, "all items", true, "every 2m last sat")
	expect(out, "all items", true, "Dishes")
	expect(out, "all items", true, "as-needed")

	// Move down 2 items (Dishes -> Take out trash -> Deep clean, skipping headers) and edit it.
	out = screen("edit deep clean", tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "edit deep clean", true, "Edit Item")
	expect(out, "edit deep clean", true, "2 months")
	expect(out, "edit deep clean", true, "every 2m last sat")

	m = typeText(m, "!")
	out = screen("saved deep clean", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "saved deep clean", true, "Saved Deep clean!")
	expect(out, "saved deep clean", true, "All Items (19)")
	expect(out, "saved deep clean", true, "Deep clean!")

	// Filter by coarse frequency bucket ("monthly"), clear filter, then filter by name ("alex").
	m = run(m, keyRune('/'))
	m = typeText(m, "monthly")
	out = screen("filtered by cadence", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "filtered by cadence", true, "All Items (1/19) / monthly")
	expect(out, "filtered by cadence", true, "Deep clean!")
	expect(out, "filtered by cadence", false, "Dishes")

	out = screen("cleared filter", tea.KeyPressMsg{Code: tea.KeyEscape})
	expect(out, "cleared filter", true, "Filter cleared")
	expect(out, "cleared filter", true, "Dishes")

	m = run(m, keyRune('/'))
	m = typeText(m, "alex")
	out = screen("filtered by name", tea.KeyPressMsg{Code: tea.KeyEnter})
	expect(out, "filtered by name", true, "All Items (1/19) / alex")
	expect(out, "filtered by name", true, "Alex")
	expect(out, "filtered by name", false, "Dishes")

	out = screen("back to week from all items", keyRune('2'))
	expect(out, "back to week from all items", true, "Week · Sun 29 Nov – Sun 06 Dec")
}
