package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/plan"
	"tui/widget"
)

type agendaRow struct {
	id       string
	header   bool
	emptyDay bool
	hasEntry bool
	section  string
	title    string
	date     plan.Date
	entry    plan.Entry
}

type AgendaView struct {
	widget.List[agendaRow]
	shell  *Shell
	mode   viewMode
	win    plan.Window
	filter string
}

func newAgendaView(s *Shell) *AgendaView {
	a := &AgendaView{shell: s}
	a.Skip = func(r agendaRow) bool { return r.header }
	a.Row = func(r agendaRow, w int) string {
		if r.header {
			return a.renderHeader(r, w)
		}
		if r.emptyDay {
			return faint.Render("  · nothing scheduled")
		}
		return renderEntryRow(r.entry, r.section, a.win.Today, w)
	}
	a.OnEnter = func(ctx *tui.Ctx, r agendaRow) tea.Cmd {
		if r.hasEntry {
			a.shell.openEdit(ctx, r.entry.Item)
			return nil
		}
		if r.emptyDay && !r.date.IsZero() {
			a.shell.openAddOn(ctx, r.date)
			return nil
		}
		return nil
	}
	return a
}

func (a *AgendaView) renderHeader(r agendaRow, w int) string {
	label := r.title
	var styled string
	switch {
	case r.section == "earlier":
		styled = yellowStyle.Bold(true).Render(label)
	case !r.date.IsZero() && r.date.Equal(a.win.Today):
		styled = todayStyle.Render(label)
	case r.section == "upcoming" || r.section == "unscheduled":
		styled = bold.Render(label)
	default:
		styled = bold.Render(label)
	}
	fill := w - len([]rune(label)) - 4
	if fill < 1 {
		return styled
	}
	return faint.Render("── ") + styled + faint.Render(" "+strings.Repeat("─", fill))
}

func formatDayHeader(d, today plan.Date) string {
	base := d.Time().Format("Mon 02 Jan")
	switch d.DaysSince(today) {
	case 0:
		return base + " · Today"
	case -1:
		return base + " · Yesterday"
	case 1:
		return base + " · Tomorrow"
	}
	return base
}

func matchesFilter(e plan.Entry, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	return strings.Contains(strings.ToLower(e.Item.Title), q) ||
		strings.Contains(strings.ToLower(e.Item.Category), q) ||
		strings.Contains(strings.ToLower(e.Item.Notes), q) ||
		strings.Contains(strings.ToLower(e.Item.Rule.Summary()), q)
}

func (a *AgendaView) Rebuild(win plan.Window, mode viewMode, filter string) {
	had := len(a.Items) > 0
	a.win, a.mode, a.filter = win, mode, filter
	var rows []agendaRow

	addEntry := func(section string, e plan.Entry) {
		if !matchesFilter(e, filter) {
			return
		}
		var id string
		if e.Scheduled.IsZero() {
			id = fmt.Sprintf("%s:%d:c%d:%s", section, e.Item.ID, e.Completion.ID, e.DisplayDate.String())
		} else {
			id = fmt.Sprintf("%s:%d:%s:%s", section, e.Item.ID, e.Scheduled.String(), e.DisplayDate.String())
		}
		rows = append(rows, agendaRow{
			id:       id,
			hasEntry: true,
			section:  section,
			date:     e.DisplayDate,
			entry:    e,
		})
	}

	var earlier []plan.Entry
	for _, e := range win.Earlier {
		if matchesFilter(e, filter) {
			earlier = append(earlier, e)
		}
	}
	if len(earlier) > 0 {
		rows = append(rows, agendaRow{id: "hdr:earlier", header: true, section: "earlier", title: "Earlier (no rush)"})
		for _, e := range earlier {
			addEntry("earlier", e)
		}
	}

	for _, day := range win.Days {
		var matched []plan.Entry
		for _, e := range day.Entries {
			if matchesFilter(e, filter) {
				matched = append(matched, e)
			}
		}
		if filter != "" && len(matched) == 0 {
			continue
		}
		rows = append(rows, agendaRow{
			id:      "hdr:" + day.Date.String(),
			header:  true,
			section: "day",
			date:    day.Date,
			title:   formatDayHeader(day.Date, win.Today),
		})
		if len(matched) == 0 {
			rows = append(rows, agendaRow{
				id:       "empty:" + day.Date.String(),
				emptyDay: true,
				section:  "day",
				date:     day.Date,
			})
			continue
		}
		for _, e := range matched {
			addEntry("day", e)
		}
	}

	var upcoming []plan.Entry
	for _, e := range win.Upcoming {
		if matchesFilter(e, filter) {
			upcoming = append(upcoming, e)
		}
	}
	if len(upcoming) > 0 {
		rows = append(rows, agendaRow{id: "hdr:upcoming", header: true, section: "upcoming", title: "Upcoming"})
		for _, e := range upcoming {
			addEntry("upcoming", e)
		}
	}

	var unsched []plan.Entry
	for _, e := range win.Unscheduled {
		if matchesFilter(e, filter) {
			unsched = append(unsched, e)
		}
	}
	if len(unsched) > 0 {
		rows = append(rows, agendaRow{id: "hdr:unscheduled", header: true, section: "unscheduled", title: "Ad-hoc"})
		for _, e := range unsched {
			addEntry("unscheduled", e)
		}
	}

	a.SetItems(rows, func(x, y agendaRow) bool { return x.id == y.id })
	if !had && mode == viewWeek {
		a.SelectDate(win.Today)
	}
}

func (a *AgendaView) SelectDate(target plan.Date) bool {
	for i, r := range a.Items {
		if !r.header && r.section == "day" && r.date.Equal(target) {
			a.Select(i)
			return true
		}
	}
	return false
}

func (a *AgendaView) SelectedEntry() (plan.Entry, bool) {
	r, ok := a.Selected()
	if !ok || !r.hasEntry {
		return plan.Entry{}, false
	}
	return r.entry, true
}

func (a *AgendaView) SelectedDate(fallback plan.Date) plan.Date {
	r, ok := a.Selected()
	if !ok || r.date.IsZero() {
		return fallback
	}
	return r.date
}

func (a *AgendaView) Title() string {
	var title string
	if a.mode == viewDay {
		title = "Day · " + formatDayHeader(a.win.Start, a.win.Today)
	} else {
		title = fmt.Sprintf("Week · %s – %s", a.win.Start.Time().Format("Mon 02 Jan"), a.win.End.Time().Format("Mon 02 Jan"))
	}
	if a.filter != "" {
		title += " / " + a.filter
	}
	return title
}

func (a *AgendaView) Commands() []tui.CommandGroup {
	itemCmd := func(label, key string, fn func(*tui.Ctx, plan.Entry) tea.Cmd) tui.Command {
		return tui.Command{
			Label: label,
			Key:   key,
			Do: func(ctx *tui.Ctx) tea.Cmd {
				e, ok := a.SelectedEntry()
				if !ok {
					return a.shell.bar.Say("No item selected")
				}
				return fn(ctx, e)
			},
		}
	}
	return []tui.CommandGroup{{
		Name: "Item",
		Commands: []tui.Command{
			itemCmd("Complete / undo", "space", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { return a.shell.toggleEntry(ctx, e) }),
			itemCmd("Skip occurrence", "s", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { return a.shell.skipEntry(ctx, e) }),
			itemCmd("Edit item…", "e", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { a.shell.openEdit(ctx, e.Item); return nil }),
			itemCmd("Delete item…", "d", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { a.shell.confirmDelete(ctx, e.Item); return nil }),
			{Label: "Add item…", Key: "a", Do: func(ctx *tui.Ctx) tea.Cmd { a.shell.openAdd(ctx); return nil }},
		},
	}}
}

func (a *AgendaView) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.Click:
		if i, ok := a.RowAt(m.Y); ok && m.Button == tea.MouseLeft && m.Count == 1 && m.X < 5 {
			r := a.Items[i]
			if r.hasEntry && !r.entry.Item.Kind.IsEvent() {
				a.List.Update(ctx, msg)
				return a.shell.toggleEntry(ctx, r.entry)
			}
		}
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "space", "x":
			if e, ok := a.SelectedEntry(); ok {
				ctx.Stop()
				return a.shell.toggleEntry(ctx, e)
			}
		case "s":
			if e, ok := a.SelectedEntry(); ok {
				ctx.Stop()
				return a.shell.skipEntry(ctx, e)
			}
		case "e":
			if e, ok := a.SelectedEntry(); ok {
				ctx.Stop()
				a.shell.openEdit(ctx, e.Item)
				return nil
			}
		case "d":
			if e, ok := a.SelectedEntry(); ok {
				ctx.Stop()
				a.shell.confirmDelete(ctx, e.Item)
				return nil
			}
		case "left", "h":
			ctx.Stop()
			a.shell.stepPeriod(-1)
			return nil
		case "right", "l":
			ctx.Stop()
			a.shell.stepPeriod(1)
			return nil
		}
	}
	return a.List.Update(ctx, msg)
}

func (a *AgendaView) Render(ctx *tui.Ctx, w, h int) string {
	if len(a.Items) == 0 {
		if a.filter != "" {
			return faint.Render("No items match filter. Esc clears it.")
		}
		return faint.Render("Nothing scheduled. Press a to add a chore or event.")
	}
	return a.List.Render(ctx, w, h)
}

func renderEntryRow(e plan.Entry, section string, today plan.Date, w int) string {
	var icon string
	if e.Item.Kind.IsEvent() {
		switch {
		case e.Item.Kind == plan.KindBirthday || e.Item.OriginYear > 0:
			icon = magentaStyle.Render("★") + " "
		case e.Item.Kind == plan.KindHoliday:
			icon = cyanStyle.Render("✦") + " "
		default:
			icon = blueStyle.Render("◆") + " "
		}
	} else {
		switch {
		case section == "unscheduled" && e.Item.Rule.Freq == plan.FreqAnytime:
			icon = "[+] "
		case e.Status == plan.StatusDone:
			icon = greenStyle.Render("[✓]") + " "
		case e.Status == plan.StatusSkipped:
			icon = faint.Render("[–]") + " "
		case e.Status == plan.StatusProjected:
			icon = faint.Render(" ◌ ") + " "
		default:
			icon = "[ ] "
		}
	}

	dot := ""
	if e.Item.Color > 0 {
		dot = tint(e.Item.Color, "●") + " "
	}

	title := e.Item.Title
	if e.Age > 0 {
		title += fmt.Sprintf(" (%d)", e.Age)
	}
	switch e.Status {
	case plan.StatusDone:
		title = strike.Render(title)
	case plan.StatusSkipped, plan.StatusProjected:
		title = faint.Render(title)
	}
	if e.Item.Category != "" {
		title += " " + faint.Render("["+e.Item.Category+"]")
	}

	var detail string
	switch {
	case section == "earlier":
		ago := today.DaysSince(e.Scheduled)
		if ago == 1 {
			detail = yellowStyle.Render("yesterday")
		} else {
			detail = yellowStyle.Render(fmt.Sprintf("%dd ago", ago))
		}
	case section == "upcoming":
		when := e.DisplayDate.Time().Format("Jan 2")
		if e.LeadDaysLeft == 0 {
			detail = yellowStyle.Render("today")
		} else if e.Item.Rule.Deadline {
			detail = yellowStyle.Render(fmt.Sprintf("by %s (%dd)", when, e.LeadDaysLeft))
		} else {
			detail = cyanStyle.Render(fmt.Sprintf("%s (in %dd)", when, e.LeadDaysLeft))
		}
	case section == "unscheduled" && e.Item.Rule.Freq == plan.FreqAnytime:
		switch {
		case e.DoneToday > 1:
			detail = greenStyle.Render(fmt.Sprintf("%dx today", e.DoneToday))
		case e.DoneToday == 1:
			detail = greenStyle.Render("done today")
		case !e.LastDone.IsZero():
			days := today.DaysSince(e.LastDone)
			if days == 1 {
				detail = faint.Render("last: yesterday")
			} else if days > 1 {
				detail = faint.Render(fmt.Sprintf("last: %dd ago", days))
			} else {
				detail = faint.Render("as needed")
			}
		default:
			detail = faint.Render("as needed")
		}
	case e.Status == plan.StatusDone:
		switch {
		case e.DeltaDays < 0:
			detail = greenStyle.Render(fmt.Sprintf("%dd early", -e.DeltaDays))
		case e.DeltaDays > 0:
			detail = faint.Render(fmt.Sprintf("%dd late", e.DeltaDays))
		default:
			detail = faint.Render("done")
		}
	case e.Status == plan.StatusSkipped:
		detail = faint.Render("skipped")
	case e.Status == plan.StatusProjected:
		detail = faint.Render("projected")
	case e.Item.Rule.Deadline:
		detail = yellowStyle.Render("deadline")
	case e.Item.Kind == plan.KindBirthday:
		detail = faint.Render("birthday")
	case e.Item.Kind == plan.KindHoliday:
		detail = faint.Render("holiday")
	case e.Item.Kind.IsEvent():
		detail = faint.Render("event")
	default:
		detail = faint.Render(e.Item.Rule.Summary())
	}

	return widget.Line("  "+icon+dot+title, detail, w)
}
