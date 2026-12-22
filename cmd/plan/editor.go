package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"tui"
	"tui/plan"
	"tui/widget"
)

type dialogField int

const (
	fTitle dialogField = iota
	fKind
	fRepeat
	fOnceDate
	fEvery
	fWeekdays
	fQuarterMonth
	fYearMonth
	fMatchMode
	fDayOfMonth
	fOrdinal
	fNthWeekday
	fDatesPreset
	fDatesInput
	fEasterOffset
	fStarts
	fBirthYear
	fPreview
	fAnchorMode
	fDeadline
	fLead
	fEffort
	fCat
	fColor
	fNotes
	fError
	fButtons
)

const dialogLabelW = 12

type datesPresetDef struct {
	label string
	expr  string
}

var (
	kindChoices  = []plan.Kind{plan.KindChore, plan.KindBirthday, plan.KindHoliday, plan.KindEvent}
	freqChoices  = []plan.Freq{plan.FreqAnytime, plan.FreqOnce, plan.FreqDaily, plan.FreqWeekly, plan.FreqMonthly, plan.FreqQuarterly, plan.FreqYearly, plan.FreqDates, plan.FreqEaster}
	ordChoices   = []int{1, 2, 3, 4, -1}
	leadChoices  = []int{0, 1, 3, 7, 10, 14, 30, 60}
	easterPreset = []int{-2, 0, 1, 39, 49}
	weekdayOrder = []time.Weekday{
		time.Monday, time.Tuesday, time.Wednesday, time.Thursday,
		time.Friday, time.Saturday, time.Sunday,
	}
	monthAbbr = []string{"", "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
	datesPresets = []datesPresetDef{
		{label: "Custom", expr: ""},
		{label: "Quarterly 1st (Jan/Apr/Jul/Oct 1)", expr: "jan 1, apr 1, jul 1, oct 1"},
		{label: "Quarterly 15th (Jan/Apr/Jul/Oct 15)", expr: "jan 15, apr 15, jul 15, oct 15"},
		{label: "Quarterly end (Mar 31/Jun 30/Sep 30/Dec 31)", expr: "mar 31, jun 30, sep 30, dec 31"},
		{label: "Semi-annual (Jan 1, Jul 1)", expr: "jan 1, jul 1"},
	}
)

type ItemDialog struct {
	editID    int64
	createdAt time.Time
	ref       plan.Date
	today     plan.Date
	field     dialogField

	titleIn    widget.Input
	onceDateIn widget.Input
	datesIn    widget.Input
	yearIn     widget.Input
	catIn      widget.Input
	notesIn    widget.Input

	kind         plan.Kind
	freq         plan.Freq
	interval     int
	anchor       plan.Date
	weekdays     plan.WeekdayMask
	wdCur        int
	months       plan.MonthMask
	monCur       int
	quarterMonth int
	qmManual     bool
	byWeekday    bool
	day          int
	lastNumDay   int
	nth          int
	nthWeekday   time.Weekday
	datesPreset  int
	easterOffset int

	mode       plan.AnchorMode
	deadline   bool
	leadDays   int
	leadManual bool
	effort     plan.Effort
	color      int

	numBuf  string
	saveErr string

	OnSave   func(ctx *tui.Ctx, it plan.Item) tea.Cmd
	OnCancel func(ctx *tui.Ctx) tea.Cmd
}

func newItemDialog() *ItemDialog {
	d := &ItemDialog{}
	d.titleIn.Placeholder = "e.g. Water plants, Alex birthday"
	d.onceDateIn.Placeholder = "YYYY-MM-DD, dec 20, or empty = one-off todo"
	d.datesIn.Placeholder = "e.g. jan 15, apr 15, jul 15, oct 15"
	d.yearIn.Placeholder = "optional — leave empty if unknown"
	d.catIn.Placeholder = "optional (home, work, health)"
	d.notesIn.Placeholder = "optional notes"
	return d
}

func (*ItemDialog) Focusable() bool { return true }

func (d *ItemDialog) Title() string {
	if d.editID == 0 {
		return "New Item"
	}
	return "Edit Item"
}

func (d *ItemDialog) Measure(maxW, maxH int) (int, int) {
	return min(78, maxW), min(len(d.visibleRows()), maxH)
}

func weekdayIndex(wd time.Weekday) int {
	for i, w := range weekdayOrder {
		if w == wd {
			return i
		}
	}
	return 0
}

func singleMonthMask(mask plan.MonthMask) (time.Month, bool) {
	mask &= 0x0FFF
	if mask == 0 || mask&(mask-1) != 0 {
		return 0, false
	}
	for m := time.January; m <= time.December; m++ {
		if mask.Has(m) {
			return m, true
		}
	}
	return 0, false
}

func (d *ItemDialog) firstSelectedMonth() time.Month {
	for m := time.January; m <= time.December; m++ {
		if d.months.Has(m) {
			return m
		}
	}
	if !d.ref.IsZero() {
		return d.ref.Month
	}
	if !d.today.IsZero() {
		return d.today.Month
	}
	return time.January
}

func clampDayForMonth(day int, m time.Month) int {
	dim := plan.DaysInMonth(2024, m)
	if day <= 0 {
		return 1
	}
	return min(day, dim)
}

func maxEveryFor(freq plan.Freq) int {
	switch freq {
	case plan.FreqDaily:
		return 365
	case plan.FreqWeekly:
		return 52
	case plan.FreqMonthly:
		return 24
	case plan.FreqQuarterly:
		return 4
	case plan.FreqYearly:
		return 20
	}
	return 1
}

func (d *ItemDialog) maxDayForCurrent() int {
	if d.freq == plan.FreqYearly {
		if m, ok := singleMonthMask(d.months); ok {
			return plan.DaysInMonth(2024, m)
		}
	}
	return 31
}

func (d *ItemDialog) clampDayForCurrent() {
	maxD := d.maxDayForCurrent()
	if d.lastNumDay <= 0 {
		d.lastNumDay = 1
	} else if d.lastNumDay > maxD {
		d.lastNumDay = maxD
	}
	if d.kind == plan.KindBirthday && d.day < 1 {
		d.day = d.lastNumDay
	}
	if d.day > maxD {
		d.day = maxD
	}
}

func (d *ItemDialog) syncQuarterAutoMonth() {
	if d.freq != plan.FreqQuarterly || d.qmManual {
		return
	}
	if (d.byWeekday && d.nth == -1) || (!d.byWeekday && d.day == -1) {
		d.quarterMonth = 3
	} else {
		d.quarterMonth = 1
	}
}

func (d *ItemDialog) OpenNew(ref, today plan.Date) {
	if ref.IsZero() {
		ref = today
	}
	d.editID = 0
	d.createdAt = time.Time{}
	d.ref = ref
	d.today = today
	d.field = fTitle

	d.titleIn.SetValue("")
	d.onceDateIn.SetValue("")
	d.datesIn.SetValue("")
	d.yearIn.SetValue("")
	d.catIn.SetValue("")
	d.notesIn.SetValue("")

	d.kind = plan.KindChore
	d.freq = plan.FreqAnytime
	d.interval = 1
	d.anchor = ref
	d.weekdays = plan.WeekdayBit(ref.Weekday())
	d.wdCur = weekdayIndex(ref.Weekday())
	d.months = plan.MonthBit(ref.Month)
	d.monCur = int(ref.Month - 1)
	d.quarterMonth = 1
	d.qmManual = false
	d.byWeekday = false
	d.day = ref.Day
	d.lastNumDay = ref.Day
	d.nth = 1
	d.nthWeekday = ref.Weekday()
	d.datesPreset = 0
	d.easterOffset = 0

	d.mode = plan.AnchorFixed
	d.deadline = false
	d.leadDays = 0
	d.leadManual = false
	d.effort = plan.EffortSmall
	d.color = 0

	d.numBuf = ""
	d.saveErr = ""
}

func (d *ItemDialog) OpenEdit(it plan.Item, today plan.Date) {
	d.editID = it.ID
	d.createdAt = it.CreatedAt
	d.today = today
	d.ref = it.Rule.Anchor
	if d.ref.IsZero() {
		d.ref = today
	}
	d.field = fTitle

	d.kind = it.Kind
	if d.kind == plan.KindEvent && it.OriginYear > 0 {
		d.kind = plan.KindBirthday
	}

	d.titleIn.SetValue(it.Title)
	d.onceDateIn.SetValue("")
	d.datesIn.SetValue("")
	if it.OriginYear > 0 {
		d.yearIn.SetValue(strconv.Itoa(it.OriginYear))
	} else {
		d.yearIn.SetValue("")
	}
	d.catIn.SetValue(it.Category)
	d.notesIn.SetValue(it.Notes)

	r := it.Rule
	d.freq = r.Freq
	if d.freq == "" {
		d.freq = plan.FreqOnce
	}
	d.interval = max(1, r.Interval)
	d.anchor = r.Anchor
	if d.anchor.IsZero() || (d.kind == plan.KindBirthday && it.OriginYear > 0) {
		d.anchor = today
	}

	d.weekdays = r.Weekdays
	if d.weekdays == 0 {
		d.weekdays = plan.WeekdayBit(d.anchor.Weekday())
	}
	d.wdCur = weekdayIndex(d.anchor.Weekday())
	for i, wd := range weekdayOrder {
		if d.weekdays.Has(wd) {
			d.wdCur = i
			break
		}
	}

	mask := r.Months & 0x0FFF
	if mask == 0 {
		if r.Month >= time.January && r.Month <= time.December {
			mask = plan.MonthBit(r.Month)
		} else {
			mask = plan.MonthBit(d.anchor.Month)
		}
	}
	d.months = mask
	d.monCur = int(d.firstSelectedMonth() - 1)

	d.quarterMonth = r.QuarterMonth
	if d.quarterMonth < 1 || d.quarterMonth > 3 {
		if r.Nth == -1 || r.Day == -1 {
			d.quarterMonth = 3
		} else {
			d.quarterMonth = 1
		}
	}
	d.qmManual = true

	d.nth = r.Nth
	d.nthWeekday = r.Weekday
	if d.nth == 0 {
		d.nth = 1
		d.nthWeekday = d.anchor.Weekday()
		d.byWeekday = false
	} else {
		d.byWeekday = true
	}

	d.day = r.Day
	if d.day == 0 {
		if r.Freq == plan.FreqQuarterly {
			d.day = 1
		} else {
			d.day = d.anchor.Day
		}
	}
	if d.day > 0 {
		d.lastNumDay = d.day
	} else {
		d.lastNumDay = 15
	}

	d.datesPreset = 0
	if r.Freq == plan.FreqOnce && !r.Anchor.IsZero() {
		d.onceDateIn.SetValue(r.Anchor.String())
	}
	if r.Freq == plan.FreqDates && len(r.Dates) > 0 {
		var parts []string
		for _, md := range r.Dates {
			parts = append(parts, fmt.Sprintf("%s %d", monthAbbr[md.Month], md.Day))
		}
		expr := strings.Join(parts, ", ")
		d.datesIn.SetValue(expr)
		for i, p := range datesPresets {
			if i > 0 && p.expr == expr {
				d.datesPreset = i
				break
			}
		}
	}
	d.easterOffset = r.Offset

	d.mode = r.Mode
	if d.mode == "" {
		d.mode = plan.AnchorFixed
	}
	d.deadline = r.Deadline
	d.leadDays = r.LeadDays
	d.leadManual = true
	d.effort = it.Effort
	if d.effort == 0 {
		d.effort = plan.EffortSmall
	}
	d.color = it.Color
	d.numBuf = ""
	d.saveErr = ""
}

func (d *ItemDialog) visibleRows() []dialogField {
	rows := []dialogField{fTitle, fKind, fRepeat}
	switch d.freq {
	case plan.FreqAnytime:
	case plan.FreqOnce:
		rows = append(rows, fOnceDate)
	case plan.FreqDaily:
		rows = append(rows, fEvery, fStarts)
	case plan.FreqWeekly:
		rows = append(rows, fEvery, fWeekdays, fStarts)
	case plan.FreqMonthly:
		rows = append(rows, fEvery, fMatchMode)
		if d.byWeekday {
			rows = append(rows, fOrdinal, fNthWeekday)
		} else {
			rows = append(rows, fDayOfMonth)
		}
		rows = append(rows, fStarts)
	case plan.FreqQuarterly:
		rows = append(rows, fEvery, fQuarterMonth, fMatchMode)
		if d.byWeekday {
			rows = append(rows, fOrdinal, fNthWeekday)
		} else {
			rows = append(rows, fDayOfMonth)
		}
		if d.kind != plan.KindBirthday && d.kind != plan.KindHoliday {
			rows = append(rows, fStarts)
		}
	case plan.FreqYearly:
		if d.kind == plan.KindBirthday {
			rows = append(rows, fYearMonth, fDayOfMonth, fBirthYear)
		} else {
			rows = append(rows, fEvery, fYearMonth, fMatchMode)
			if d.byWeekday {
				rows = append(rows, fOrdinal, fNthWeekday)
			} else {
				rows = append(rows, fDayOfMonth)
			}
			if d.kind != plan.KindHoliday {
				rows = append(rows, fStarts)
			}
		}
	case plan.FreqDates:
		rows = append(rows, fDatesPreset, fDatesInput)
	case plan.FreqEaster:
		rows = append(rows, fEasterOffset)
	}

	rows = append(rows, fPreview)

	if d.kind == plan.KindChore {
		if d.freq != plan.FreqAnytime {
			if d.freq != plan.FreqOnce {
				rows = append(rows, fAnchorMode)
			}
			rows = append(rows, fDeadline, fLead)
		}
		rows = append(rows, fEffort)
	} else {
		rows = append(rows, fLead)
	}

	rows = append(rows, fCat, fColor, fNotes, fError, fButtons)
	return rows
}

func fieldFocusable(f dialogField) bool {
	switch f {
	case fPreview, fError, fButtons:
		return false
	}
	return true
}

func (d *ItemDialog) focusField(f dialogField) {
	if fieldFocusable(f) {
		d.field = f
		d.numBuf = ""
	}
}

func (d *ItemDialog) moveField(dir int) {
	rows := d.visibleRows()
	var focusable []dialogField
	for _, f := range rows {
		if fieldFocusable(f) {
			focusable = append(focusable, f)
		}
	}
	if len(focusable) == 0 {
		return
	}
	idx := slices.Index(focusable, d.field)
	if idx < 0 {
		if dir >= 0 {
			d.focusField(focusable[0])
		} else {
			d.focusField(focusable[len(focusable)-1])
		}
		return
	}
	next := (idx + dir + len(focusable)) % len(focusable)
	d.focusField(focusable[next])
}

func (d *ItemDialog) activeInput() *widget.Input {
	switch d.field {
	case fTitle:
		return &d.titleIn
	case fOnceDate:
		return &d.onceDateIn
	case fDatesInput:
		return &d.datesIn
	case fBirthYear:
		return &d.yearIn
	case fCat:
		return &d.catIn
	case fNotes:
		return &d.notesIn
	}
	return nil
}

func (d *ItemDialog) parseYearInput() (int, error) {
	raw := strings.TrimSpace(d.yearIn.Value())
	if raw == "" {
		return 0, nil
	}
	y, err := strconv.Atoi(raw)
	if err != nil || y < 1850 || y > 2100 {
		return 0, fmt.Errorf("birth year must be empty or 1850..2100")
	}
	return y, nil
}

func (d *ItemDialog) buildRule() (plan.Rule, int, error) {
	var yr int
	if d.kind == plan.KindBirthday {
		var err error
		yr, err = d.parseYearInput()
		if err != nil {
			return plan.Rule{}, 0, err
		}
	}

	r := plan.Rule{
		Freq: d.freq,
		Mode: plan.AnchorFixed,
	}
	if d.kind == plan.KindChore && d.freq != plan.FreqAnytime {
		if r.Freq != plan.FreqOnce {
			r.Mode = d.mode
		}
		r.Deadline = d.deadline
	}
	if d.freq != plan.FreqAnytime {
		r.LeadDays = d.leadDays
	} else {
		r.Mode = ""
	}

	switch d.freq {
	case plan.FreqAnytime:
	case plan.FreqOnce:
		dt, err := plan.ParseDateFlex(d.onceDateIn.Value(), d.today)
		if err != nil {
			return plan.Rule{}, 0, err
		}
		r.Anchor = dt
	case plan.FreqDaily:
		r.Interval = d.interval
		r.Anchor = d.anchor
	case plan.FreqWeekly:
		r.Interval = d.interval
		r.Weekdays = d.weekdays
		r.Anchor = d.anchor
	case plan.FreqMonthly:
		r.Interval = d.interval
		r.Anchor = d.anchor
		if d.byWeekday {
			r.Nth = d.nth
			r.Weekday = d.nthWeekday
		} else {
			r.Day = d.day
		}
	case plan.FreqQuarterly:
		r.Interval = d.interval
		r.QuarterMonth = d.quarterMonth
		if d.kind != plan.KindBirthday && d.kind != plan.KindHoliday {
			r.Anchor = d.anchor
		}
		if d.byWeekday {
			r.Nth = d.nth
			r.Weekday = d.nthWeekday
		} else {
			r.Day = d.day
		}
	case plan.FreqYearly:
		r.Interval = d.interval
		if d.kind == plan.KindBirthday {
			r.Interval = 1
			m := d.firstSelectedMonth()
			r.Month = m
			r.Day = clampDayForMonth(d.day, m)
			if yr > 0 {
				r.Anchor = plan.MonthDay{Month: m, Day: r.Day}.InYear(yr)
			}
		} else {
			if m, ok := singleMonthMask(d.months); ok {
				r.Month = m
			} else {
				r.Months = d.months
			}
			if d.byWeekday {
				r.Nth = d.nth
				r.Weekday = d.nthWeekday
			} else {
				r.Day = d.day
			}
			if d.kind != plan.KindHoliday {
				r.Anchor = d.anchor
			}
		}
	case plan.FreqDates:
		mds, err := plan.ParseMonthDayList(d.datesIn.Value())
		if err != nil {
			return plan.Rule{}, 0, err
		}
		r.Dates = mds
		if d.kind != plan.KindHoliday {
			r.Anchor = d.anchor
		}
	case plan.FreqEaster:
		r.Offset = d.easterOffset
		if d.kind == plan.KindChore {
			r.Anchor = d.anchor
		}
	}

	if err := r.Validate(); err != nil {
		return plan.Rule{}, 0, err
	}
	return r, yr, nil
}

func (d *ItemDialog) toggleWeekday(wd time.Weekday) {
	next := d.weekdays ^ plan.WeekdayBit(wd)
	if next != 0 {
		d.weekdays = next
	}
}

func (d *ItemDialog) toggleYearMonth(m time.Month) {
	next := d.months ^ plan.MonthBit(m)
	if next != 0 {
		d.months = next
		d.clampDayForCurrent()
	}
}

func (d *ItemDialog) stepStarts(dir int) {
	switch d.freq {
	case plan.FreqDaily, plan.FreqWeekly:
		d.anchor = d.anchor.AddDays(dir)
	case plan.FreqMonthly:
		d.anchor = d.anchor.AddMonthsClamped(dir, 1)
	case plan.FreqQuarterly:
		q := d.anchor.Year*4 + int(d.anchor.Month-1)/3 + dir
		y := q / 4
		rem := q % 4
		if rem < 0 {
			rem += 4
			y--
		}
		d.anchor = plan.NewDate(y, time.Month(rem*3+1), 1)
	case plan.FreqYearly:
		y := max(1900, min(2200, d.anchor.Year+dir))
		d.anchor = plan.NewDate(y, time.January, 1)
	}
}

func (d *ItemDialog) applyKindChange() {
	switch d.kind {
	case plan.KindBirthday:
		d.freq = plan.FreqYearly
		d.interval = 1
		d.byWeekday = false
		m := d.firstSelectedMonth()
		d.months = plan.MonthBit(m)
		d.monCur = int(m - 1)
		d.clampDayForCurrent()
		if !d.leadManual && d.leadDays == 0 {
			d.leadDays = 7
		}
	case plan.KindHoliday:
		if d.freq == plan.FreqAnytime || (d.freq == plan.FreqOnce && strings.TrimSpace(d.onceDateIn.Value()) == "") {
			d.freq = plan.FreqYearly
		}
		if !d.leadManual && d.leadDays == 0 {
			d.leadDays = 7
		}
	case plan.KindEvent:
		if d.freq == plan.FreqAnytime {
			d.freq = plan.FreqOnce
		}
	}
}

func (d *ItemDialog) applyFreqChange() {
	d.interval = max(1, min(maxEveryFor(d.freq), d.interval))
	switch d.freq {
	case plan.FreqQuarterly:
		d.syncQuarterAutoMonth()
	case plan.FreqYearly:
		d.clampDayForCurrent()
	case plan.FreqDates:
		if strings.TrimSpace(d.datesIn.Value()) == "" {
			d.datesPreset = 2
			d.datesIn.SetValue(datesPresets[2].expr)
		}
	}
}

func (d *ItemDialog) stepChoice(dir int) {
	d.numBuf = ""
	d.saveErr = ""
	switch d.field {
	case fKind:
		idx := max(0, slices.Index(kindChoices, d.kind))
		d.kind = kindChoices[(idx+dir+len(kindChoices))%len(kindChoices)]
		d.applyKindChange()

	case fRepeat:
		if d.kind == plan.KindBirthday {
			return
		}
		idx := max(0, slices.Index(freqChoices, d.freq))
		for i := 0; i < len(freqChoices); i++ {
			idx = (idx + dir + len(freqChoices)) % len(freqChoices)
			cand := freqChoices[idx]
			if d.kind.IsEvent() && cand == plan.FreqAnytime {
				continue
			}
			d.freq = cand
			break
		}
		d.applyFreqChange()

	case fEvery:
		d.interval = max(1, min(maxEveryFor(d.freq), d.interval+dir))

	case fQuarterMonth:
		d.qmManual = true
		d.quarterMonth = ((d.quarterMonth - 1 + dir + 3) % 3) + 1

	case fYearMonth:
		if d.kind == plan.KindBirthday {
			m := time.Month((int(d.firstSelectedMonth()-1)+dir+12)%12 + 1)
			d.months = plan.MonthBit(m)
			d.monCur = int(m - 1)
			d.clampDayForCurrent()
		}

	case fMatchMode:
		d.byWeekday = !d.byWeekday
		d.syncQuarterAutoMonth()

	case fDayOfMonth:
		maxD := d.maxDayForCurrent()
		if d.kind == plan.KindBirthday {
			if d.day < 1 {
				d.day = 1
			}
			d.day = ((d.day - 1 + dir + maxD) % maxD) + 1
			d.lastNumDay = d.day
			return
		}
		if dir > 0 {
			switch {
			case d.day == -1:
				d.day = 1
			case d.day >= maxD:
				d.day = -1
			default:
				d.day++
			}
		} else {
			switch {
			case d.day == -1:
				d.day = maxD
			case d.day <= 1:
				d.day = -1
			default:
				d.day--
			}
		}
		if d.day > 0 {
			d.lastNumDay = d.day
		}
		d.syncQuarterAutoMonth()

	case fOrdinal:
		idx := max(0, slices.Index(ordChoices, d.nth))
		d.nth = ordChoices[(idx+dir+len(ordChoices))%len(ordChoices)]
		d.syncQuarterAutoMonth()

	case fNthWeekday:
		idx := weekdayIndex(d.nthWeekday)
		d.nthWeekday = weekdayOrder[(idx+dir+len(weekdayOrder))%len(weekdayOrder)]

	case fDatesPreset:
		d.datesPreset = (d.datesPreset + dir + len(datesPresets)) % len(datesPresets)
		if d.datesPreset > 0 {
			d.datesIn.SetValue(datesPresets[d.datesPreset].expr)
		}

	case fEasterOffset:
		d.easterOffset = max(-180, min(180, d.easterOffset+dir))

	case fStarts:
		d.stepStarts(dir)

	case fAnchorMode:
		if d.mode == plan.AnchorFixed {
			d.mode = plan.AnchorAfterDone
		} else {
			d.mode = plan.AnchorFixed
		}

	case fDeadline:
		d.deadline = !d.deadline
		if d.deadline && !d.leadManual && d.leadDays == 0 {
			d.leadDays = 7
		}

	case fLead:
		d.leadManual = true
		opts := slices.Clone(leadChoices)
		if !slices.Contains(opts, d.leadDays) {
			opts = append(opts, d.leadDays)
			slices.Sort(opts)
		}
		idx := max(0, slices.Index(opts, d.leadDays))
		d.leadDays = opts[(idx+dir+len(opts))%len(opts)]

	case fEffort:
		effs := []plan.Effort{plan.EffortSmall, plan.EffortMedium, plan.EffortLarge}
		idx := max(0, slices.Index(effs, d.effort))
		d.effort = effs[(idx+dir+len(effs))%len(effs)]

	case fColor:
		n := len(colorNames)
		d.color = (d.color + dir + n) % n
	}
}

func (d *ItemDialog) stepEasterPreset(dir int) {
	cur := d.easterOffset
	d.numBuf = ""
	d.saveErr = ""
	idx := slices.Index(easterPreset, cur)
	if idx < 0 {
		if dir >= 0 {
			for _, p := range easterPreset {
				if p > cur {
					d.easterOffset = p
					return
				}
			}
			d.easterOffset = easterPreset[0]
			return
		}
		for i := len(easterPreset) - 1; i >= 0; i-- {
			if easterPreset[i] < cur {
				d.easterOffset = easterPreset[i]
				return
			}
		}
		d.easterOffset = easterPreset[len(easterPreset)-1]
		return
	}
	d.easterOffset = easterPreset[(idx+dir+len(easterPreset))%len(easterPreset)]
}

func (d *ItemDialog) applyNumBuf() {
	switch d.field {
	case fEvery:
		if d.numBuf == "" {
			d.interval = 1
			return
		}
		if v, err := strconv.Atoi(d.numBuf); err == nil {
			d.interval = max(1, min(maxEveryFor(d.freq), v))
		}
	case fDayOfMonth:
		if d.numBuf == "" {
			d.day = 1
			d.lastNumDay = 1
			d.syncQuarterAutoMonth()
			return
		}
		if v, err := strconv.Atoi(d.numBuf); err == nil {
			maxD := d.maxDayForCurrent()
			d.day = max(1, min(maxD, v))
			d.lastNumDay = d.day
			d.syncQuarterAutoMonth()
		}
	case fLead:
		d.leadManual = true
		if d.numBuf == "" {
			d.leadDays = 0
			return
		}
		if v, err := strconv.Atoi(d.numBuf); err == nil {
			d.leadDays = max(0, min(365, v))
		}
	case fEasterOffset:
		if d.numBuf == "" || d.numBuf == "-" {
			d.easterOffset = 0
			return
		}
		if v, err := strconv.Atoi(d.numBuf); err == nil {
			d.easterOffset = max(-180, min(180, v))
		}
	}
}

func (d *ItemDialog) handleNumericKey(key string) bool {
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		if d.numBuf == "" && key == "0" && (d.field == fEvery || d.field == fDayOfMonth) {
			return true
		}
		maxLen := 3
		if strings.HasPrefix(d.numBuf, "-") {
			maxLen = 4
		}
		if len(d.numBuf) < maxLen {
			d.numBuf += key
			d.applyNumBuf()
		}
		d.saveErr = ""
		return true
	}
	switch key {
	case "backspace":
		if len(d.numBuf) > 0 {
			d.numBuf = d.numBuf[:len(d.numBuf)-1]
			d.applyNumBuf()
			d.saveErr = ""
		}
		return true
	case "-":
		if d.field == fEasterOffset {
			if strings.HasPrefix(d.numBuf, "-") {
				d.numBuf = strings.TrimPrefix(d.numBuf, "-")
			} else {
				d.numBuf = "-" + d.numBuf
			}
			d.applyNumBuf()
		} else {
			d.stepChoice(-1)
		}
		return true
	case "+":
		if d.field == fEasterOffset && strings.HasPrefix(d.numBuf, "-") {
			d.numBuf = strings.TrimPrefix(d.numBuf, "-")
			d.applyNumBuf()
		} else {
			d.stepChoice(1)
		}
		return true
	}
	return false
}

func (d *ItemDialog) trySave(ctx *tui.Ctx) tea.Cmd {
	title := strings.TrimSpace(d.titleIn.Value())
	if title == "" {
		d.saveErr = "Title cannot be empty"
		d.focusField(fTitle)
		return nil
	}
	rule, yr, err := d.buildRule()
	if err != nil {
		d.saveErr = err.Error()
		switch {
		case d.kind == plan.KindBirthday && strings.Contains(d.saveErr, "birth year"):
			d.focusField(fBirthYear)
		case d.freq == plan.FreqOnce:
			d.focusField(fOnceDate)
		case d.freq == plan.FreqDates:
			d.focusField(fDatesInput)
		case d.freq == plan.FreqYearly && !d.byWeekday:
			d.focusField(fDayOfMonth)
		default:
			d.focusField(fRepeat)
		}
		return nil
	}

	it := plan.Item{
		ID:         d.editID,
		Title:      title,
		Kind:       d.kind,
		Notes:      strings.TrimSpace(d.notesIn.Value()),
		Category:   strings.TrimSpace(d.catIn.Value()),
		Color:      d.color,
		Effort:     d.effort,
		OriginYear: yr,
		Rule:       rule,
		CreatedAt:  d.createdAt,
	}
	if d.OnSave != nil {
		return d.OnSave(ctx, it)
	}
	return nil
}

func (d *ItemDialog) Update(ctx *tui.Ctx, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tui.Outside:
		ctx.Stop()
		if d.OnCancel != nil {
			return d.OnCancel(ctx)
		}
		return nil

	case tui.Click:
		if msg.Button != tea.MouseLeft {
			return nil
		}
		ctx.Stop()
		rows := d.visibleRows()
		if msg.Y < 0 || msg.Y >= len(rows) {
			return nil
		}
		clicked := rows[msg.Y]
		switch clicked {
		case fPreview, fError:
			return nil
		case fButtons:
			if msg.X < 10 {
				return d.trySave(ctx)
			}
			if msg.X < 22 && d.OnCancel != nil {
				return d.OnCancel(ctx)
			}
			return nil
		}
		d.focusField(clicked)
		switch clicked {
		case fWeekdays:
			if idx := (msg.X - dialogLabelW) / 5; idx >= 0 && idx < 7 {
				d.wdCur = idx
				d.toggleWeekday(weekdayOrder[idx])
			}
		case fYearMonth:
			if d.kind == plan.KindBirthday {
				if msg.X >= dialogLabelW {
					d.stepChoice(1)
				}
			} else if idx := (msg.X - dialogLabelW) / 5; idx >= 0 && idx < 12 {
				d.monCur = idx
				d.toggleYearMonth(time.Month(idx + 1))
			}
		default:
			if d.activeInput() == nil && msg.X >= dialogLabelW {
				d.stepChoice(1)
			}
		}
		return nil

	case tea.PasteMsg:
		if !ctx.Focused() {
			return nil
		}
		if in := d.activeInput(); in != nil {
			in.Update(ctx, msg)
			if d.field == fDatesInput {
				d.datesPreset = 0
			}
			d.saveErr = ""
		}
		return nil

	case tea.KeyPressMsg:
		if !ctx.Focused() {
			return nil
		}
		key := msg.String()
		switch key {
		case "ctrl+c":
			return nil
		case "esc":
			ctx.Stop()
			if d.OnCancel != nil {
				return d.OnCancel(ctx)
			}
			return nil
		case "ctrl+s", "enter":
			ctx.Stop()
			return d.trySave(ctx)
		case "tab", "down":
			ctx.Stop()
			d.moveField(1)
			return nil
		case "shift+tab", "up":
			ctx.Stop()
			d.moveField(-1)
			return nil
		}

		ctx.Stop()
		if in := d.activeInput(); in != nil {
			in.Update(ctx, msg)
			ctx.Stop()
			if d.field == fDatesInput {
				d.datesPreset = 0
			}
			d.saveErr = ""
			return nil
		}

		switch d.field {
		case fWeekdays:
			d.handleWeekdaysKey(key)
			return nil
		case fYearMonth:
			if d.kind != plan.KindBirthday {
				d.handleMonthsKey(key)
				return nil
			}
		case fEvery, fDayOfMonth, fLead, fEasterOffset:
			if d.handleNumericKey(key) {
				return nil
			}
			if d.field == fDayOfMonth && d.kind != plan.KindBirthday && key == "space" {
				d.numBuf = ""
				if d.day == -1 {
					d.day = clampDayForMonth(d.lastNumDay, time.December)
					if d.freq == plan.FreqYearly {
						d.clampDayForCurrent()
					}
				} else {
					if d.day > 0 {
						d.lastNumDay = d.day
					}
					d.day = -1
				}
				d.syncQuarterAutoMonth()
				d.saveErr = ""
				return nil
			}
			if d.field == fEasterOffset && (key == "[" || key == "]") {
				if key == "[" {
					d.stepEasterPreset(-1)
				} else {
					d.stepEasterPreset(1)
				}
				return nil
			}
		case fStarts:
			if (d.freq == plan.FreqDaily || d.freq == plan.FreqWeekly) && (key == "[" || key == "]") {
				if key == "[" {
					d.stepStarts(-7)
				} else {
					d.stepStarts(7)
				}
				d.saveErr = ""
				return nil
			}
		}

		switch key {
		case "left", "h":
			d.stepChoice(-1)
		case "right", "l", "space":
			d.stepChoice(1)
		}
		return nil
	}
	return nil
}

func (d *ItemDialog) handleWeekdaysKey(key string) {
	d.saveErr = ""
	switch key {
	case "left", "h":
		d.wdCur = (d.wdCur + 6) % 7
	case "right", "l":
		d.wdCur = (d.wdCur + 1) % 7
	case "space":
		d.toggleWeekday(weekdayOrder[d.wdCur])
	case "o":
		d.weekdays = plan.WeekdayBit(weekdayOrder[d.wdCur])
	case "w":
		d.weekdays = plan.WeekdaysMask
	case "e":
		d.weekdays = plan.WeekendsMask
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '7' {
			idx := int(key[0] - '1')
			d.wdCur = idx
			d.toggleWeekday(weekdayOrder[idx])
		}
	}
}

func (d *ItemDialog) handleMonthsKey(key string) {
	d.saveErr = ""
	switch key {
	case "left", "h":
		d.monCur = (d.monCur + 11) % 12
	case "right", "l":
		d.monCur = (d.monCur + 1) % 12
	case "space":
		d.toggleYearMonth(time.Month(d.monCur + 1))
	case "o":
		d.months = plan.MonthBit(time.Month(d.monCur + 1))
		d.clampDayForCurrent()
	}
}

func (d *ItemDialog) renderPreview(valW int) string {
	rule, yr, err := d.buildRule()
	pad := strings.Repeat(" ", dialogLabelW)
	if err != nil {
		return pad + redStyle.Render(ansi.Truncate(err.Error(), valW, "…"))
	}
	if rule.Freq == plan.FreqAnytime {
		line := "As needed (repeatable anytime)"
		canon := rule.Format()
		if ansi.StringWidth(line)+2+len(canon) <= valW {
			return pad + greenStyle.Render(line) + "  " + faint.Render(canon)
		}
		return pad + greenStyle.Render(ansi.Truncate(line, valW, "…"))
	}
	if rule.Freq == plan.FreqOnce && rule.Anchor.IsZero() {
		line := "One-off task (do once)"
		canon := rule.Format()
		if ansi.StringWidth(line)+2+len(canon) <= valW {
			return pad + greenStyle.Render(line) + "  " + faint.Render(canon)
		}
		return pad + greenStyle.Render(ansi.Truncate(line, valW, "…"))
	}
	from := d.today
	if d.ref.Before(from) && d.editID == 0 {
		from = d.ref
	}
	dates := rule.Preview(from, 3)
	formatLine := func(ds []plan.Date) string {
		var s string
		if len(ds) == 0 && !rule.Anchor.IsZero() {
			s = "Scheduled: " + rule.Anchor.Time().Format("Mon 02 Jan")
		} else {
			var ps []string
			for _, dt := range ds {
				ps = append(ps, dt.Time().Format("Mon 02 Jan"))
			}
			s = "Next: " + strings.Join(ps, " · ")
		}
		if d.kind == plan.KindBirthday && yr > 0 && len(ds) > 0 && ds[0].Year >= yr {
			s += fmt.Sprintf(" (turns %d)", ds[0].Year-yr)
		}
		if rule.Mode == plan.AnchorAfterDone {
			s += " (after done)"
		}
		if rule.Deadline {
			s += fmt.Sprintf(" (deadline, -%dd)", rule.LeadDays)
		}
		return s
	}

	line := formatLine(dates)
	canon := rule.Format()
	if ansi.StringWidth(line)+2+len(canon) <= valW {
		return pad + greenStyle.Render(line) + "  " + faint.Render(canon)
	}
	if len(dates) > 2 {
		shortLine := formatLine(dates[:2])
		if ansi.StringWidth(shortLine)+2+len(canon) <= valW {
			return pad + greenStyle.Render(shortLine) + "  " + faint.Render(canon)
		}
	}
	return pad + greenStyle.Render(ansi.Truncate(line, valW, "…"))
}

func (d *ItemDialog) renderWeekdaysStrip(valW int) string {
	var b strings.Builder
	for i, wd := range weekdayOrder {
		name := wd.String()[:3]
		chip := " " + name + " "
		if d.weekdays.Has(wd) {
			chip = "[" + name + "]"
		}
		switch {
		case d.field == fWeekdays && i == d.wdCur:
			b.WriteString(widget.Selected(chip))
		case d.weekdays.Has(wd):
			b.WriteString(todayStyle.Render(chip))
		default:
			b.WriteString(faint.Render(chip))
		}
	}
	if d.field == fWeekdays && valW >= 63 {
		b.WriteString(faint.Render("  ←/→ · space · o=only"))
	} else if d.field == fWeekdays && valW >= 50 {
		b.WriteString(faint.Render("  space · o=only"))
	}
	return b.String()
}

func (d *ItemDialog) renderMonthsStrip(valW int) string {
	var b strings.Builder
	for m := time.January; m <= time.December; m++ {
		i := int(m - 1)
		abbr := m.String()[:3]
		chip := " " + abbr + " "
		if d.months.Has(m) {
			chip = "[" + abbr + "]"
		}
		switch {
		case d.field == fYearMonth && i == d.monCur:
			b.WriteString(widget.Selected(chip))
		case d.months.Has(m):
			b.WriteString(todayStyle.Render(chip))
		default:
			b.WriteString(faint.Render(chip))
		}
	}
	return ansi.Truncate(b.String(), valW, "…")
}

func easterLabel(off int) string {
	switch off {
	case -2:
		return "-2d (Good Friday)"
	case 0:
		return "0d (Easter Sunday)"
	case 1:
		return "+1d (Easter Monday)"
	case 39:
		return "+39d (Ascension)"
	case 49:
		return "+49d (Pentecost)"
	}
	if off > 0 {
		return fmt.Sprintf("+%dd (after Easter)", off)
	}
	return fmt.Sprintf("%dd (before Easter)", off)
}

func unitNoun(freq plan.Freq, n int) string {
	var base string
	switch freq {
	case plan.FreqDaily:
		base = "day"
	case plan.FreqWeekly:
		base = "week"
	case plan.FreqMonthly:
		base = "month"
	case plan.FreqQuarterly:
		base = "quarter"
	case plan.FreqYearly:
		base = "year"
	}
	if n != 1 {
		return base + "s"
	}
	return base
}

func formatNthOrd(n int) string {
	switch n {
	case -1:
		return "Last"
	case 1:
		return "1st"
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	case 4:
		return "4th"
	}
	return strconv.Itoa(n)
}

func (d *ItemDialog) Render(ctx *tui.Ctx, w, _ int) string {
	valW := max(10, w-dialogLabelW)

	lbl := func(f dialogField, name string) string {
		s := fmt.Sprintf("%-*s", dialogLabelW, name+":")
		if d.field == f {
			return todayStyle.Render(s)
		}
		return faint.Render(s)
	}
	inLine := func(f dialogField, name string, in *widget.Input) string {
		if d.field == f {
			return lbl(f, name) + in.Render(ctx, valW, 1)
		}
		val := in.Value()
		if val == "" {
			val = faint.Render(ansi.Truncate(in.Placeholder, valW, "…"))
		} else {
			val = ansi.Truncate(val, valW, "…")
		}
		return lbl(f, name) + val
	}
	choiceLine := func(f dialogField, name, val, hint string) string {
		if d.field == f {
			v := widget.Selected(" " + val + " ")
			if hint != "" {
				v += faint.Render("  " + hint)
			}
			return lbl(f, name) + ansi.Truncate(v, valW, "…")
		}
		return lbl(f, name) + ansi.Truncate(val, valW, "…")
	}

	var out []string
	for _, f := range d.visibleRows() {
		switch f {
		case fTitle:
			out = append(out, inLine(f, "Title", &d.titleIn))
		case fKind:
			var kv string
			switch d.kind {
			case plan.KindBirthday:
				kv = "Birthday"
			case plan.KindHoliday:
				kv = "Holiday"
			case plan.KindEvent:
				kv = "Event"
			default:
				kv = "Chore (XP)"
			}
			out = append(out, choiceLine(f, "Kind", kv, "←/→/space"))

		case fRepeat:
			var rv string
			switch d.freq {
			case plan.FreqAnytime:
				rv = "As needed"
			case plan.FreqOnce:
				rv = "Once"
			case plan.FreqDaily:
				rv = "Days"
			case plan.FreqWeekly:
				rv = "Weeks"
			case plan.FreqMonthly:
				rv = "Months"
			case plan.FreqQuarterly:
				rv = "Quarters"
			case plan.FreqYearly:
				rv = "Years"
			case plan.FreqDates:
				rv = "Specific dates"
			case plan.FreqEaster:
				rv = "Easter"
			}
			hint := "←/→/space"
			if d.kind == plan.KindBirthday {
				hint = "fixed for birthdays"
			}
			out = append(out, choiceLine(f, "Repeat", rv, hint))

		case fOnceDate:
			out = append(out, inLine(f, "Date", &d.onceDateIn))

		case fEvery:
			val := fmt.Sprintf("%d %s", d.interval, unitNoun(d.freq, d.interval))
			out = append(out, choiceLine(f, "Every", val, "←/→ or digits"))

		case fWeekdays:
			out = append(out, lbl(f, "Days")+d.renderWeekdaysStrip(valW))

		case fQuarterMonth:
			var qv string
			switch d.quarterMonth {
			case 2:
				qv = "2nd month (Feb / May / Aug / Nov)"
			case 3:
				qv = "3rd month (Mar / Jun / Sep / Dec)"
			default:
				qv = "1st month (Jan / Apr / Jul / Oct)"
			}
			out = append(out, choiceLine(f, "Month", qv, "←/→/space"))

		case fYearMonth:
			if d.kind == plan.KindBirthday {
				m := d.firstSelectedMonth()
				abbr := strings.ToUpper(monthAbbr[m][:1]) + monthAbbr[m][1:]
				out = append(out, choiceLine(f, "Month", abbr+" ("+m.String()+")", "←/→/space"))
			} else {
				out = append(out, lbl(f, "Months")+d.renderMonthsStrip(valW))
			}

		case fMatchMode:
			mv := "Day of month"
			if d.byWeekday {
				mv = "Nth weekday"
			}
			out = append(out, choiceLine(f, "On", mv, "←/→/space"))

		case fDayOfMonth:
			dv := strconv.Itoa(d.day)
			hint := "←/→, space=last, or digits"
			if d.day < 0 {
				dv = "Last day"
			}
			if d.kind == plan.KindBirthday {
				hint = "←/→ or digits"
			}
			out = append(out, choiceLine(f, "Day", dv, hint))

		case fOrdinal:
			out = append(out, choiceLine(f, "Ordinal", formatNthOrd(d.nth), "←/→/space"))

		case fNthWeekday:
			out = append(out, choiceLine(f, "Weekday", d.nthWeekday.String(), "←/→/space"))

		case fDatesPreset:
			out = append(out, choiceLine(f, "Presets", datesPresets[d.datesPreset].label, "←/→/space"))

		case fDatesInput:
			out = append(out, inLine(f, "Dates", &d.datesIn))

		case fEasterOffset:
			out = append(out, choiceLine(f, "Offset", easterLabel(d.easterOffset), "←/→ ±1d · [/] preset · type ±N"))

		case fStarts:
			var sv, hint string
			switch d.freq {
			case plan.FreqDaily, plan.FreqWeekly:
				sv = d.anchor.Time().Format("2006-01-02 (Mon)")
				hint = "←/→ ±1d · [/] ±7d"
			case plan.FreqMonthly:
				sv = d.anchor.Time().Format("Jan 2006")
				hint = "←/→ ±1 mo"
			case plan.FreqQuarterly:
				sv = fmt.Sprintf("Q%d %d", int(d.anchor.Month-1)/3+1, d.anchor.Year)
				hint = "←/→ ±1 qtr"
			case plan.FreqYearly:
				sv = strconv.Itoa(d.anchor.Year)
				hint = "←/→ ±1 yr"
			}
			out = append(out, choiceLine(f, "Starts", sv, hint))

		case fBirthYear:
			out = append(out, inLine(f, "Birth year", &d.yearIn))

		case fPreview:
			out = append(out, d.renderPreview(valW))

		case fAnchorMode:
			mv := "Fixed calendar"
			if d.mode == plan.AnchorAfterDone {
				mv = "After completion"
			}
			out = append(out, choiceLine(f, "Anchor", mv, "←/→/space"))

		case fDeadline:
			dv := "No"
			if d.deadline {
				dv = "Before date"
			}
			out = append(out, choiceLine(f, "Deadline", dv, "←/→/space"))

		case fLead:
			lv := "none"
			if d.leadDays > 0 {
				lv = fmt.Sprintf("%dd early", d.leadDays)
			}
			out = append(out, choiceLine(f, "Lead", lv, "←/→ or digits"))

		case fEffort:
			ev := fmt.Sprintf("%s (%d XP)", d.effort.Label(), d.effort.XP())
			out = append(out, choiceLine(f, "Effort", ev, "←/→/space"))

		case fCat:
			out = append(out, inLine(f, "Category", &d.catIn))

		case fColor:
			cv := colorNames[d.color]
			if d.color > 0 {
				cv = tint(d.color, "●") + " " + cv
			}
			out = append(out, choiceLine(f, "Color", cv, "←/→/space"))

		case fNotes:
			out = append(out, inLine(f, "Notes", &d.notesIn))

		case fError:
			if d.saveErr != "" {
				out = append(out, redStyle.Render(ansi.Truncate(d.saveErr, w, "…")))
			} else {
				out = append(out, "")
			}

		case fButtons:
			buttons := bold.Render("[ Save ]") + "  " + faint.Render("[ Cancel ]") + faint.Render("   tab field · ←/→/space change · enter save · esc cancel")
			out = append(out, ansi.Truncate(buttons, w, "…"))
		}
	}
	return strings.Join(out, "\n")
}
