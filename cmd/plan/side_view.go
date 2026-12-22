package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/plan"
	"tui/widget"
)

type SideView struct {
	shell *Shell
}

func (*SideView) Title() string { return "Details" }

func (*SideView) Update(*tui.Ctx, tea.Msg) tea.Cmd { return nil }

func (sv *SideView) Render(_ *tui.Ctx, w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	var top []string
	var sel plan.Entry
	var hasSel bool
	if sv.shell.mode == viewItems {
		sel, hasSel = sv.shell.itemsView.SelectedEntry()
	} else {
		sel, hasSel = sv.shell.agenda.SelectedEntry()
	}
	if hasSel {
		top = sv.renderItemDetails(sel, w)
	} else if sv.shell.mode == viewItems {
		top = []string{
			bold.Render("All Items"),
			"",
			faint.Render("No items yet."),
			faint.Render("Press a to add a chore or event."),
		}
	} else {
		d := sv.shell.agenda.SelectedDate(sv.shell.today)
		top = []string{
			bold.Render(formatDayHeader(d, sv.shell.today)),
			"",
			faint.Render("Nothing scheduled on this day."),
			faint.Render("Press a to add a chore or event."),
		}
	}

	var bottom []string
	if sv.shell.showGame {
		bottom = sv.renderGamification(w, h)
	}
	if len(bottom) == 0 || len(bottom)+2 > h {
		if len(top) > h {
			top = top[:h]
		}
		return strings.Join(top, "\n")
	}

	availTop := h - len(bottom)
	if len(top) >= availTop {
		top = top[:max(0, availTop-1)]
	}
	for len(top) < availTop {
		top = append(top, "")
	}
	return strings.Join(append(top, bottom...), "\n")
}

func (sv *SideView) renderItemDetails(e plan.Entry, w int) []string {
	it := e.Item
	head := bold.Render(it.Title)
	if it.Color > 0 {
		head = tint(it.Color, "●") + " " + head
	}
	if e.Age > 0 {
		head += faint.Render(fmt.Sprintf(" (%d)", e.Age))
	}
	lines := []string{ansi.Truncate(head, w, "…"), ""}

	row := func(k, v string) {
		lines = append(lines, ansi.Truncate(faint.Render(fmt.Sprintf("%-10s", k))+v, w, "…"))
	}

	switch it.Kind {
	case plan.KindBirthday:
		yearStr := "year unknown"
		if it.OriginYear > 0 {
			yearStr = fmt.Sprintf("born %d", it.OriginYear)
		}
		row("Kind", "Birthday ("+yearStr+")")
	case plan.KindHoliday:
		row("Kind", "Holiday")
	case plan.KindEvent:
		row("Kind", "Event")
	default:
		row("Kind", fmt.Sprintf("Chore · Effort %s (%d XP)", it.Effort.Label(), it.Effort.XP()))
	}
	if it.Category != "" {
		row("Category", it.Category)
	}
	sched := it.Rule.Format()
	row("Schedule", sched)
	if it.Rule.Mode == plan.AnchorAfterDone {
		row("Anchor", "rolling after completion")
	}
	if it.Rule.LeadDays > 0 {
		label := fmt.Sprintf("%dd lead", it.Rule.LeadDays)
		if it.Rule.Deadline {
			label = "deadline · " + label
		}
		row("Window", label)
	}
	if sv.shell.mode != viewItems {
		row("Status", entryStatusLabel(e, sv.shell.today))
	}

	if prev := it.Rule.Preview(sv.shell.today, 3); len(prev) > 0 {
		var ps []string
		for _, d := range prev {
			ps = append(ps, d.Time().Format("Mon 02 Jan"))
		}
		row("Next", strings.Join(ps, " · "))
	}

	if it.Notes != "" {
		lines = append(lines, "")
		wrapped := lipgloss.NewStyle().Width(w).Render(it.Notes)
		lines = append(lines, strings.Split(wrapped, "\n")...)
	}

	var recent []plan.Completion
	for _, c := range sv.shell.completions {
		if c.ItemID == it.ID {
			recent = append(recent, c)
			if len(recent) >= 4 {
				break
			}
		}
	}
	if len(recent) > 0 {
		lines = append(lines, "", faint.Render("Recent:"))
		for _, c := range recent {
			var info string
			if c.Skipped {
				info = "skipped"
			} else if !c.ScheduledDate.IsZero() {
				d := c.CompletedDate.DaysSince(c.ScheduledDate)
				switch {
				case d < 0:
					info = greenStyle.Render(fmt.Sprintf("%dd early", -d))
				case d > 0:
					info = fmt.Sprintf("%dd late", d)
				default:
					info = "on time"
				}
			} else {
				info = "done"
			}
			lines = append(lines, ansi.Truncate("  "+c.CompletedDate.Time().Format("02 Jan")+" · "+info, w, "…"))
		}
	}
	return lines
}

func entryStatusLabel(e plan.Entry, today plan.Date) string {
	switch e.Status {
	case plan.StatusEvent:
		return "scheduled event"
	case plan.StatusDone:
		if e.DeltaDays < 0 {
			return greenStyle.Render(fmt.Sprintf("done %dd early", -e.DeltaDays))
		}
		if e.DeltaDays > 0 {
			return fmt.Sprintf("done %dd late", e.DeltaDays)
		}
		return greenStyle.Render("done")
	case plan.StatusSkipped:
		return faint.Render("skipped")
	case plan.StatusProjected:
		return faint.Render("projected (rolling)")
	}
	if e.Status == plan.StatusPending && e.Item.Rule.Freq == plan.FreqAnytime {
		switch {
		case e.DoneToday > 1:
			return greenStyle.Render(fmt.Sprintf("as needed · %dx today", e.DoneToday))
		case e.DoneToday == 1:
			return greenStyle.Render("as needed · done today")
		case !e.LastDone.IsZero():
			days := today.DaysSince(e.LastDone)
			if days == 1 {
				return "as needed · last done yesterday"
			}
			if days > 1 {
				return fmt.Sprintf("as needed · last done %dd ago", days)
			}
			return "as needed"
		default:
			return "as needed · never logged"
		}
	}
	if e.CarryOver {
		ago := today.DaysSince(e.Scheduled)
		return yellowStyle.Render(fmt.Sprintf("carry-over (%dd ago, no penalty)", ago))
	}
	return "pending"
}

func (sv *SideView) renderGamification(w, h int) []string {
	st := sv.shell.stats
	out := []string{faint.Render(strings.Repeat("─", w))}

	head := todayStyle.Render(fmt.Sprintf("Lv %d", st.Level)) +
		fmt.Sprintf("  %d/%d XP", st.LevelXP, st.LevelNeed) +
		faint.Render(fmt.Sprintf(" (%d total)", st.TotalXP))
	out = append(out, ansi.Truncate(head, w, "…"))

	barW := min(24, max(8, w-2))
	filled := 0
	if st.LevelNeed > 0 {
		filled = barW * st.LevelXP / st.LevelNeed
	}
	filled = max(0, min(barW, filled))
	bar := greenStyle.Render(strings.Repeat("█", filled)) + faint.Render(strings.Repeat("░", barW-filled))
	out = append(out, bar)

	counts := fmt.Sprintf("Today: %d · Week: %d · Month: %d", st.DoneToday, st.DoneWeek, st.DoneMonth)
	out = append(out, ansi.Truncate(counts, w, "…"))

	if h >= 18 && w >= 24 {
		out = append(out, faint.Render("4w activity:    M T W T F S S"))
		curMon := plan.ISOWeekMonday(sv.shell.today)
		start4w := curMon.AddDays(-21)
		for wk := 0; wk < 4; wk++ {
			row := fmt.Sprintf("  w-%d           ", 3-wk)
			if wk == 3 {
				row = "  this wk       "
			}
			var cells []string
			for d := 0; d < 7; d++ {
				date := start4w.AddDays(wk*7 + d)
				if date.After(sv.shell.today) {
					cells = append(cells, " ")
					continue
				}
				idx := 27 - sv.shell.today.DaysSince(date)
				cnt := 0
				if idx >= 0 && idx < len(st.Heatmap) {
					cnt = st.Heatmap[idx]
				}
				cells = append(cells, heatGlyph(cnt))
			}
			out = append(out, ansi.Truncate(faint.Render(row)+strings.Join(cells, " "), w, "…"))
		}
	} else {
		var spark strings.Builder
		for _, cnt := range st.Heatmap {
			spark.WriteString(heatGlyph(cnt))
		}
		out = append(out, ansi.Truncate(faint.Render("28d: ")+spark.String(), w, "…"))
	}
	return out
}

func heatGlyph(cnt int) string {
	switch {
	case cnt <= 0:
		return faint.Render("·")
	case cnt == 1:
		return greenStyle.Render("░")
	case cnt == 2:
		return greenStyle.Render("▒")
	case cnt == 3:
		return greenStyle.Render("▓")
	default:
		return greenStyle.Render("█")
	}
}

type DayList struct {
	widget.List[plan.Entry]
	shell *Shell
	day   plan.Date
}

func newDayList(s *Shell) *DayList {
	l := &DayList{shell: s}
	l.Row = func(e plan.Entry, w int) string {
		return renderEntryRow(e, "day", l.shell.today, w)
	}
	l.OnEnter = func(ctx *tui.Ctx, e plan.Entry) tea.Cmd {
		s.openEdit(ctx, e.Item)
		return nil
	}
	return l
}

func (l *DayList) SetDay(d plan.Date, entries []plan.Entry, filter string) {
	l.day = d
	var filtered []plan.Entry
	for _, e := range entries {
		if matchesFilter(e, filter) {
			filtered = append(filtered, e)
		}
	}
	l.SetItems(filtered, func(a, b plan.Entry) bool {
		return a.Item.ID == b.Item.ID && a.Scheduled.Equal(b.Scheduled) && (!a.Scheduled.IsZero() || a.Completion.ID == b.Completion.ID)
	})
}

func (l *DayList) Title() string {
	return formatDayHeader(l.day, l.shell.today)
}

func (l *DayList) Commands() []tui.CommandGroup {
	itemCmd := func(label, key string, fn func(*tui.Ctx, plan.Entry) tea.Cmd) tui.Command {
		return tui.Command{
			Label: label,
			Key:   key,
			Do: func(ctx *tui.Ctx) tea.Cmd {
				e, ok := l.Selected()
				if !ok {
					return l.shell.bar.Say("No item selected")
				}
				return fn(ctx, e)
			},
		}
	}
	return []tui.CommandGroup{{
		Name: "Item",
		Commands: []tui.Command{
			itemCmd("Complete / undo", "space", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { return l.shell.toggleEntry(ctx, e) }),
			itemCmd("Skip occurrence", "s", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { return l.shell.skipEntry(ctx, e) }),
			itemCmd("Edit item…", "e", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { l.shell.openEdit(ctx, e.Item); return nil }),
			itemCmd("Delete item…", "d", func(ctx *tui.Ctx, e plan.Entry) tea.Cmd { l.shell.confirmDelete(ctx, e.Item); return nil }),
			{Label: "Add item on day…", Key: "a", Do: func(ctx *tui.Ctx) tea.Cmd { l.shell.openAddOn(ctx, l.day); return nil }},
		},
	}}
}

func (l *DayList) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tui.Click:
		if i, ok := l.RowAt(m.Y); ok && m.Button == tea.MouseLeft && m.Count == 1 && m.X < 5 {
			e := l.Items[i]
			if !e.Item.Kind.IsEvent() {
				l.List.Update(ctx, msg)
				return l.shell.toggleEntry(ctx, e)
			}
		}
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "space", "x":
			if e, ok := l.Selected(); ok {
				ctx.Stop()
				return l.shell.toggleEntry(ctx, e)
			}
		case "s":
			if e, ok := l.Selected(); ok {
				ctx.Stop()
				return l.shell.skipEntry(ctx, e)
			}
		case "e":
			if e, ok := l.Selected(); ok {
				ctx.Stop()
				l.shell.openEdit(ctx, e.Item)
				return nil
			}
		case "d":
			if e, ok := l.Selected(); ok {
				ctx.Stop()
				l.shell.confirmDelete(ctx, e.Item)
				return nil
			}
		}
	}
	return l.List.Update(ctx, msg)
}

func (l *DayList) Render(ctx *tui.Ctx, w, h int) string {
	if len(l.Items) == 0 {
		return faint.Render("Nothing scheduled on this day.\nPress a to add one.")
	}
	return l.List.Render(ctx, w, h)
}
