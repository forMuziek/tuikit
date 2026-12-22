package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"tui"
	"tui/plan"
	"tui/widget"
)

type itemRow struct {
	id     string
	header bool
	title  string
	item   plan.Item
}

type ItemsView struct {
	widget.List[itemRow]
	shell  *Shell
	filter string
	shown  int
	total  int
}

func newItemsView(s *Shell) *ItemsView {
	v := &ItemsView{shell: s}
	v.Skip = func(r itemRow) bool { return r.header }
	v.Row = func(r itemRow, w int) string {
		if r.header {
			fill := w - len([]rune(r.title)) - 4
			styled := bold.Render(r.title)
			if fill < 1 {
				return styled
			}
			return faint.Render("── ") + styled + faint.Render(" "+strings.Repeat("─", fill))
		}
		return renderDistinctItemRow(r.item, w)
	}
	v.OnEnter = func(ctx *tui.Ctx, r itemRow) tea.Cmd {
		if !r.header {
			v.shell.openEdit(ctx, r.item)
		}
		return nil
	}
	return v
}

func renderDistinctItemRow(it plan.Item, w int) string {
	var icon string
	if it.Kind.IsEvent() {
		switch {
		case it.Kind == plan.KindBirthday || it.OriginYear > 0:
			icon = magentaStyle.Render("★") + " "
		case it.Kind == plan.KindHoliday:
			icon = cyanStyle.Render("✦") + " "
		default:
			icon = blueStyle.Render("◆") + " "
		}
	} else if it.Rule.Freq == plan.FreqAnytime {
		icon = "[+] "
	} else {
		icon = "[ ] "
	}

	dot := ""
	if it.Color > 0 {
		dot = tint(it.Color, "●") + " "
	}

	title := it.Title
	if it.Category != "" {
		title += " " + faint.Render("["+it.Category+"]")
	}

	detail := it.Rule.Format()
	if (it.Kind == plan.KindBirthday || it.Kind == plan.KindEvent) && it.OriginYear > 0 {
		detail = fmt.Sprintf("%s · %d", detail, it.OriginYear)
	}
	return widget.Line("  "+icon+dot+title, faint.Render(detail), w)
}

func matchesItemFilter(it plan.Item, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	return strings.Contains(strings.ToLower(it.Title), q) ||
		strings.Contains(strings.ToLower(it.Category), q) ||
		strings.Contains(strings.ToLower(it.Notes), q) ||
		strings.Contains(strings.ToLower(it.Rule.Format()), q) ||
		strings.Contains(strings.ToLower(it.Rule.Summary()), q) ||
		strings.Contains(strings.ToLower(it.Rule.Cadence().Label()), q) ||
		strings.Contains(strings.ToLower(string(it.Kind)), q)
}

func (v *ItemsView) Rebuild(items []plan.Item, filter string) {
	v.filter = filter
	v.total = len(items)

	byCadence := make(map[plan.Cadence][]plan.Item)
	var bdays, holidays []plan.Item
	shown := 0
	for _, it := range items {
		if !matchesItemFilter(it, filter) {
			continue
		}
		shown++
		switch {
		case it.Kind == plan.KindBirthday || (it.Kind == plan.KindEvent && it.OriginYear > 0):
			bdays = append(bdays, it)
		case it.Kind == plan.KindHoliday:
			holidays = append(holidays, it)
		default:
			c := it.Rule.Cadence()
			byCadence[c] = append(byCadence[c], it)
		}
	}
	v.shown = shown

	var rows []itemRow
	addSec := func(key, label string, list []plan.Item) {
		if len(list) == 0 {
			return
		}
		rows = append(rows, itemRow{
			id:     "hdr:" + key,
			header: true,
			title:  fmt.Sprintf("%s (%d)", label, len(list)),
		})
		for _, it := range list {
			rows = append(rows, itemRow{
				id:   fmt.Sprintf("item:%d", it.ID),
				item: it,
			})
		}
	}
	for _, c := range []plan.Cadence{
		plan.CadenceAsNeeded,
		plan.CadenceDaily,
		plan.CadenceWeekly,
		plan.CadenceMonthly,
		plan.CadenceQuarterly,
		plan.CadenceYearly,
		plan.CadenceOnce,
	} {
		addSec(string(c), c.Label(), byCadence[c])
	}
	addSec("birthdays", "Birthdays", bdays)
	addSec("holidays", "Holidays", holidays)

	v.SetItems(rows, func(a, b itemRow) bool { return a.id == b.id })
}

func (v *ItemsView) SelectedItem() (plan.Item, bool) {
	r, ok := v.Selected()
	if !ok || r.header {
		return plan.Item{}, false
	}
	return r.item, true
}

func (v *ItemsView) SelectedEntry() (plan.Entry, bool) {
	it, ok := v.SelectedItem()
	if !ok {
		return plan.Entry{}, false
	}
	st := plan.StatusPending
	if it.Kind.IsEvent() {
		st = plan.StatusEvent
	}
	return plan.Entry{Item: it, Status: st}, true
}

func (v *ItemsView) Title() string {
	if v.filter != "" {
		return fmt.Sprintf("All Items (%d/%d) / %s", v.shown, v.total, v.filter)
	}
	return fmt.Sprintf("All Items (%d)", v.total)
}

func (v *ItemsView) Commands() []tui.CommandGroup {
	itemCmd := func(label, key string, fn func(*tui.Ctx, plan.Item) tea.Cmd) tui.Command {
		return tui.Command{
			Label: label,
			Key:   key,
			Do: func(ctx *tui.Ctx) tea.Cmd {
				it, ok := v.SelectedItem()
				if !ok {
					return v.shell.bar.Say("No item selected")
				}
				return fn(ctx, it)
			},
		}
	}
	return []tui.CommandGroup{{
		Name: "Item",
		Commands: []tui.Command{
			itemCmd("Edit item…", "e", func(ctx *tui.Ctx, it plan.Item) tea.Cmd { v.shell.openEdit(ctx, it); return nil }),
			itemCmd("Delete item…", "d", func(ctx *tui.Ctx, it plan.Item) tea.Cmd { v.shell.confirmDelete(ctx, it); return nil }),
			{Label: "Add item…", Key: "a", Do: func(ctx *tui.Ctx) tea.Cmd { v.shell.openAddOn(ctx, v.shell.today); return nil }},
		},
	}}
}

func (v *ItemsView) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tea.KeyPressMsg:
		if !ctx.Focused() {
			break
		}
		switch m.String() {
		case "e":
			if it, ok := v.SelectedItem(); ok {
				ctx.Stop()
				v.shell.openEdit(ctx, it)
				return nil
			}
		case "d":
			if it, ok := v.SelectedItem(); ok {
				ctx.Stop()
				v.shell.confirmDelete(ctx, it)
				return nil
			}
		case "space", "x":
			if e, ok := v.SelectedEntry(); ok {
				if e.Item.Rule.Freq == plan.FreqAnytime || (e.Item.Rule.Freq == plan.FreqOnce && e.Item.Rule.Anchor.IsZero()) {
					ctx.Stop()
					return v.shell.toggleEntry(ctx, e)
				}
				if !e.Item.Kind.IsEvent() {
					ctx.Stop()
					return v.shell.bar.Say("Press e/enter to edit, or 1/2/3 to check off on calendar")
				}
			}
		case "left", "right", "h", "l":
			ctx.Stop()
			return nil
		}
	}
	return v.List.Update(ctx, msg)
}

func (v *ItemsView) Render(ctx *tui.Ctx, w, h int) string {
	if len(v.Items) == 0 {
		if v.filter != "" {
			return faint.Render("No items match filter. Esc clears it.")
		}
		return faint.Render("No items yet. Press a to add a chore or event.")
	}
	return v.List.Render(ctx, w, h)
}
