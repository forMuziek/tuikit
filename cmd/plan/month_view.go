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

type MonthView struct {
	shell     *Shell
	cursor    plan.Date
	hoverDay  plan.Date
	gridStart plan.Date
	weeks     int
	cellW     int
	cellH     int
}

func newMonthView(s *Shell, today plan.Date) *MonthView {
	m := &MonthView{shell: s}
	m.SetMonth(today)
	return m
}

func (*MonthView) Focusable() bool { return true }

func (m *MonthView) Cursor() plan.Date { return m.cursor }

func (m *MonthView) SetMonth(cursor plan.Date) {
	m.cursor = cursor
	first := plan.NewDate(cursor.Year, cursor.Month, 1)
	last := plan.NewDate(cursor.Year, cursor.Month, plan.DaysInMonth(cursor.Year, cursor.Month))
	m.gridStart = plan.ISOWeekMonday(first)
	days := last.DaysSince(m.gridStart) + 1
	m.weeks = max(1, (days+6)/7)
}

func (m *MonthView) GridRange() (plan.Date, plan.Date) {
	return m.gridStart, m.gridStart.AddDays(m.weeks*7 - 1)
}

func (m *MonthView) stepMonth(delta int) {
	next := m.cursor.AddMonthsClamped(delta, m.cursor.Day)
	m.moveCursor(next)
}

func (m *MonthView) moveCursor(next plan.Date) {
	if next.Year != m.cursor.Year || next.Month != m.cursor.Month {
		m.SetMonth(next)
		m.shell.anchor = plan.NewDate(next.Year, next.Month, 1)
		m.shell.rebuildWindow()
		m.shell.syncDayList()
		return
	}
	m.cursor = next
	m.shell.syncDayList()
}

func (m *MonthView) Title() string {
	t := m.cursor.Time().Format("January 2006")
	if m.shell.filter != "" {
		t += " / " + m.shell.filter
	}
	return t
}

func (m *MonthView) Commands() []tui.CommandGroup {
	return []tui.CommandGroup{{
		Name: "Calendar",
		Commands: []tui.Command{
			{Label: "Open day view", Key: "enter", Do: func(ctx *tui.Ctx) tea.Cmd { return m.shell.setMode(ctx, viewDay, m.cursor) }},
			{Label: "Jump to today", Key: "t", Do: func(ctx *tui.Ctx) tea.Cmd { return m.shell.snapToday(ctx) }},
			{Label: "Add item on day…", Key: "a", Do: func(ctx *tui.Ctx) tea.Cmd { m.shell.openAddOn(ctx, m.cursor); return nil }},
			{Label: "Previous month", Key: "[", Do: func(*tui.Ctx) tea.Cmd { m.stepMonth(-1); return nil }},
			{Label: "Next month", Key: "]", Do: func(*tui.Ctx) tea.Cmd { m.stepMonth(1); return nil }},
		},
	}}
}

func (m *MonthView) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Click:
		if m.cellW > 0 && m.cellH > 0 && msg.Y >= 1 {
			col := msg.X / m.cellW
			row := (msg.Y - 1) / m.cellH
			if col >= 0 && col < 7 && row >= 0 && row < m.weeks {
				ctx.Stop()
				m.moveCursor(m.gridStart.AddDays(row*7 + col))
				if msg.Count == 2 && msg.Button == tea.MouseLeft {
					return m.shell.setMode(ctx, viewDay, m.cursor)
				}
				return nil
			}
		}
	case tui.Hover:
		ctx.Stop()
		var hd plan.Date
		if !msg.Out && m.cellW > 0 && m.cellH > 0 && msg.Y >= 1 {
			col := msg.X / m.cellW
			row := (msg.Y - 1) / m.cellH
			if col >= 0 && col < 7 && row >= 0 && row < m.weeks {
				hd = m.gridStart.AddDays(row*7 + col)
			}
		}
		if !hd.Equal(m.hoverDay) {
			m.hoverDay = hd
			ctx.Changed()
		}
		return nil
	case tui.Wheel:
		ctx.Stop()
		if msg.Delta < 0 {
			m.stepMonth(-1)
		} else {
			m.stepMonth(1)
		}
		return nil
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch msg.String() {
		case "left", "h":
			ctx.Stop()
			m.moveCursor(m.cursor.AddDays(-1))
			return nil
		case "right", "l":
			ctx.Stop()
			m.moveCursor(m.cursor.AddDays(1))
			return nil
		case "up", "k":
			ctx.Stop()
			m.moveCursor(m.cursor.AddDays(-7))
			return nil
		case "down", "j":
			ctx.Stop()
			m.moveCursor(m.cursor.AddDays(7))
			return nil
		case "enter":
			ctx.Stop()
			return m.shell.setMode(ctx, viewDay, m.cursor)
		}
	}
	return nil
}

func (m *MonthView) Render(ctx *tui.Ctx, w, h int) string {
	if w < 14 || h < 5 {
		return ""
	}
	cellW := max(2, w/7)
	weeks := max(1, m.weeks)
	cellH := max(2, (h-1)/weeks)
	m.cellW, m.cellH = cellW, cellH

	cw := max(1, cellW-1)
	dayNames := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	var hdr strings.Builder
	for i, name := range dayNames {
		hdr.WriteString(bold.Render(padCell(name, cw)))
		if i < 6 {
			hdr.WriteString(faint.Render("│"))
		}
	}

	byDate := make(map[plan.Date][]plan.Entry, len(m.shell.window.Days))
	for _, day := range m.shell.window.Days {
		for _, e := range day.Entries {
			if matchesFilter(e, m.shell.filter) {
				byDate[day.Date] = append(byDate[day.Date], e)
			}
		}
	}

	lines := make([]string, 0, h)
	lines = append(lines, hdr.String())

	focused := ctx.Focused()
	for r := 0; r < weeks; r++ {
		for ln := 0; ln < cellH; ln++ {
			if len(lines) >= h {
				break
			}
			var rowBuf strings.Builder
			for c := 0; c < 7; c++ {
				d := m.gridStart.AddDays(r*7 + c)
				entries := byDate[d]
				inMonth := d.Month == m.cursor.Month && d.Year == m.cursor.Year
				isCur := d.Equal(m.cursor)
				isToday := d.Equal(m.shell.today)
				isHov := !isCur && d.Equal(m.hoverDay)

				var cell string
				if ln == 0 {
					cell = renderCellHeader(d, entries, inMonth, isToday, cw)
				} else {
					cell = renderCellItem(entries, ln-1, cellH-1, inMonth, cw)
				}
				cell = padCell(cell, cw)
				switch {
				case isCur && (focused || ln == 0):
					cell = widget.Selected(cell)
				case isHov:
					cell = widget.Hovered(ctx, cell)
				}
				rowBuf.WriteString(cell)
				if c < 6 {
					rowBuf.WriteString(faint.Render("│"))
				}
			}
			lines = append(lines, rowBuf.String())
		}
	}
	return strings.Join(lines, "\n")
}

func renderCellHeader(d plan.Date, entries []plan.Entry, inMonth, isToday bool, cw int) string {
	num := fmt.Sprintf("%2d", d.Day)
	switch {
	case isToday:
		num = todayStyle.Render(num)
	case !inMonth:
		num = faint.Render(num)
	default:
		num = bold.Render(num)
	}
	if cw < 6 || len(entries) == 0 {
		return num
	}
	var pending, done, bdays, hols, events int
	for _, e := range entries {
		switch {
		case e.Item.Kind == plan.KindBirthday || (e.Item.Kind == plan.KindEvent && e.Item.OriginYear > 0):
			bdays++
		case e.Item.Kind == plan.KindHoliday:
			hols++
		case e.Item.Kind.IsEvent():
			events++
		case e.Status == plan.StatusDone:
			done++
		case e.Status == plan.StatusPending:
			pending++
		}
	}
	var badges []string
	if bdays > 0 {
		badges = append(badges, magentaStyle.Render("★"))
	}
	if hols > 0 {
		badges = append(badges, cyanStyle.Render("✦"))
	}
	if events > 0 {
		badges = append(badges, blueStyle.Render("◆"))
	}
	if pending > 0 {
		badges = append(badges, fmt.Sprintf("·%d", pending))
	}
	if done > 0 {
		badges = append(badges, greenStyle.Render(fmt.Sprintf("✓%d", done)))
	}
	if len(badges) == 0 {
		return num
	}
	return num + " " + strings.Join(badges, " ")
}

func renderCellItem(entries []plan.Entry, idx, capRows int, inMonth bool, cw int) string {
	if idx >= len(entries) {
		return ""
	}
	if idx == capRows-1 && len(entries) > capRows {
		return faint.Render(fmt.Sprintf("+%d more", len(entries)-idx))
	}
	e := entries[idx]
	var mark string
	switch {
	case e.Item.Kind == plan.KindBirthday || (e.Item.Kind == plan.KindEvent && e.Item.OriginYear > 0):
		mark = magentaStyle.Render("★")
	case e.Item.Kind == plan.KindHoliday:
		mark = cyanStyle.Render("✦")
	case e.Item.Kind.IsEvent():
		mark = blueStyle.Render("◆")
	case e.Status == plan.StatusDone:
		mark = greenStyle.Render("✓")
	case e.Status == plan.StatusSkipped:
		mark = faint.Render("–")
	case e.Status == plan.StatusProjected:
		mark = faint.Render("◌")
	default:
		mark = "·"
	}
	title := e.Item.Title
	switch {
	case e.Status == plan.StatusDone:
		title = strike.Render(title)
	case e.Status == plan.StatusSkipped || e.Status == plan.StatusProjected || !inMonth:
		title = faint.Render(title)
	}
	return ansi.Truncate(mark+" "+title, cw, "…")
}

func padCell(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	if gap := w - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}
