package plan

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Kind string

const (
	KindChore    Kind = "chore"
	KindEvent    Kind = "event"
	KindBirthday Kind = "birthday"
	KindHoliday  Kind = "holiday"
)

func (k Kind) IsEvent() bool {
	return k == KindEvent || k == KindBirthday || k == KindHoliday
}

type Freq string

const (
	FreqAnytime   Freq = "anytime"
	FreqOnce      Freq = "once"
	FreqDaily     Freq = "daily"
	FreqWeekly    Freq = "weekly"
	FreqMonthly   Freq = "monthly"
	FreqQuarterly Freq = "quarterly"
	FreqYearly    Freq = "yearly"
	FreqDates     Freq = "dates"
	FreqEaster    Freq = "easter"
)

type AnchorMode string

const (
	AnchorFixed     AnchorMode = "fixed"
	AnchorAfterDone AnchorMode = "after_done"
)

type WeekdayMask uint8

const (
	WeekdaysMask WeekdayMask = 1<<time.Monday | 1<<time.Tuesday | 1<<time.Wednesday | 1<<time.Thursday | 1<<time.Friday
	WeekendsMask WeekdayMask = 1<<time.Saturday | 1<<time.Sunday
)

func WeekdayBit(wd time.Weekday) WeekdayMask {
	return 1 << uint(wd)
}

func (m WeekdayMask) Has(wd time.Weekday) bool {
	return m&WeekdayBit(wd) != 0
}

type MonthMask uint16

func MonthBit(m time.Month) MonthMask {
	if m < time.January || m > time.December {
		return 0
	}
	return 1 << uint(m-1)
}

func (m MonthMask) Has(mon time.Month) bool {
	return m&MonthBit(mon) != 0
}

type Rule struct {
	Freq         Freq         `json:"freq"`
	Interval     int          `json:"interval,omitempty"`
	Anchor       Date         `json:"anchor,omitempty"`
	Mode         AnchorMode   `json:"mode,omitempty"`
	Weekdays     WeekdayMask  `json:"weekdays,omitempty"`
	Day          int          `json:"day,omitempty"` // 1..31 or -1 for last day of month/quarter
	Month        time.Month   `json:"month,omitempty"`
	Months       MonthMask    `json:"months,omitempty"`
	Nth          int          `json:"nth,omitempty"` // 1..4 or -1 for last weekday
	Weekday      time.Weekday `json:"weekday,omitempty"`
	QuarterMonth int          `json:"quarter_month,omitempty"` // 1..3 within quarter; 0 = auto
	Offset       int          `json:"offset,omitempty"`        // days relative to Easter Sunday
	Dates        []MonthDay   `json:"dates,omitempty"`
	Deadline     bool         `json:"deadline,omitempty"`
	LeadDays     int          `json:"lead_days,omitempty"`
}

type ParsedRule struct {
	Rule             Rule
	SuggestKind      Kind
	OriginYear       int
	ExplicitMode     bool
	ExplicitDeadline bool
	ExplicitLead     bool
}

func (r Rule) interval() int {
	if r.Interval < 1 {
		return 1
	}
	return r.Interval
}

func (r Rule) mode() AnchorMode {
	if r.Mode == AnchorAfterDone {
		return AnchorAfterDone
	}
	return AnchorFixed
}

func (r Rule) Validate() error {
	if r.LeadDays < 0 {
		return errors.New("lead days cannot be negative")
	}
	switch r.Freq {
	case FreqAnytime, FreqOnce:
		return nil
	case FreqDaily:
		if r.Interval < 1 {
			return errors.New("daily interval must be >= 1")
		}
		return nil
	case FreqWeekly:
		if r.Interval < 1 {
			return errors.New("weekly interval must be >= 1")
		}
		return nil
	case FreqMonthly:
		if r.Interval < 1 {
			return errors.New("monthly interval must be >= 1")
		}
		if r.Nth != 0 {
			if r.Nth != -1 && (r.Nth < 1 || r.Nth > 4) {
				return fmt.Errorf("invalid monthly weekday ordinal %d", r.Nth)
			}
			if r.Weekday < time.Sunday || r.Weekday > time.Saturday {
				return errors.New("invalid weekday")
			}
			return nil
		}
		if r.Day != -1 && (r.Day < 0 || r.Day > 31) {
			return fmt.Errorf("invalid day of month %d", r.Day)
		}
		return nil
	case FreqQuarterly:
		if r.Interval < 1 {
			return errors.New("quarterly interval must be >= 1")
		}
		if r.QuarterMonth < 0 || r.QuarterMonth > 3 {
			return fmt.Errorf("invalid quarter month %d", r.QuarterMonth)
		}
		if r.Nth != 0 {
			if r.Nth != -1 && (r.Nth < 1 || r.Nth > 4) {
				return fmt.Errorf("invalid quarterly weekday ordinal %d", r.Nth)
			}
			if r.Weekday < time.Sunday || r.Weekday > time.Saturday {
				return errors.New("invalid weekday")
			}
			return nil
		}
		if r.Day != -1 && (r.Day < 0 || r.Day > 31) {
			return fmt.Errorf("invalid day of quarter month %d", r.Day)
		}
		return nil
	case FreqEaster:
		if r.Offset < -180 || r.Offset > 180 {
			return fmt.Errorf("easter offset %d out of range", r.Offset)
		}
		return nil
	case FreqYearly:
		if r.Interval < 1 {
			return errors.New("yearly interval must be >= 1")
		}
		if r.Months&^MonthMask(0x0FFF) != 0 {
			return fmt.Errorf("invalid yearly month mask %#x", r.Months)
		}
		if r.Month != 0 && (r.Month < time.January || r.Month > time.December) {
			return fmt.Errorf("invalid month %d", r.Month)
		}
		mask := r.yearlyMonths(Date{})
		if mask == 0 {
			return errors.New("yearly rule requires at least one month")
		}
		if r.Nth != 0 {
			if r.Nth != -1 && (r.Nth < 1 || r.Nth > 4) {
				return fmt.Errorf("invalid yearly weekday ordinal %d", r.Nth)
			}
			if r.Weekday < time.Sunday || r.Weekday > time.Saturday {
				return errors.New("invalid weekday")
			}
			return nil
		}
		d := r.Day
		if d == 0 {
			d = r.Anchor.Day
		}
		if d == -1 {
			return nil
		}
		if onlyMon, ok := singleMonth(mask); ok {
			if d < 1 || d > DaysInMonth(2024, onlyMon) {
				return fmt.Errorf("invalid yearly day %d for month %s", d, onlyMon)
			}
			return nil
		}
		if d < 1 || d > 31 {
			return fmt.Errorf("invalid yearly day %d", d)
		}
		return nil
	case FreqDates:
		if len(r.Dates) == 0 {
			return errors.New("date list cannot be empty")
		}
		for _, md := range r.Dates {
			if !md.Valid() {
				return fmt.Errorf("invalid month-day %s", md)
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown frequency %q", r.Freq)
	}
}

func (r Rule) weeklyMask(fallback Date) WeekdayMask {
	if r.Weekdays != 0 {
		return r.Weekdays
	}
	if !r.Anchor.IsZero() {
		return WeekdayBit(r.Anchor.Weekday())
	}
	if !fallback.IsZero() {
		return WeekdayBit(fallback.Weekday())
	}
	return WeekdayBit(time.Monday)
}

func (r Rule) monthlyDay(fallback Date) int {
	if r.Day != 0 {
		return r.Day
	}
	if !r.Anchor.IsZero() {
		return r.Anchor.Day
	}
	if !fallback.IsZero() {
		return fallback.Day
	}
	return 1
}

func (r Rule) monthlyCandidate(y int, m time.Month, fallback Date) (Date, bool) {
	if r.Nth != 0 {
		return NthWeekdayOfMonth(y, m, r.Weekday, r.Nth)
	}
	want := r.monthlyDay(fallback)
	dim := DaysInMonth(y, m)
	day := want
	if want < 0 || want > dim {
		day = dim
	}
	return Date{Year: y, Month: m, Day: day}, true
}

func singleMonth(mask MonthMask) (time.Month, bool) {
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

func formatMonthList(mask MonthMask) string {
	var parts []string
	for m := time.January; m <= time.December; m++ {
		if mask.Has(m) {
			parts = append(parts, monthShort[m])
		}
	}
	return strings.Join(parts, ", ")
}

func (r Rule) yearlyMonths(fallback Date) MonthMask {
	if r.Months != 0 {
		return r.Months & 0x0FFF
	}
	if r.Month >= time.January && r.Month <= time.December {
		return MonthBit(r.Month)
	}
	if !r.Anchor.IsZero() {
		return MonthBit(r.Anchor.Month)
	}
	if !fallback.IsZero() {
		return MonthBit(fallback.Month)
	}
	return 0
}

func (r Rule) yearlyCandidateInMonth(y int, m time.Month, fallback Date) (Date, bool) {
	if m < time.January || m > time.December {
		return Date{}, false
	}
	if r.Nth != 0 {
		return NthWeekdayOfMonth(y, m, r.Weekday, r.Nth)
	}
	d := r.Day
	if d == 0 {
		if !r.Anchor.IsZero() {
			d = r.Anchor.Day
		} else {
			d = fallback.Day
		}
	}
	if d < 0 {
		return Date{Year: y, Month: m, Day: DaysInMonth(y, m)}, true
	}
	if d == 0 {
		d = 1
	}
	return MonthDay{Month: m, Day: d}.InYear(y), true
}

func ymIndex(y int, m time.Month) int {
	return y*12 + int(m-1)
}

func ymSplit(idx int) (int, time.Month) {
	y := idx / 12
	rem := idx % 12
	if rem < 0 {
		rem += 12
		y--
	}
	return y, time.Month(rem + 1)
}

func qIndex(y int, m time.Month) int {
	return y*4 + int(m-1)/3
}

func qMonth(qIdx, qm int) (int, time.Month) {
	y := qIdx / 4
	rem := qIdx % 4
	if rem < 0 {
		rem += 4
		y--
	}
	return y, time.Month(rem*3 + qm)
}

func (r Rule) quarterMonth() int {
	if r.QuarterMonth >= 1 && r.QuarterMonth <= 3 {
		return r.QuarterMonth
	}
	if r.Nth == -1 || r.Day == -1 {
		return 3
	}
	return 1
}

func (r Rule) quarterlyCandidate(qIdx int) (Date, bool) {
	y, m := qMonth(qIdx, r.quarterMonth())
	if r.Nth != 0 {
		return NthWeekdayOfMonth(y, m, r.Weekday, r.Nth)
	}
	if r.Day == -1 {
		return Date{Year: y, Month: m, Day: DaysInMonth(y, m)}, true
	}
	want := r.Day
	if want <= 0 {
		want = 1
	}
	return Date{Year: y, Month: m, Day: min(want, DaysInMonth(y, m))}, true
}

func (r Rule) easterCandidate(y int) Date {
	return GregorianEaster(y).AddDays(r.Offset)
}

// NextAfter returns the next fixed occurrence >= d (or > d if !inclusive).
func (r Rule) NextAfter(d Date, inclusive bool) (Date, bool) {
	if d.IsZero() {
		return Date{}, false
	}
	from := d
	if !inclusive {
		from = d.AddDays(1)
	}
	switch r.Freq {
	case FreqAnytime:
		return Date{}, false
	case FreqOnce:
		if r.Anchor.IsZero() || r.Anchor.Before(from) {
			return Date{}, false
		}
		return r.Anchor, true

	case FreqDaily:
		step := r.interval()
		if r.Anchor.IsZero() {
			return from, true
		}
		if !from.After(r.Anchor) {
			return r.Anchor, true
		}
		diff := from.DaysSince(r.Anchor)
		k := (diff + step - 1) / step
		return r.Anchor.AddDays(k * step), true

	case FreqWeekly:
		if !r.Anchor.IsZero() && from.Before(r.Anchor) {
			from = r.Anchor
		}
		step := r.interval()
		mask := r.weeklyMask(from)
		base := from
		if !r.Anchor.IsZero() {
			base = r.Anchor
		}
		baseMon := ISOWeekMonday(base)
		fromMon := ISOWeekMonday(from)
		w := fromMon.DaysSince(baseMon) / 7
		if rem := w % step; rem != 0 {
			w += step - rem
		}
		for pass := 0; pass < 2; pass++ {
			mon := baseMon.AddDays(w * 7)
			for i := 0; i < 7; i++ {
				cand := mon.AddDays(i)
				if mask.Has(cand.Weekday()) && !cand.Before(from) {
					return cand, true
				}
			}
			w += step
		}
		return Date{}, false

	case FreqMonthly:
		if !r.Anchor.IsZero() && from.Before(r.Anchor) {
			from = r.Anchor
		}
		step := r.interval()
		baseIdx := ymIndex(from.Year, from.Month)
		if !r.Anchor.IsZero() {
			baseIdx = ymIndex(r.Anchor.Year, r.Anchor.Month)
		}
		curIdx := ymIndex(from.Year, from.Month)
		if curIdx < baseIdx {
			curIdx = baseIdx
		} else if rem := (curIdx - baseIdx) % step; rem != 0 {
			curIdx += step - rem
		}
		for i := 0; i < 24; i++ {
			y, m := ymSplit(curIdx)
			if cand, ok := r.monthlyCandidate(y, m, from); ok && !cand.Before(from) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
				return cand, true
			}
			curIdx += step
		}
		return Date{}, false

	case FreqQuarterly:
		if !r.Anchor.IsZero() && from.Before(r.Anchor) {
			from = r.Anchor
		}
		step := r.interval()
		baseQ := qIndex(from.Year, from.Month)
		if !r.Anchor.IsZero() {
			baseQ = qIndex(r.Anchor.Year, r.Anchor.Month)
		}
		curQ := qIndex(from.Year, from.Month)
		if curQ < baseQ {
			curQ = baseQ
		} else if rem := (curQ - baseQ) % step; rem != 0 {
			curQ += step - rem
		}
		for i := 0; i < 8; i++ {
			if cand, ok := r.quarterlyCandidate(curQ); ok && !cand.Before(from) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
				return cand, true
			}
			curQ += step
		}
		return Date{}, false

	case FreqEaster:
		if !r.Anchor.IsZero() && from.Before(r.Anchor) {
			from = r.Anchor
		}
		for y := from.Year - 1; y <= from.Year+2; y++ {
			cand := r.easterCandidate(y)
			if !cand.Before(from) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
				return cand, true
			}
		}
		return Date{}, false

	case FreqYearly:
		if !r.Anchor.IsZero() && from.Before(r.Anchor) {
			from = r.Anchor
		}
		step := r.interval()
		mask := r.yearlyMonths(from)
		if mask == 0 {
			return Date{}, false
		}
		baseY := from.Year
		if !r.Anchor.IsZero() {
			baseY = r.Anchor.Year
		}
		y := from.Year
		if y < baseY {
			y = baseY
		} else if rem := (y - baseY) % step; rem != 0 {
			y += step - rem
		}
		for i := 0; i < 8; i++ {
			for m := time.January; m <= time.December; m++ {
				if !mask.Has(m) {
					continue
				}
				if cand, ok := r.yearlyCandidateInMonth(y, m, from); ok && !cand.Before(from) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
					return cand, true
				}
			}
			y += step
		}
		return Date{}, false

	case FreqDates:
		if len(r.Dates) == 0 {
			return Date{}, false
		}
		if !r.Anchor.IsZero() && from.Before(r.Anchor) {
			from = r.Anchor
		}
		dates := sortedDates(r.Dates)
		for y := from.Year; y <= from.Year+1; y++ {
			for _, md := range dates {
				cand := md.InYear(y)
				if !cand.Before(from) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
					return cand, true
				}
			}
		}
		return Date{}, false
	}
	return Date{}, false
}

// PrevBefore returns the most recent fixed occurrence strictly before d.
func (r Rule) PrevBefore(d Date) (Date, bool) {
	if d.IsZero() {
		return Date{}, false
	}
	limit := d.AddDays(-1)
	if !r.Anchor.IsZero() && limit.Before(r.Anchor) {
		return Date{}, false
	}
	switch r.Freq {
	case FreqAnytime:
		return Date{}, false
	case FreqOnce:
		if r.Anchor.IsZero() || r.Anchor.After(limit) {
			return Date{}, false
		}
		return r.Anchor, true

	case FreqDaily:
		step := r.interval()
		if r.Anchor.IsZero() {
			return limit, true
		}
		diff := limit.DaysSince(r.Anchor)
		k := diff / step
		return r.Anchor.AddDays(k * step), true

	case FreqWeekly:
		step := r.interval()
		mask := r.weeklyMask(limit)
		base := limit
		if !r.Anchor.IsZero() {
			base = r.Anchor
		}
		baseMon := ISOWeekMonday(base)
		limMon := ISOWeekMonday(limit)
		w := limMon.DaysSince(baseMon) / 7
		w -= w % step
		for pass := 0; pass < 2; pass++ {
			if !r.Anchor.IsZero() && w < 0 {
				return Date{}, false
			}
			mon := baseMon.AddDays(w * 7)
			for i := 6; i >= 0; i-- {
				cand := mon.AddDays(i)
				if mask.Has(cand.Weekday()) && !cand.After(limit) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
					return cand, true
				}
			}
			w -= step
		}
		return Date{}, false

	case FreqMonthly:
		step := r.interval()
		baseIdx := ymIndex(limit.Year, limit.Month)
		if !r.Anchor.IsZero() {
			baseIdx = ymIndex(r.Anchor.Year, r.Anchor.Month)
		}
		curIdx := ymIndex(limit.Year, limit.Month)
		if rem := (curIdx - baseIdx) % step; rem != 0 {
			curIdx -= rem
		}
		for i := 0; i < 24; i++ {
			if !r.Anchor.IsZero() && curIdx < baseIdx {
				return Date{}, false
			}
			y, m := ymSplit(curIdx)
			if cand, ok := r.monthlyCandidate(y, m, limit); ok && !cand.After(limit) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
				return cand, true
			}
			curIdx -= step
		}
		return Date{}, false

	case FreqYearly:
		step := r.interval()
		mask := r.yearlyMonths(limit)
		if mask == 0 {
			return Date{}, false
		}
		baseY := limit.Year
		if !r.Anchor.IsZero() {
			baseY = r.Anchor.Year
		}
		y := limit.Year
		if rem := (y - baseY) % step; rem != 0 {
			if rem < 0 {
				rem += step
			}
			y -= rem
		}
		for i := 0; i < 8; i++ {
			if !r.Anchor.IsZero() && y < baseY {
				return Date{}, false
			}
			for m := time.December; m >= time.January; m-- {
				if !mask.Has(m) {
					continue
				}
				if cand, ok := r.yearlyCandidateInMonth(y, m, limit); ok && !cand.After(limit) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
					return cand, true
				}
			}
			y -= step
		}
		return Date{}, false

	case FreqDates:
		if len(r.Dates) == 0 {
			return Date{}, false
		}
		dates := sortedDates(r.Dates)
		for y := limit.Year; y >= limit.Year-1; y-- {
			for i := len(dates) - 1; i >= 0; i-- {
				cand := dates[i].InYear(y)
				if !cand.After(limit) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
					return cand, true
				}
			}
		}
		return Date{}, false

	case FreqQuarterly:
		step := r.interval()
		baseQ := qIndex(limit.Year, limit.Month)
		if !r.Anchor.IsZero() {
			baseQ = qIndex(r.Anchor.Year, r.Anchor.Month)
		}
		curQ := qIndex(limit.Year, limit.Month)
		if rem := (curQ - baseQ) % step; rem != 0 {
			curQ -= rem
		}
		for i := 0; i < 8; i++ {
			if !r.Anchor.IsZero() && curQ < baseQ {
				return Date{}, false
			}
			if cand, ok := r.quarterlyCandidate(curQ); ok && !cand.After(limit) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
				return cand, true
			}
			curQ -= step
		}
		return Date{}, false

	case FreqEaster:
		for y := limit.Year + 1; y >= limit.Year-2; y-- {
			cand := r.easterCandidate(y)
			if !cand.After(limit) && (r.Anchor.IsZero() || !cand.Before(r.Anchor)) {
				return cand, true
			}
		}
		return Date{}, false
	}
	return Date{}, false
}

// AdvanceAfterDone computes the next due date after completing a rolling chore on doneDate.
func (r Rule) AdvanceAfterDone(doneDate Date) (Date, bool) {
	if doneDate.IsZero() {
		return Date{}, false
	}
	switch r.Freq {
	case FreqAnytime, FreqOnce:
		return Date{}, false
	case FreqDaily:
		return doneDate.AddDays(r.interval()), true
	case FreqWeekly:
		step := r.interval()
		if r.Weekdays == 0 || r.Weekdays == WeekdayBit(doneDate.Weekday()) {
			return doneDate.AddDays(step * 7), true
		}
		cand := doneDate.AddDays((step-1)*7 + 1)
		for i := 0; i < 7; i++ {
			d := cand.AddDays(i)
			if r.Weekdays.Has(d.Weekday()) {
				return d, true
			}
		}
		return doneDate.AddDays(step * 7), true
	case FreqMonthly:
		step := r.interval()
		if r.Nth != 0 {
			m := doneDate.AddMonthsClamped(step, 1)
			return NthWeekdayOfMonth(m.Year, m.Month, r.Weekday, r.Nth)
		}
		return doneDate.AddMonthsClamped(step, r.Day), true
	case FreqYearly:
		step := r.interval()
		mask := r.yearlyMonths(doneDate)
		if mask == 0 {
			return Date{}, false
		}
		if step == 1 && mask&(mask-1) != 0 {
			for m := time.January; m <= time.December; m++ {
				if !mask.Has(m) {
					continue
				}
				if cand, ok := r.yearlyCandidateInMonth(doneDate.Year, m, doneDate); ok && cand.After(doneDate) {
					return cand, true
				}
			}
		}
		for m := time.January; m <= time.December; m++ {
			if mask.Has(m) {
				return r.yearlyCandidateInMonth(doneDate.Year+step, m, doneDate)
			}
		}
		return Date{}, false
	case FreqDates:
		return r.NextAfter(doneDate, false)
	case FreqQuarterly:
		return r.quarterlyCandidate(qIndex(doneDate.Year, doneDate.Month) + r.interval())
	case FreqEaster:
		return r.NextAfter(doneDate, false)
	}
	return Date{}, false
}

// Preview returns up to n upcoming occurrences starting at or after from.
func (r Rule) Preview(from Date, n int) []Date {
	if n <= 0 || from.IsZero() {
		return nil
	}
	var out []Date
	if r.mode() == AnchorAfterDone && r.Freq != FreqOnce && r.Freq != FreqAnytime {
		cur := from
		if !r.Anchor.IsZero() && r.Anchor.After(cur) {
			cur = r.Anchor
		}
		out = append(out, cur)
		for len(out) < n {
			next, ok := r.AdvanceAfterDone(cur)
			if !ok {
				break
			}
			out = append(out, next)
			cur = next
		}
		return out
	}
	cur := from
	for len(out) < n {
		next, ok := r.NextAfter(cur, len(out) == 0)
		if !ok {
			break
		}
		out = append(out, next)
		cur = next
	}
	return out
}

func sortedDates(ds []MonthDay) []MonthDay {
	out := slices.Clone(ds)
	slices.SortFunc(out, func(a, b MonthDay) int { return a.Compare(b) })
	return slices.Compact(out)
}

var (
	weekdayOrder = []time.Weekday{
		time.Monday, time.Tuesday, time.Wednesday, time.Thursday,
		time.Friday, time.Saturday, time.Sunday,
	}
	weekdayShort = map[time.Weekday]string{
		time.Sunday:    "sun",
		time.Monday:    "mon",
		time.Tuesday:   "tue",
		time.Wednesday: "wed",
		time.Thursday:  "thu",
		time.Friday:    "fri",
		time.Saturday:  "sat",
	}
	monthShort = []string{"", "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
)

func formatOrdinal(n int) string {
	switch n {
	case -1:
		return "last"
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

func formatWeekdayList(mask WeekdayMask) string {
	var parts []string
	for _, wd := range weekdayOrder {
		if mask.Has(wd) {
			parts = append(parts, weekdayShort[wd])
		}
	}
	return strings.Join(parts, ", ")
}

// Format renders r in canonical DSL form accepted by ParseRule.
func (r Rule) Format() string {
	var core string
	switch r.Freq {
	case FreqAnytime:
		return "as-needed"
	case FreqOnce:
		if r.Anchor.IsZero() {
			core = "one-off"
		} else {
			core = r.Anchor.String()
		}
	case FreqDaily:
		if r.interval() == 1 {
			core = "daily"
		} else {
			core = fmt.Sprintf("every %dd", r.interval())
		}
	case FreqWeekly:
		list := formatWeekdayList(r.Weekdays)
		switch {
		case r.interval() == 1 && r.Weekdays == WeekdaysMask:
			core = "weekdays"
		case r.interval() == 1 && r.Weekdays == WeekendsMask:
			core = "weekends"
		case r.interval() == 1 && list != "":
			core = "weekly " + list
		case r.interval() == 1:
			core = "weekly"
		case list != "":
			core = fmt.Sprintf("every %dw %s", r.interval(), list)
		default:
			core = fmt.Sprintf("every %dw", r.interval())
		}
	case FreqMonthly:
		prefix := "monthly"
		if r.interval() > 1 {
			prefix = fmt.Sprintf("every %dm", r.interval())
		}
		switch {
		case r.Nth != 0 && r.interval() == 1:
			core = fmt.Sprintf("%s %s of month", formatOrdinal(r.Nth), weekdayShort[r.Weekday])
		case r.Nth != 0:
			core = fmt.Sprintf("%s %s %s", prefix, formatOrdinal(r.Nth), weekdayShort[r.Weekday])
		case r.Day < 0:
			core = prefix + " last"
		case r.Day > 0:
			core = fmt.Sprintf("%s %d", prefix, r.Day)
		default:
			core = prefix
		}
	case FreqQuarterly:
		defaultQM := 1
		if r.Nth == -1 || r.Day == -1 {
			defaultQM = 3
		}
		qm := r.quarterMonth()
		prefix := "quarterly"
		if r.interval() > 1 {
			prefix = fmt.Sprintf("every %dq", r.interval())
		}
		qmPart := ""
		if qm != defaultQM {
			qmPart = fmt.Sprintf("m%d ", qm)
		}
		switch {
		case r.Nth != 0 && r.interval() == 1 && qm == defaultQM:
			core = fmt.Sprintf("%s %s of quarter", formatOrdinal(r.Nth), weekdayShort[r.Weekday])
		case r.Nth != 0:
			core = fmt.Sprintf("%s %s%s %s", prefix, qmPart, formatOrdinal(r.Nth), weekdayShort[r.Weekday])
		case r.Day == -1 && r.interval() == 1 && qm == 3:
			core = "end of quarter"
		case r.Day == -1:
			core = fmt.Sprintf("%s %slast", prefix, qmPart)
		case r.Day > 1:
			core = fmt.Sprintf("%s %s%d", prefix, qmPart, r.Day)
		case qmPart != "":
			core = fmt.Sprintf("%s %s1", prefix, qmPart)
		default:
			core = prefix
		}
	case FreqEaster:
		switch {
		case r.Offset == 0:
			core = "easter"
		case r.Offset > 0:
			core = fmt.Sprintf("easter +%dd", r.Offset)
		default:
			core = fmt.Sprintf("easter %dd", r.Offset)
		}
	case FreqYearly:
		prefix := "yearly"
		if r.interval() > 1 {
			prefix = fmt.Sprintf("every %dy", r.interval())
		}
		mask := r.yearlyMonths(Date{})
		monList := formatMonthList(mask)
		onlyMon, isSingle := singleMonth(mask)
		switch {
		case r.Nth != 0:
			core = fmt.Sprintf("%s %s %s of %s", prefix, formatOrdinal(r.Nth), weekdayShort[r.Weekday], monList)
		case r.Day < 0:
			core = fmt.Sprintf("%s last day of %s", prefix, monList)
		default:
			d := r.Day
			if d == 0 {
				d = r.Anchor.Day
			}
			if isSingle {
				core = fmt.Sprintf("%s %s %d", prefix, monthShort[onlyMon], d)
			} else {
				core = fmt.Sprintf("%s %d of %s", prefix, d, monList)
			}
		}
	case FreqDates:
		var parts []string
		for _, md := range sortedDates(r.Dates) {
			parts = append(parts, fmt.Sprintf("%s %d", monthShort[md.Month], md.Day))
		}
		if r.Deadline && len(parts) >= 2 {
			core = strings.Join(parts, ", ")
		} else {
			core = "on " + strings.Join(parts, ", ")
		}
	default:
		core = "one-off"
	}

	if r.Freq != FreqAnytime {
		if r.Deadline && r.Freq != FreqOnce || (r.Deadline && !r.Anchor.IsZero()) {
			core = "before " + core
		}
		if r.mode() == AnchorAfterDone && r.Freq != FreqOnce {
			core += " after done"
		}
		if r.LeadDays > 0 && !(r.Deadline && r.LeadDays == 7) {
			core += fmt.Sprintf(" (-%dd)", r.LeadDays)
		}
	}
	return core
}

// Summary returns a compact badge string for list rows.
func (r Rule) Summary() string {
	switch r.Freq {
	case FreqAnytime:
		return "as needed"
	case FreqOnce:
		if r.Anchor.IsZero() {
			return "one-off"
		}
		if r.Deadline {
			return "by " + r.Anchor.Time().Format("Jan 2")
		}
		return r.Anchor.Time().Format("Jan 2")
	case FreqDaily:
		if r.interval() == 1 {
			return "daily"
		}
		return fmt.Sprintf("every %dd", r.interval())
	case FreqWeekly:
		if r.interval() == 1 && r.Weekdays == WeekdaysMask {
			return "weekdays"
		}
		if r.interval() == 1 && r.Weekdays == WeekendsMask {
			return "weekends"
		}
		if r.interval() == 1 {
			return "weekly"
		}
		return fmt.Sprintf("every %dw", r.interval())
	case FreqMonthly:
		if r.Nth != 0 {
			if r.interval() == 1 {
				return formatOrdinal(r.Nth) + " " + titleCap(weekdayShort[r.Weekday]) + "/mo"
			}
			return fmt.Sprintf("%s %s/%dm", formatOrdinal(r.Nth), titleCap(weekdayShort[r.Weekday]), r.interval())
		}
		if r.interval() == 1 {
			return "monthly"
		}
		return fmt.Sprintf("every %dm", r.interval())
	case FreqQuarterly:
		if r.interval() > 1 {
			if r.Nth != 0 {
				return fmt.Sprintf("%s %s/%dq", formatOrdinal(r.Nth), titleCap(weekdayShort[r.Weekday]), r.interval())
			}
			return fmt.Sprintf("every %dq", r.interval())
		}
		if r.Nth != 0 {
			return formatOrdinal(r.Nth) + " " + titleCap(weekdayShort[r.Weekday]) + "/qtr"
		}
		if r.Day == -1 {
			return "end of qtr"
		}
		return "quarterly"
	case FreqEaster:
		switch r.Offset {
		case -2:
			return "Good Friday"
		case 0:
			return "Easter"
		case 1:
			return "Easter Mon"
		case 39:
			return "Ascension"
		case 49:
			return "Pentecost"
		}
		return r.Format()
	case FreqYearly:
		mask := r.yearlyMonths(Date{})
		monList := formatMonthList(mask)
		onlyMon, isSingle := singleMonth(mask)
		if r.interval() > 1 {
			return fmt.Sprintf("every %dy", r.interval())
		}
		if r.Nth != 0 {
			if isSingle {
				return fmt.Sprintf("%s %s %s", formatOrdinal(r.Nth), titleCap(weekdayShort[r.Weekday]), titleCap(monthShort[onlyMon]))
			}
			return fmt.Sprintf("%s %s (%s)", formatOrdinal(r.Nth), titleCap(weekdayShort[r.Weekday]), monList)
		}
		if r.Day < 0 {
			if isSingle {
				return fmt.Sprintf("last day %s", titleCap(monthShort[onlyMon]))
			}
			return fmt.Sprintf("last day (%s)", monList)
		}
		d := r.Day
		if d == 0 {
			d = r.Anchor.Day
		}
		if isSingle && d > 0 {
			return fmt.Sprintf("yearly %s %d", titleCap(monthShort[onlyMon]), d)
		}
		if d > 0 && monList != "" {
			return fmt.Sprintf("day %d (%s)", d, monList)
		}
		return "yearly"
	case FreqDates:
		return fmt.Sprintf("%dx/yr", len(r.Dates))
	}
	return ""
}

type Cadence string

const (
	CadenceAsNeeded  Cadence = "as_needed"
	CadenceDaily     Cadence = "daily"
	CadenceWeekly    Cadence = "weekly"
	CadenceMonthly   Cadence = "monthly"
	CadenceQuarterly Cadence = "quarterly"
	CadenceYearly    Cadence = "yearly"
	CadenceOnce      Cadence = "once"
)

func (c Cadence) Label() string {
	switch c {
	case CadenceAsNeeded:
		return "As needed"
	case CadenceDaily:
		return "Daily"
	case CadenceWeekly:
		return "Weekly"
	case CadenceMonthly:
		return "Monthly"
	case CadenceQuarterly:
		return "Quarterly"
	case CadenceYearly:
		return "Yearly"
	default:
		return "One-off"
	}
}

func cadenceForDays(days int) Cadence {
	switch {
	case days <= 4:
		return CadenceDaily
	case days <= 20:
		return CadenceWeekly
	case days <= 70:
		return CadenceMonthly
	case days <= 165:
		return CadenceQuarterly
	default:
		return CadenceYearly
	}
}

func cadenceForMonths(months float64) Cadence {
	switch {
	case months <= 2.5:
		return CadenceMonthly
	case months <= 5.5:
		return CadenceQuarterly
	default:
		return CadenceYearly
	}
}

// Cadence classifies r into the closest coarse frequency bucket.
func (r Rule) Cadence() Cadence {
	switch r.Freq {
	case FreqAnytime:
		return CadenceAsNeeded
	case FreqOnce:
		return CadenceOnce
	case FreqDaily:
		return cadenceForDays(r.interval())
	case FreqWeekly:
		if r.interval() == 1 {
			return CadenceWeekly
		}
		return cadenceForDays(r.interval() * 7)
	case FreqMonthly:
		return cadenceForMonths(float64(r.interval()))
	case FreqQuarterly:
		return cadenceForMonths(float64(r.interval() * 3))
	case FreqYearly:
		mask := r.yearlyMonths(Date{})
		cnt := 0
		for m := time.January; m <= time.December; m++ {
			if mask.Has(m) {
				cnt++
			}
		}
		if cnt < 1 {
			cnt = 1
		}
		return cadenceForMonths(float64(r.interval()*12) / float64(cnt))
	case FreqDates:
		if len(r.Dates) == 0 {
			return CadenceYearly
		}
		return cadenceForMonths(12.0 / float64(len(r.Dates)))
	case FreqEaster:
		return CadenceYearly
	default:
		return CadenceOnce
	}
}

func titleCap(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ParseRule parses a human schedule expression relative to ref.
func ParseRule(input string, ref Date) (ParsedRule, error) {
	if ref.IsZero() {
		ref = Today()
	}
	s := strings.Join(strings.Fields(strings.ToLower(input)), " ")
	if s == "" {
		return ParsedRule{Rule: Rule{Freq: FreqOnce}}, nil
	}

	var deadline, hasLead, hasMode bool
	var leadDays int
	mode := AnchorFixed
	anchor := Date{}
	hasAnchor := false

	for {
		trimmed := false
		if strings.HasPrefix(s, "before ") {
			deadline = true
			s = strings.TrimSpace(strings.TrimPrefix(s, "before "))
			trimmed = true
		} else if strings.HasPrefix(s, "by ") {
			deadline = true
			s = strings.TrimSpace(strings.TrimPrefix(s, "by "))
			trimmed = true
		}

		// Trailing (-Nd) or (-N d)
		if i := strings.LastIndex(s, "("); i >= 0 && strings.HasSuffix(s, ")") {
			inner := strings.TrimSpace(s[i+1 : len(s)-1])
			if n, ok := parseLeadInner(inner); ok {
				leadDays, hasLead = n, true
				s = strings.TrimSpace(s[:i])
				trimmed = true
			}
		}

		for _, suf := range []string{"after done", "from done", "rolling"} {
			if s == suf || strings.HasSuffix(s, " "+suf) {
				mode = AnchorAfterDone
				hasMode = true
				s = strings.TrimSpace(strings.TrimSuffix(s, suf))
				trimmed = true
				break
			}
		}

		if n, rest, ok := stripTrailingLead(s); ok {
			leadDays, hasLead = n, true
			s = rest
			trimmed = true
		}

		for _, kw := range []string{" starting ", " from "} {
			if idx := strings.LastIndex(s, kw); idx >= 0 {
				tail := strings.TrimSpace(s[idx+len(kw):])
				if d, err := parseFullDate(tail, ref); err == nil {
					anchor, hasAnchor = d, true
					s = strings.TrimSpace(s[:idx])
					trimmed = true
					break
				}
			}
		}

		if !trimmed {
			break
		}
	}

	if deadline && !hasLead {
		leadDays = 7
	}

	effAnchor := ref
	if hasAnchor {
		effAnchor = anchor
	}

	wrap := func(r Rule) (ParsedRule, error) {
		if r.Freq == FreqAnytime {
			r.Deadline = false
			r.LeadDays = 0
			r.Mode = ""
			r.Anchor = Date{}
		} else {
			r.Deadline = deadline
			if hasLead || deadline {
				r.LeadDays = leadDays
			}
			if r.Freq != FreqOnce {
				r.Mode = mode
				if r.Anchor.IsZero() {
					r.Anchor = effAnchor
				}
			}
		}
		if err := r.Validate(); err != nil {
			return ParsedRule{}, err
		}
		return ParsedRule{
			Rule:             r,
			ExplicitMode:     hasMode,
			ExplicitDeadline: deadline,
			ExplicitLead:     hasLead,
		}, nil
	}

	switch s {
	case "ad-hoc", "adhoc", "as-needed", "as needed", "anytime", "whenever":
		return wrap(Rule{Freq: FreqAnytime})
	case "", "someday", "one-off", "one off", "none":
		return wrap(Rule{Freq: FreqOnce})
	case "once", "today":
		return wrap(Rule{Freq: FreqOnce, Anchor: effAnchor})
	case "tomorrow":
		return wrap(Rule{Freq: FreqOnce, Anchor: ref.AddDays(1)})
	case "daily", "every day":
		return wrap(Rule{Freq: FreqDaily, Interval: 1, Anchor: effAnchor})
	case "weekdays":
		return wrap(Rule{Freq: FreqWeekly, Interval: 1, Weekdays: WeekdaysMask, Anchor: effAnchor})
	case "weekends":
		return wrap(Rule{Freq: FreqWeekly, Interval: 1, Weekdays: WeekendsMask, Anchor: effAnchor})
	case "end of quarter", "end of the quarter", "last day of quarter", "last day of the quarter":
		return wrap(Rule{Freq: FreqQuarterly, Interval: 1, Day: -1, QuarterMonth: 3, Anchor: effAnchor})
	case "start of quarter", "start of the quarter", "1st of quarter", "first of quarter", "first day of quarter":
		return wrap(Rule{Freq: FreqQuarterly, Interval: 1, Day: 1, QuarterMonth: 1, Anchor: effAnchor})
	case "last day of month", "last day of the month":
		return wrap(Rule{Freq: FreqMonthly, Interval: 1, Day: -1, Anchor: effAnchor})
	}

	if off, ok := parseEasterExpr(s); ok {
		r := Rule{
			Freq:     FreqEaster,
			Offset:   off,
			Deadline: deadline,
			LeadDays: leadDays,
			Mode:     mode,
		}
		if hasAnchor {
			r.Anchor = anchor
		} else if deadline {
			r.Anchor = effAnchor
		}
		if err := r.Validate(); err != nil {
			return ParsedRule{}, err
		}
		var suggest Kind
		if !deadline && !hasMode {
			suggest = KindHoliday
		}
		return ParsedRule{
			Rule:             r,
			SuggestKind:      suggest,
			ExplicitMode:     hasMode,
			ExplicitDeadline: deadline,
			ExplicitLead:     hasLead,
		}, nil
	}

	if strings.HasPrefix(s, "birthday ") || strings.HasPrefix(s, "bday ") {
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "birthday "), "bday "))
		md, year, err := parseBirthdaySpec(rest)
		if err != nil {
			return ParsedRule{}, err
		}
		ld := leadDays
		if !hasLead {
			ld = 7
		}
		var anc Date
		if hasAnchor {
			anc = anchor
		} else if year > 0 {
			anc = md.InYear(year)
		}
		r := Rule{
			Freq:     FreqYearly,
			Interval: 1,
			Month:    md.Month,
			Day:      md.Day,
			Anchor:   anc,
			Mode:     AnchorFixed,
			Deadline: deadline,
			LeadDays: ld,
		}
		if err := r.Validate(); err != nil {
			return ParsedRule{}, err
		}
		return ParsedRule{
			Rule:             r,
			SuggestKind:      KindBirthday,
			OriginYear:       year,
			ExplicitMode:     hasMode,
			ExplicitDeadline: deadline,
			ExplicitLead:     hasLead,
		}, nil
	}

	if s == "weekly" || strings.HasPrefix(s, "weekly ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "weekly"))
		mask, err := parseWeeklyTail(rest, mode, effAnchor)
		if err != nil {
			return ParsedRule{}, err
		}
		return wrap(Rule{Freq: FreqWeekly, Interval: 1, Weekdays: mask, Anchor: effAnchor})
	}

	if s == "monthly" || strings.HasPrefix(s, "monthly ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "monthly"))
		r, err := parseMonthlyTail(1, rest, mode, effAnchor)
		if err != nil {
			return ParsedRule{}, err
		}
		return wrap(r)
	}

	if s == "quarterly" || strings.HasPrefix(s, "quarterly ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "quarterly"))
		if strings.HasPrefix(rest, "on ") {
			tail := strings.TrimSpace(strings.TrimPrefix(rest, "on "))
			if mds, err := parseMonthDayList(tail); err == nil {
				return wrap(Rule{Freq: FreqDates, Dates: mds, Anchor: effAnchor})
			}
			rest = tail
		}
		r, err := parseQuarterlyTail(1, rest, effAnchor)
		if err != nil {
			return ParsedRule{}, err
		}
		return wrap(r)
	}

	if s == "yearly" || strings.HasPrefix(s, "yearly ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "yearly"))
		r, err := parseYearlyTail(1, rest, effAnchor, hasAnchor)
		if err != nil {
			return ParsedRule{}, err
		}
		return wrap(r)
	}

	if strings.HasPrefix(s, "on ") {
		mds, err := parseMonthDayList(strings.TrimSpace(strings.TrimPrefix(s, "on ")))
		if err == nil {
			return wrap(Rule{Freq: FreqDates, Dates: mds, Anchor: effAnchor})
		}
	}

	if strings.HasPrefix(s, "every ") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "every "))
		if r, err := parseEvery(rest, mode, effAnchor, hasAnchor); err == nil {
			return wrap(r)
		} else if mask, merr := parseWeekdayList(rest); merr == nil {
			return wrap(Rule{Freq: FreqWeekly, Interval: 1, Weekdays: mask, Anchor: effAnchor})
		} else {
			return ParsedRule{}, err
		}
	}

	if r, err := parseEvery(s, mode, effAnchor, hasAnchor); err == nil {
		return wrap(r)
	}

	if nth, wd, ok := parseQuarterOrdinalClause(s); ok {
		qm := 1
		if nth == -1 {
			qm = 3
		}
		return wrap(Rule{Freq: FreqQuarterly, Interval: 1, Nth: nth, Weekday: wd, QuarterMonth: qm, Anchor: effAnchor})
	}

	// "<ord> <weekday> of [the] month" or "<ord> <weekday> [of] <months>"
	if nth, wd, months, ok := parseOrdinalClause(s); ok {
		if months == 0 {
			return wrap(Rule{Freq: FreqMonthly, Interval: 1, Nth: nth, Weekday: wd, Anchor: effAnchor})
		}
		r := Rule{Freq: FreqYearly, Interval: 1, Nth: nth, Weekday: wd, Anchor: effAnchor}
		setYearlyMonths(&r, months)
		return wrap(r)
	}

	if strings.HasPrefix(s, "last day of ") {
		if mask, err := parseMonthList(stripOnThe(strings.TrimPrefix(s, "last day of "))); err == nil {
			r := Rule{Freq: FreqYearly, Interval: 1, Day: -1, Anchor: effAnchor}
			setYearlyMonths(&r, mask)
			return wrap(r)
		}
	}

	// Multiple month-days separated by commas, e.g. "jan 15, apr 15, jul 15, oct 15"
	if strings.Contains(s, ",") {
		if mds, err := parseMonthDayList(s); err == nil && len(mds) >= 2 {
			return wrap(Rule{Freq: FreqDates, Dates: mds, Anchor: effAnchor})
		}
	}

	// Bare weekday list, e.g. "mon, thu" or "mon"
	if mask, err := parseWeekdayList(s); err == nil {
		return wrap(Rule{Freq: FreqWeekly, Interval: 1, Weekdays: mask, Anchor: effAnchor})
	}

	// Single date -> FreqOnce
	if d, err := parseFullDate(s, ref); err == nil {
		return wrap(Rule{Freq: FreqOnce, Anchor: d})
	}

	return ParsedRule{}, fmt.Errorf("cannot understand schedule %q", strings.TrimSpace(input))
}

func parseLeadInner(inner string) (int, bool) {
	if !strings.HasPrefix(inner, "-") {
		return 0, false
	}
	num := strings.TrimSpace(strings.TrimPrefix(inner, "-"))
	num = strings.TrimSuffix(num, "days")
	num = strings.TrimSuffix(num, "day")
	num = strings.TrimSuffix(num, "d")
	num = strings.TrimSpace(num)
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func stripTrailingLead(s string) (int, string, bool) {
	fields := strings.Fields(s)
	n := len(fields)
	if n >= 2 && (fields[n-2] == "lead" || fields[n-2] == "remind") {
		if v, ok := parseDayCountToken(fields[n-1]); ok {
			return v, strings.Join(fields[:n-2], " "), true
		}
	}
	if n >= 2 && fields[n-1] == "early" {
		if v, ok := parseDayCountToken(fields[n-2]); ok {
			return v, strings.Join(fields[:n-2], " "), true
		}
	}
	if n >= 3 && fields[n-1] == "early" && (fields[n-2] == "day" || fields[n-2] == "days") {
		if v, err := strconv.Atoi(fields[n-3]); err == nil && v >= 0 {
			return v, strings.Join(fields[:n-3], " "), true
		}
	}
	return 0, s, false
}

func parseDayCountToken(tok string) (int, bool) {
	tok = strings.TrimSuffix(tok, "days")
	tok = strings.TrimSuffix(tok, "day")
	tok = strings.TrimSuffix(tok, "d")
	v, err := strconv.Atoi(tok)
	return v, err == nil && v >= 0
}

func parseWeeklyTail(rest string, mode AnchorMode, anchor Date) (WeekdayMask, error) {
	if rest == "" {
		if mode == AnchorAfterDone {
			return 0, nil
		}
		return WeekdayBit(anchor.Weekday()), nil
	}
	return parseWeekdayList(rest)
}

func stripOnThe(s string) string {
	s = strings.TrimSpace(s)
	for {
		switch {
		case strings.HasPrefix(s, "on the "):
			s = strings.TrimSpace(strings.TrimPrefix(s, "on the "))
		case strings.HasPrefix(s, "on "):
			s = strings.TrimSpace(strings.TrimPrefix(s, "on "))
		case strings.HasPrefix(s, "the "):
			s = strings.TrimSpace(strings.TrimPrefix(s, "the "))
		default:
			return s
		}
	}
}

func parseDayNumber(s string) (int, bool) {
	s = strings.TrimSpace(s)
	for _, suf := range []string{"st", "nd", "rd", "th"} {
		if strings.HasSuffix(s, suf) {
			s = strings.TrimSuffix(s, suf)
			break
		}
	}
	d, err := strconv.Atoi(s)
	if err != nil || d < 1 || d > 31 {
		return 0, false
	}
	return d, true
}

func parseMonthList(s string) (MonthMask, error) {
	parts := strings.Fields(strings.ReplaceAll(s, ",", " "))
	var mask MonthMask
	for _, p := range parts {
		if p == "and" || p == "&" {
			continue
		}
		mon, ok := parseMonthName(p)
		if !ok {
			return 0, fmt.Errorf("unknown month %q", p)
		}
		mask |= MonthBit(mon)
	}
	if mask == 0 {
		return 0, errors.New("empty month list")
	}
	return mask, nil
}

func setYearlyMonths(r *Rule, mask MonthMask) {
	if m, ok := singleMonth(mask); ok {
		r.Month = m
		r.Months = 0
	} else {
		r.Month = 0
		r.Months = mask
	}
}

func ParseDateFlex(s string, ref Date) (Date, error) {
	if ref.IsZero() {
		ref = Today()
	}
	norm := strings.Join(strings.Fields(strings.ToLower(s)), " ")
	switch norm {
	case "":
		return Date{}, nil
	case "today":
		return ref, nil
	case "tomorrow":
		return ref.AddDays(1), nil
	}
	return parseFullDate(norm, ref)
}

func ParseMonthDayList(s string) ([]MonthDay, error) {
	norm := strings.Join(strings.Fields(strings.ToLower(s)), " ")
	return parseMonthDayList(norm)
}

func parseMonthlyTail(interval int, rest string, mode AnchorMode, anchor Date) (Rule, error) {
	r := Rule{Freq: FreqMonthly, Interval: interval, Anchor: anchor}
	rest = stripOnThe(rest)
	if rest == "" {
		if mode != AnchorAfterDone {
			r.Day = anchor.Day
		}
		return r, nil
	}
	switch rest {
	case "last", "end", "last day", "last day of month", "last day of the month":
		r.Day = -1
		return r, nil
	}
	if d, ok := parseDayNumber(rest); ok {
		r.Day = d
		return r, nil
	}
	if nth, wd, months, ok := parseOrdinalClause(rest); ok && months == 0 {
		r.Nth, r.Weekday = nth, wd
		return r, nil
	}
	return Rule{}, fmt.Errorf("invalid monthly option %q", rest)
}

func parseQuarterlyTail(interval int, rest string, anchor Date) (Rule, error) {
	r := Rule{Freq: FreqQuarterly, Interval: interval, Anchor: anchor}
	rest = stripOnThe(rest)
	explicitQM := 0
	f := strings.Fields(rest)
	if len(f) > 0 {
		switch f[0] {
		case "m1", "m2", "m3":
			explicitQM = int(f[0][1] - '0')
			rest = stripOnThe(strings.Join(f[1:], " "))
		case "month":
			if len(f) >= 2 && (f[1] == "1" || f[1] == "2" || f[1] == "3") {
				explicitQM = int(f[1][0] - '0')
				rest = stripOnThe(strings.Join(f[2:], " "))
			}
		}
	}
	setQM := func(def int) {
		if explicitQM != 0 {
			r.QuarterMonth = explicitQM
		} else {
			r.QuarterMonth = def
		}
	}
	switch rest {
	case "", "start", "1st", "first":
		r.Day = 1
		setQM(1)
		return r, nil
	case "last", "end", "last day", "last day of quarter", "last day of the quarter":
		r.Day = -1
		setQM(3)
		return r, nil
	}
	if d, ok := parseDayNumber(rest); ok {
		r.Day = d
		setQM(1)
		return r, nil
	}
	if nth, wd, ok := parseQuarterOrdinalClause(rest); ok {
		r.Nth, r.Weekday = nth, wd
		if nth == -1 {
			setQM(3)
		} else {
			setQM(1)
		}
		return r, nil
	}
	if nth, wd, ok := parseQuarterOrdinalClause(rest + " of quarter"); ok {
		r.Nth, r.Weekday = nth, wd
		if nth == -1 {
			setQM(3)
		} else {
			setQM(1)
		}
		return r, nil
	}
	return Rule{}, fmt.Errorf("invalid quarterly option %q", rest)
}

func parseEasterExpr(s string) (int, bool) {
	switch s {
	case "easter", "easter sunday":
		return 0, true
	case "good friday":
		return -2, true
	case "easter monday":
		return 1, true
	case "ascension", "ascension day":
		return 39, true
	case "pentecost", "whit sunday":
		return 49, true
	}
	if !strings.HasPrefix(s, "easter") {
		return 0, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(s, "easter"))
	if rest == "" {
		return 0, true
	}
	if rest[0] != '+' && rest[0] != '-' {
		return 0, false
	}
	sign := 1
	if rest[0] == '-' {
		sign = -1
	}
	num := strings.TrimSpace(rest[1:])
	num = strings.TrimSuffix(num, "days")
	num = strings.TrimSuffix(num, "day")
	num = strings.TrimSuffix(num, "d")
	num = strings.TrimSpace(num)
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 {
		return 0, false
	}
	return sign * n, true
}

func parseYearlyTail(interval int, rest string, anchor Date, hasAnchor bool) (Rule, error) {
	r := Rule{Freq: FreqYearly, Interval: interval, Anchor: anchor}
	rest = stripOnThe(rest)
	if rest == "" {
		r.Month, r.Day = anchor.Month, anchor.Day
		return r, nil
	}
	if nth, wd, months, ok := parseOrdinalClause(rest); ok && months != 0 {
		r.Nth, r.Weekday = nth, wd
		setYearlyMonths(&r, months)
		return r, nil
	}
	for _, pfx := range []string{"last day of ", "last of "} {
		if strings.HasPrefix(rest, pfx) {
			monStr := stripOnThe(strings.TrimPrefix(rest, pfx))
			if mask, err := parseMonthList(monStr); err == nil {
				r.Day = -1
				setYearlyMonths(&r, mask)
				return r, nil
			}
		}
	}
	if idx := strings.Index(rest, " of "); idx > 0 {
		dayStr := strings.TrimSpace(rest[:idx])
		monStr := stripOnThe(rest[idx+4:])
		if d, ok := parseDayNumber(dayStr); ok {
			if mask, err := parseMonthList(monStr); err == nil {
				r.Day = d
				setYearlyMonths(&r, mask)
				return r, nil
			}
		}
	}
	if d, err := parseStrictFullDate(rest); err == nil {
		r.Month, r.Day = d.Month, d.Day
		if !hasAnchor {
			r.Anchor = d
		}
		return r, nil
	}
	if md, err := parseMonthDayToken(rest); err == nil {
		r.Month, r.Day = md.Month, md.Day
		return r, nil
	}
	return Rule{}, fmt.Errorf("invalid yearly option %q", rest)
}

func parseEvery(rest string, mode AnchorMode, anchor Date, hasAnchor bool) (Rule, error) {
	if rest == "" {
		return Rule{}, errors.New("expected interval after 'every'")
	}
	fields := strings.Fields(rest)
	n, unit, idx, ok := splitCountUnit(fields)
	if !ok || n < 1 {
		return Rule{}, fmt.Errorf("invalid interval %q", rest)
	}
	tail := strings.Join(fields[idx:], " ")
	switch unit {
	case "d", "day", "days":
		if tail != "" {
			return Rule{}, fmt.Errorf("unexpected %q after daily interval", tail)
		}
		return Rule{Freq: FreqDaily, Interval: n, Anchor: anchor}, nil
	case "w", "wk", "wks", "week", "weeks":
		mask, err := parseWeeklyTail(tail, mode, anchor)
		if err != nil {
			return Rule{}, err
		}
		return Rule{Freq: FreqWeekly, Interval: n, Weekdays: mask, Anchor: anchor}, nil
	case "m", "mo", "mos", "month", "months":
		return parseMonthlyTail(n, tail, mode, anchor)
	case "q", "qtr", "qtrs", "quarter", "quarters":
		return parseQuarterlyTail(n, tail, anchor)
	case "y", "yr", "yrs", "year", "years":
		return parseYearlyTail(n, tail, anchor, hasAnchor)
	}
	return Rule{}, fmt.Errorf("unknown interval unit %q", unit)
}

func splitCountUnit(fields []string) (int, string, int, bool) {
	if len(fields) == 0 {
		return 0, "", 0, false
	}
	first := fields[0]
	splitAt := 0
	for splitAt < len(first) && unicode.IsDigit(rune(first[splitAt])) {
		splitAt++
	}
	if splitAt == 0 {
		return 0, "", 0, false
	}
	n, err := strconv.Atoi(first[:splitAt])
	if err != nil {
		return 0, "", 0, false
	}
	if splitAt < len(first) {
		return n, first[splitAt:], 1, true
	}
	if len(fields) < 2 {
		return 0, "", 0, false
	}
	return n, fields[1], 2, true
}

func parseWeekdayToken(s string) (time.Weekday, bool) {
	switch strings.TrimSuffix(s, "s") {
	case "mon", "monday":
		return time.Monday, true
	case "tue", "tues", "tuesday":
		return time.Tuesday, true
	case "wed", "wednesday":
		return time.Wednesday, true
	case "thu", "thur", "thurs", "thursday":
		return time.Thursday, true
	case "fri", "friday":
		return time.Friday, true
	case "sat", "saturday":
		return time.Saturday, true
	case "sun", "sunday":
		return time.Sunday, true
	}
	return 0, false
}

func parseWeekdayList(s string) (WeekdayMask, error) {
	parts := strings.Fields(strings.ReplaceAll(s, ",", " "))
	if len(parts) == 0 {
		return 0, errors.New("empty weekday list")
	}
	var mask WeekdayMask
	for _, p := range parts {
		wd, ok := parseWeekdayToken(p)
		if !ok {
			return 0, fmt.Errorf("unknown weekday %q", p)
		}
		mask |= WeekdayBit(wd)
	}
	return mask, nil
}

func parseOrdinalToken(s string) (int, bool) {
	switch s {
	case "1", "1st", "first":
		return 1, true
	case "2", "2nd", "second":
		return 2, true
	case "3", "3rd", "third":
		return 3, true
	case "4", "4th", "fourth":
		return 4, true
	case "last":
		return -1, true
	}
	return 0, false
}

func parseMonthName(s string) (time.Month, bool) {
	switch s {
	case "jan", "january":
		return time.January, true
	case "feb", "february":
		return time.February, true
	case "mar", "march":
		return time.March, true
	case "apr", "april":
		return time.April, true
	case "may":
		return time.May, true
	case "jun", "june":
		return time.June, true
	case "jul", "july":
		return time.July, true
	case "aug", "august":
		return time.August, true
	case "sep", "sept", "september":
		return time.September, true
	case "oct", "october":
		return time.October, true
	case "nov", "november":
		return time.November, true
	case "dec", "december":
		return time.December, true
	}
	return 0, false
}

// parseOrdinalClause recognizes "<ord> <weekday> [of/in [the] month | of/in <months>]".
func parseOrdinalClause(s string) (int, time.Weekday, MonthMask, bool) {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, 0, 0, false
	}
	nth, ok := parseOrdinalToken(f[0])
	if !ok {
		return 0, 0, 0, false
	}
	wd, ok := parseWeekdayToken(f[1])
	if !ok {
		return 0, 0, 0, false
	}
	rest := f[2:]
	if len(rest) == 0 {
		return nth, wd, 0, true
	}
	if rest[0] == "of" || rest[0] == "in" {
		rest = rest[1:]
	}
	if len(rest) == 1 && rest[0] == "month" {
		return nth, wd, 0, true
	}
	if len(rest) == 2 && rest[0] == "the" && rest[1] == "month" {
		return nth, wd, 0, true
	}
	if len(rest) >= 1 {
		if mask, err := parseMonthList(strings.Join(rest, " ")); err == nil {
			return nth, wd, mask, true
		}
	}
	return 0, 0, 0, false
}

func parseQuarterOrdinalClause(s string) (int, time.Weekday, bool) {
	f := strings.Fields(s)
	if len(f) < 3 {
		return 0, 0, false
	}
	nth, ok := parseOrdinalToken(f[0])
	if !ok {
		return 0, 0, false
	}
	wd, ok := parseWeekdayToken(f[1])
	if !ok {
		return 0, 0, false
	}
	rest := f[2:]
	if len(rest) > 0 && rest[0] == "of" {
		rest = rest[1:]
	}
	if len(rest) > 0 && rest[0] == "the" {
		rest = rest[1:]
	}
	if len(rest) == 1 && (rest[0] == "quarter" || rest[0] == "qtr") {
		return nth, wd, true
	}
	return 0, 0, false
}

func parseStrictFullDate(s string) (Date, error) {
	s = strings.TrimSpace(s)
	if d, err := ParseDate(s); err == nil && !d.IsZero() {
		return d, nil
	}
	// DD.MM.YYYY
	if t, err := time.Parse("02.01.2006", s); err == nil {
		return DateOf(t), nil
	}
	// "dec 20 2026" or "20 dec 2026"
	f := strings.Fields(s)
	if len(f) == 3 {
		if y, err := strconv.Atoi(f[2]); err == nil && y >= 1000 && y <= 9999 {
			if md, err := parseMonthDayToken(f[0] + " " + f[1]); err == nil {
				if md.Day <= DaysInMonth(y, md.Month) {
					return Date{Year: y, Month: md.Month, Day: md.Day}, nil
				}
			}
		}
	}
	return Date{}, fmt.Errorf("invalid date %q", s)
}

func parseFullDate(s string, ref Date) (Date, error) {
	if d, err := parseStrictFullDate(s); err == nil {
		return d, nil
	}
	if md, err := parseMonthDayToken(s); err == nil {
		return nextMonthDayOnOrAfter(md, ref), nil
	}
	return Date{}, fmt.Errorf("invalid date %q", s)
}

func nextMonthDayOnOrAfter(md MonthDay, ref Date) Date {
	cand := md.InYear(ref.Year)
	if cand.Before(ref) {
		cand = md.InYear(ref.Year + 1)
	}
	return cand
}

func ParseMonthDayFlex(s string) (MonthDay, int, error) {
	return parseBirthdaySpec(strings.Join(strings.Fields(strings.ToLower(s)), " "))
}

func parseBirthdaySpec(s string) (MonthDay, int, error) {
	if d, err := parseStrictFullDate(s); err == nil {
		return MonthDay{Month: d.Month, Day: d.Day}, d.Year, nil
	}
	if md, err := parseMonthDayToken(s); err == nil {
		return md, 0, nil
	}
	return MonthDay{}, 0, fmt.Errorf("invalid birthday date %q", s)
}

func parseMonthDayToken(s string) (MonthDay, error) {
	s = strings.TrimSpace(strings.TrimSuffix(s, "."))
	if md, err := ParseMonthDay(s); err == nil {
		return md, nil
	}
	// DD.MM (e.g. 15.01 or 15.1)
	if strings.Contains(s, ".") && !strings.Contains(s, " ") {
		parts := strings.Split(s, ".")
		if len(parts) == 2 {
			d, err1 := strconv.Atoi(parts[0])
			m, err2 := strconv.Atoi(parts[1])
			if err1 == nil && err2 == nil {
				md := MonthDay{Month: time.Month(m), Day: d}
				if md.Valid() {
					return md, nil
				}
			}
		}
	}
	// MM/DD
	if strings.Contains(s, "/") && !strings.Contains(s, " ") {
		parts := strings.Split(s, "/")
		if len(parts) == 2 {
			m, err1 := strconv.Atoi(parts[0])
			d, err2 := strconv.Atoi(parts[1])
			if err1 == nil && err2 == nil {
				md := MonthDay{Month: time.Month(m), Day: d}
				if md.Valid() {
					return md, nil
				}
			}
		}
	}
	// "jan 15" or "15 jan"
	f := strings.Fields(s)
	if len(f) == 2 {
		if mon, ok := parseMonthName(f[0]); ok {
			if d, err := strconv.Atoi(strings.TrimRight(f[1], "stndrh")); err == nil {
				md := MonthDay{Month: mon, Day: d}
				if md.Valid() {
					return md, nil
				}
			}
		}
		if mon, ok := parseMonthName(f[1]); ok {
			if d, err := strconv.Atoi(strings.TrimRight(f[0], "stndrh")); err == nil {
				md := MonthDay{Month: mon, Day: d}
				if md.Valid() {
					return md, nil
				}
			}
		}
	}
	return MonthDay{}, fmt.Errorf("invalid month-day %q", s)
}

func parseMonthDayList(s string) ([]MonthDay, error) {
	raw := strings.Split(s, ",")
	var out []MonthDay
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		md, err := parseMonthDayToken(p)
		if err != nil {
			return nil, err
		}
		out = append(out, md)
	}
	if len(out) == 0 {
		return nil, errors.New("empty date list")
	}
	return sortedDates(out), nil
}
