package plan

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func d(y int, m time.Month, day int) Date { return NewDate(y, m, day) }

func TestDateMath(t *testing.T) {
	if got := d(2026, time.November, 30).AddDays(1); !got.Equal(d(2026, time.December, 1)) {
		t.Fatalf("AddDays(+1) = %s", got)
	}
	if got := d(2026, time.December, 1).AddDays(-2); !got.Equal(d(2026, time.November, 29)) {
		t.Fatalf("AddDays(-2) = %s", got)
	}
	if diff := d(2026, time.December, 6).DaysSince(d(2026, time.November, 29)); diff != 7 {
		t.Fatalf("DaysSince = %d, want 7", diff)
	}
	if got := DaysInMonth(2024, time.February); got != 29 {
		t.Fatalf("leap feb = %d", got)
	}
	if got := DaysInMonth(2026, time.February); got != 28 {
		t.Fatalf("non-leap feb = %d", got)
	}
	if got := d(2026, time.January, 31).AddMonthsClamped(1, 31); !got.Equal(d(2026, time.February, 28)) {
		t.Fatalf("AddMonthsClamped non-leap = %s", got)
	}
	if got := d(2024, time.January, 31).AddMonthsClamped(1, 31); !got.Equal(d(2024, time.February, 29)) {
		t.Fatalf("AddMonthsClamped leap = %s", got)
	}
	if got := d(2026, time.February, 28).AddMonthsClamped(1, -1); !got.Equal(d(2026, time.March, 31)) {
		t.Fatalf("AddMonthsClamped last = %s", got)
	}
	if got := d(2026, time.February, 15).AddMonthsClamped(-2, 15); !got.Equal(d(2025, time.December, 15)) {
		t.Fatalf("AddMonthsClamped negative = %s", got)
	}
	if got, ok := NthWeekdayOfMonth(2026, time.November, time.Sunday, -1); !ok || !got.Equal(d(2026, time.November, 29)) {
		t.Fatalf("last sun Nov 2026 = %s (%v)", got, ok)
	}
	if got, ok := NthWeekdayOfMonth(2026, time.November, time.Tuesday, 2); !ok || !got.Equal(d(2026, time.November, 10)) {
		t.Fatalf("2nd tue Nov 2026 = %s (%v)", got, ok)
	}
	if _, ok := NthWeekdayOfMonth(2026, time.December, time.Monday, 5); ok {
		t.Fatal("expected no 5th Monday in Dec 2026")
	}
	if got := ISOWeekMonday(d(2026, time.December, 3)); !got.Equal(d(2026, time.November, 30)) {
		t.Fatalf("ISOWeekMonday = %s", got)
	}
}

func TestRuleRecurrence(t *testing.T) {
	ref := d(2026, time.November, 30)

	// Once (undated & dated)
	if _, ok := (Rule{Freq: FreqOnce}).NextAfter(ref, true); ok {
		t.Fatal("undated once should have no occurrence")
	}
	once := Rule{Freq: FreqOnce, Anchor: d(2026, time.December, 5)}
	if got, ok := once.NextAfter(ref, true); !ok || !got.Equal(d(2026, time.December, 5)) {
		t.Fatalf("dated once = %s (%v)", got, ok)
	}
	if _, ok := once.NextAfter(d(2026, time.December, 6), true); ok {
		t.Fatal("dated once past anchor should stop")
	}

	// Daily / every 3 days
	every3d := Rule{Freq: FreqDaily, Interval: 3, Anchor: d(2026, time.November, 28)}
	if got := every3d.Preview(d(2026, time.November, 29), 3); !slices.Equal(got, []Date{
		d(2026, time.December, 1), d(2026, time.December, 4), d(2026, time.December, 7),
	}) {
		t.Fatalf("every 3d preview = %v", got)
	}
	if prev, ok := every3d.PrevBefore(d(2026, time.December, 1)); !ok || !prev.Equal(d(2026, time.November, 28)) {
		t.Fatalf("every 3d PrevBefore = %s (%v)", prev, ok)
	}
	if _, ok := every3d.PrevBefore(d(2026, time.November, 28)); ok {
		t.Fatal("PrevBefore before Anchor should be false")
	}

	// Weekly / every 2w Mon, Thu
	biweekly := Rule{
		Freq:     FreqWeekly,
		Interval: 2,
		Anchor:   d(2026, time.November, 30),
		Weekdays: WeekdayBit(time.Monday) | WeekdayBit(time.Thursday),
	}
	if got := biweekly.Preview(ref, 4); !slices.Equal(got, []Date{
		d(2026, time.November, 30),
		d(2026, time.December, 3),
		d(2026, time.December, 14),
		d(2026, time.December, 17),
	}) {
		t.Fatalf("biweekly = %v", got)
	}

	// Monthly 31st clamped & last Sunday
	m31 := Rule{Freq: FreqMonthly, Interval: 1, Anchor: d(2026, time.January, 31), Day: 31}
	if got, ok := m31.NextAfter(d(2026, time.February, 1), true); !ok || !got.Equal(d(2026, time.February, 28)) {
		t.Fatalf("monthly 31 in Feb = %s (%v)", got, ok)
	}
	lastSun := Rule{Freq: FreqMonthly, Interval: 1, Anchor: d(2026, time.November, 1), Nth: -1, Weekday: time.Sunday}
	if got := lastSun.Preview(d(2026, time.November, 1), 3); !slices.Equal(got, []Date{
		d(2026, time.November, 29),
		d(2026, time.December, 27),
		d(2027, time.January, 31),
	}) {
		t.Fatalf("last sun preview = %v", got)
	}

	// Quarterly uneven specific dates
	qDates := Rule{
		Freq:   FreqDates,
		Anchor: d(2026, time.January, 1),
		Dates: []MonthDay{
			{time.January, 15},
			{time.April, 15},
			{time.June, 15},
			{time.September, 15},
		},
	}
	if got := qDates.Preview(d(2026, time.June, 16), 3); !slices.Equal(got, []Date{
		d(2026, time.September, 15),
		d(2027, time.January, 15),
		d(2027, time.April, 15),
	}) {
		t.Fatalf("qDates preview = %v", got)
	}
	if prev, ok := qDates.PrevBefore(d(2026, time.January, 20)); !ok || !prev.Equal(d(2026, time.January, 15)) {
		t.Fatalf("qDates PrevBefore = %s (%v)", prev, ok)
	}

	// Yearly Feb 29 clamped to Feb 28 in non-leap year
	leap := Rule{Freq: FreqYearly, Interval: 1, Anchor: d(2024, time.February, 29), Month: time.February, Day: 29}
	if got, ok := leap.NextAfter(d(2026, time.January, 1), true); !ok || !got.Equal(d(2026, time.February, 28)) {
		t.Fatalf("leap yearly in 2026 = %s (%v)", got, ok)
	}

	// Rolling after_done
	roll := Rule{Freq: FreqDaily, Interval: 5, Mode: AnchorAfterDone}
	if next, ok := roll.AdvanceAfterDone(d(2026, time.November, 28)); !ok || !next.Equal(d(2026, time.December, 3)) {
		t.Fatalf("AdvanceAfterDone = %s (%v)", next, ok)
	}
}

func TestParseRuleAndFormat(t *testing.T) {
	ref := d(2026, time.November, 30)
	cases := []struct {
		in   string
		want Freq
	}{
		{"ad-hoc", FreqAnytime},
		{"as needed", FreqAnytime},
		{"one-off", FreqOnce},
		{"2026-12-20", FreqOnce},
		{"daily", FreqDaily},
		{"3d after done", FreqDaily},
		{"every 3d after done", FreqDaily},
		{"weekly", FreqWeekly},
		{"2w mon,thu", FreqWeekly},
		{"every 2w mon,thu", FreqWeekly},
		{"weekdays", FreqWeekly},
		{"monthly 15", FreqMonthly},
		{"monthly last", FreqMonthly},
		{"last sun of month", FreqMonthly},
		{"every 2m 10", FreqMonthly},
		{"every 2 months on the last saturday", FreqMonthly},
		{"every 3 months on the 2nd tuesday", FreqMonthly},
		{"every 3m 15", FreqMonthly},
		{"quarterly", FreqQuarterly},
		{"quarterly on 15", FreqQuarterly},
		{"quarterly m2 last sat", FreqQuarterly},
		{"end of quarter", FreqQuarterly},
		{"last sat of quarter", FreqQuarterly},
		{"every 2 quarters on the last saturday", FreqQuarterly},
		{"1st mon of quarter", FreqQuarterly},
		{"before end of quarter (-30d)", FreqQuarterly},
		{"quarterly on 15.01, 15.04, 15.07, 15.10", FreqDates},
		{"before jan 15, apr 15, jul 15, oct 15 (-10d)", FreqDates},
		{"yearly mar 14", FreqYearly},
		{"yearly last day of feb", FreqYearly},
		{"yearly 15 of jan, may, sep", FreqYearly},
		{"last sunday of mar, oct", FreqYearly},
		{"every 2 years on the 3rd wednesday of october", FreqYearly},
		{"birthday 1992-03-14", FreqYearly},
		{"birthday mar 14", FreqYearly},
		{"easter", FreqEaster},
		{"good friday", FreqEaster},
		{"easter monday", FreqEaster},
		{"easter +49d", FreqEaster},
	}
	for _, tc := range cases {
		pr, err := ParseRule(tc.in, ref)
		if err != nil {
			t.Fatalf("ParseRule(%q): %v", tc.in, err)
		}
		if pr.Rule.Freq != tc.want {
			t.Fatalf("ParseRule(%q) freq = %s, want %s", tc.in, pr.Rule.Freq, tc.want)
		}
		formatted := pr.Rule.Format()
		rt, err := ParseRule(formatted, ref)
		if err != nil {
			t.Fatalf("round-trip ParseRule(%q -> %q): %v", tc.in, formatted, err)
		}
		if rt.Rule.Freq != pr.Rule.Freq || rt.Rule.Interval != pr.Rule.Interval ||
			rt.Rule.Mode != pr.Rule.Mode || rt.Rule.Deadline != pr.Rule.Deadline ||
			rt.Rule.LeadDays != pr.Rule.LeadDays || rt.Rule.Day != pr.Rule.Day ||
			rt.Rule.Nth != pr.Rule.Nth || rt.Rule.Weekday != pr.Rule.Weekday ||
			rt.Rule.Weekdays != pr.Rule.Weekdays || rt.Rule.Month != pr.Rule.Month ||
			rt.Rule.Months != pr.Rule.Months || rt.Rule.QuarterMonth != pr.Rule.QuarterMonth ||
			rt.Rule.Offset != pr.Rule.Offset || !slices.Equal(rt.Rule.Dates, pr.Rule.Dates) {
			t.Fatalf("round-trip mismatch for %q -> %q: got %+v, want %+v", tc.in, formatted, rt.Rule, pr.Rule)
		}
	}

	bday, err := ParseRule("birthday 1992-03-14", ref)
	if err != nil || bday.SuggestKind != KindBirthday || bday.OriginYear != 1992 || bday.Rule.LeadDays != 7 {
		t.Fatalf("birthday parsed = %+v, err = %v", bday, err)
	}
	bdayNoYear, err := ParseRule("birthday mar 14", ref)
	if err != nil || bdayNoYear.SuggestKind != KindBirthday || bdayNoYear.OriginYear != 0 || !bdayNoYear.Rule.Anchor.IsZero() {
		t.Fatalf("yearless birthday parsed = %+v, err = %v", bdayNoYear, err)
	}
	dl, err := ParseRule("before jan 15, apr 15, jul 15, oct 15 (-10d)", ref)
	if err != nil || !dl.Rule.Deadline || dl.Rule.LeadDays != 10 || len(dl.Rule.Dates) != 4 {
		t.Fatalf("deadline parsed = %+v, err = %v", dl, err)
	}
}

func TestStoreAndAgenda(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	today := d(2026, time.November, 30)
	winStart := today.AddDays(-1) // 2026-11-29
	winEnd := today.AddDays(6)    // 2026-12-06

	trashRule, _ := ParseRule("every wed", d(2026, time.November, 1))
	trash, err := st.SaveItem(Item{
		Title:  "Take out trash",
		Kind:   KindChore,
		Effort: EffortMedium,
		Rule:   trashRule.Rule,
	})
	if err != nil {
		t.Fatal(err)
	}

	sheetsRule, _ := ParseRule("every 14d after done", d(2026, time.November, 10))
	sheets, err := st.SaveItem(Item{
		Title:  "Change sheets",
		Kind:   KindChore,
		Effort: EffortSmall,
		Rule:   sheetsRule.Rule,
	})
	if err != nil {
		t.Fatal(err)
	}

	taxRule, _ := ParseRule("before 2026-12-10 (-14d)", today)
	tax, err := st.SaveItem(Item{
		Title:  "Pay taxes",
		Kind:   KindChore,
		Effort: EffortLarge,
		Rule:   taxRule.Rule,
	})
	if err != nil {
		t.Fatal(err)
	}

	bdayParsed, _ := ParseRule("birthday 1992-12-02", today)
	bday, err := st.SaveItem(Item{
		Title:      "Alex birthday",
		Kind:       bdayParsed.SuggestKind,
		OriginYear: bdayParsed.OriginYear,
		Rule:       bdayParsed.Rule,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify initial agenda:
	// - trash prev occurrence (Nov 25) appears ONCE in Earlier; Dec 02 in Days.
	// - sheets initial anchor (Nov 10) appears ONCE in Earlier.
	// - tax (Dec 10) appears in Upcoming (10d left <= 14d).
	// - bday appears on Dec 02 with Age 34.
	items, err := st.Items()
	if err != nil {
		t.Fatal(err)
	}
	comps, err := st.Completions()
	if err != nil {
		t.Fatal(err)
	}
	w := BuildWindow(items, comps, winStart, winEnd, today)
	if len(w.Earlier) != 2 {
		t.Fatalf("Earlier = %d items, want 2: %+v", len(w.Earlier), w.Earlier)
	}
	if len(w.Upcoming) != 1 || w.Upcoming[0].Item.ID != tax.ID || w.Upcoming[0].LeadDaysLeft != 10 {
		t.Fatalf("Upcoming = %+v", w.Upcoming)
	}

	var sawBday, sawTrashDec2 bool
	for _, day := range w.Days {
		if day.Date.Equal(d(2026, time.December, 2)) {
			for _, e := range day.Entries {
				if e.Item.ID == bday.ID && e.Status == StatusEvent && e.Age == 34 {
					sawBday = true
				}
				if e.Item.ID == trash.ID && e.Status == StatusPending {
					sawTrashDec2 = true
				}
			}
		}
	}
	if !sawBday || !sawTrashDec2 {
		t.Fatalf("missing Dec 02 entries: sawBday=%v sawTrashDec2=%v", sawBday, sawTrashDec2)
	}

	// Complete Dec 02 trash EARLY on Nov 30 -> 25 + 5 = 30 XP, DeltaDays = -2.
	cEarly, err := st.Complete(trash, d(2026, time.December, 2), today, false)
	if err != nil {
		t.Fatal(err)
	}
	if cEarly.XP != 30 {
		t.Fatalf("early completion XP = %d, want 30", cEarly.XP)
	}

	// Complete rolling sheets LATE on Nov 30 -> full 10 XP (no penalty), advances to Dec 14.
	cLate, err := st.Complete(sheets, d(2026, time.November, 10), today, false)
	if err != nil {
		t.Fatal(err)
	}
	if cLate.XP != 10 {
		t.Fatalf("late completion XP = %d, want 10", cLate.XP)
	}

	// Skip tax deadline -> 0 XP, leaves Upcoming.
	cSkip, err := st.Complete(tax, d(2026, time.December, 10), today, true)
	if err != nil {
		t.Fatal(err)
	}
	if cSkip.XP != 0 {
		t.Fatalf("skipped XP = %d, want 0", cSkip.XP)
	}

	comps, _ = st.Completions()
	w2 := BuildWindow(items, comps, winStart, winEnd, today)
	if len(w2.Upcoming) != 0 {
		t.Fatalf("tax should leave Upcoming after skip: %+v", w2.Upcoming)
	}
	// Because Dec 02 trash was completed, Nov 25 carry-over is suppressed (no nagging after newer done).
	if len(w2.Earlier) != 0 {
		t.Fatalf("Earlier after completions = %+v, want empty", w2.Earlier)
	}

	stats := ComputeStats(comps, today)
	if stats.TotalXP != 40 || stats.DoneToday != 2 || stats.Level != 1 || stats.Heatmap[27] != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	if lv, into, need := LevelForXP(100); lv != 2 || into != 0 || need != 150 {
		t.Fatalf("LevelForXP(100) = %d, %d, %d", lv, into, need)
	}

	// Undo early trash completion -> back to pending on Dec 02, XP drops cleanly.
	if err := st.Uncomplete(cEarly.ID); err != nil {
		t.Fatal(err)
	}
	comps, _ = st.Completions()
	stats2 := ComputeStats(comps, today)
	if stats2.TotalXP != 10 {
		t.Fatalf("stats after undo = %+v", stats2)
	}

	// Settings persistence
	if err := st.SetSetting("gamification", "off"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Setting("gamification"); err != nil || got != "off" {
		t.Fatalf("setting = %q, %v", got, err)
	}
}

func TestEasterAndHolidays(t *testing.T) {
	want := map[int]Date{
		2024: d(2024, time.March, 31),
		2025: d(2025, time.April, 20),
		2026: d(2026, time.April, 5),
		2027: d(2027, time.March, 28),
		2028: d(2028, time.April, 16),
		2029: d(2029, time.April, 1),
		2030: d(2030, time.April, 21),
	}
	for y, wd := range want {
		if got := GregorianEaster(y); !got.Equal(wd) {
			t.Fatalf("GregorianEaster(%d) = %s, want %s", y, got, wd)
		}
	}

	gf, err := ParseRule("good friday", d(2026, time.November, 30))
	if err != nil || gf.SuggestKind != KindHoliday {
		t.Fatalf("good friday = %+v, %v", gf, err)
	}
	if prev, ok := gf.Rule.PrevBefore(d(2026, time.November, 30)); !ok || !prev.Equal(d(2026, time.April, 3)) {
		t.Fatalf("good friday PrevBefore = %s (%v)", prev, ok)
	}
	if next, ok := gf.Rule.NextAfter(d(2026, time.November, 30), true); !ok || !next.Equal(d(2027, time.March, 26)) {
		t.Fatalf("good friday NextAfter = %s (%v)", next, ok)
	}

	st, err := Open(filepath.Join(t.TempDir(), "holidays.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.EnsureDefaultHolidays(); err != nil {
		t.Fatal(err)
	}
	items, err := st.Items()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 14 {
		t.Fatalf("seeded holidays = %d, want 14", len(items))
	}
	if n, err := st.SeedHolidays(LatviaHolidays()); err != nil || n != 0 {
		t.Fatalf("idempotent SeedHolidays = %d, %v", n, err)
	}
	// Delete one holiday; EnsureDefaultHolidays must respect user deletion.
	if err := st.DeleteItem(items[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureDefaultHolidays(); err != nil {
		t.Fatal(err)
	}
	items2, _ := st.Items()
	if len(items2) != 13 {
		t.Fatalf("after delete + EnsureDefaultHolidays = %d, want 13", len(items2))
	}

	// Verify Mother's Day (2nd Sun of May) & Easter in BuildWindow for May 2026 and Apr 2026.
	wApr := BuildWindow(items, nil, d(2026, time.April, 1), d(2026, time.April, 10), d(2026, time.April, 1))
	var sawGF, sawEaster, sawEM bool
	for _, day := range wApr.Days {
		for _, e := range day.Entries {
			if e.Item.Title == "Good Friday" && day.Date.Equal(d(2026, time.April, 3)) {
				sawGF = true
			}
			if e.Item.Title == "Easter Sunday" && day.Date.Equal(d(2026, time.April, 5)) {
				sawEaster = true
			}
			if e.Item.Title == "Easter Monday" && day.Date.Equal(d(2026, time.April, 6)) {
				sawEM = true
			}
		}
	}
	if !sawGF || !sawEaster || !sawEM {
		t.Fatalf("Apr 2026 holidays missing: gf=%v easter=%v em=%v", sawGF, sawEaster, sawEM)
	}
}

func TestQuarterlyLooseAndYearlessBirthday(t *testing.T) {
	jan1 := d(2026, time.January, 1)

	lastSat, err := ParseRule("last sat of quarter", jan1)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastSat.Rule.Preview(jan1, 4); !slices.Equal(got, []Date{
		d(2026, time.March, 28),
		d(2026, time.June, 27),
		d(2026, time.September, 26),
		d(2026, time.December, 26),
	}) {
		t.Fatalf("last sat of quarter = %v", got)
	}

	eoq, err := ParseRule("end of quarter", jan1)
	if err != nil {
		t.Fatal(err)
	}
	if got := eoq.Rule.Preview(jan1, 4); !slices.Equal(got, []Date{
		d(2026, time.March, 31),
		d(2026, time.June, 30),
		d(2026, time.September, 30),
		d(2026, time.December, 31),
	}) {
		t.Fatalf("end of quarter = %v", got)
	}

	firstMon, err := ParseRule("1st mon of quarter", jan1)
	if err != nil {
		t.Fatal(err)
	}
	if got := firstMon.Rule.Preview(jan1, 2); !slices.Equal(got, []Date{
		d(2026, time.January, 5),
		d(2026, time.April, 6),
	}) {
		t.Fatalf("1st mon of quarter = %v", got)
	}

	// Yearless birthday expands in every year and never carries over.
	bdayPr, _ := ParseRule("birthday mar 14", d(2026, time.November, 30))
	items := []Item{{
		ID:    1,
		Title: "Sam",
		Kind:  KindBirthday,
		Rule:  bdayPr.Rule,
	}}
	for _, y := range []int{2026, 2027} {
		w := BuildWindow(items, nil, d(y, time.March, 10), d(y, time.March, 17), d(y, time.March, 16))
		if len(w.Earlier) != 0 {
			t.Fatalf("year %d birthday carried over: %+v", y, w.Earlier)
		}
		found := false
		for _, day := range w.Days {
			if day.Date.Equal(d(y, time.March, 14)) && len(day.Entries) == 1 && day.Entries[0].Age == 0 {
				found = true
			}
		}
		if !found {
			t.Fatalf("year %d yearless birthday not found on Mar 14", y)
		}
	}
}

func TestCompositionalRules(t *testing.T) {
	checkPreview := func(expr string, from Date, want []Date) {
		t.Helper()
		pr, err := ParseRule(expr, from)
		if err != nil {
			t.Fatalf("ParseRule(%q): %v", expr, err)
		}
		got := pr.Rule.Preview(from, len(want))
		if !slices.Equal(got, want) {
			t.Fatalf("%q from %s = %v, want %v", expr, from, got, want)
		}
	}

	checkPreview("every 2 months on the last saturday", d(2026, time.November, 1), []Date{
		d(2026, time.November, 28),
		d(2027, time.January, 30),
		d(2027, time.March, 27),
		d(2027, time.May, 29),
	})
	checkPreview("every 3 months on the 2nd tuesday", d(2026, time.November, 1), []Date{
		d(2026, time.November, 10),
		d(2027, time.February, 9),
		d(2027, time.May, 11),
	})
	checkPreview("every 2 quarters on the last saturday", d(2026, time.April, 1), []Date{
		d(2026, time.June, 27),
		d(2026, time.December, 26),
		d(2027, time.June, 26),
	})
	checkPreview("quarterly m2 last sat", d(2026, time.January, 1), []Date{
		d(2026, time.February, 28),
		d(2026, time.May, 30),
		d(2026, time.August, 29),
		d(2026, time.November, 28),
	})
	checkPreview("last sunday of mar, oct", d(2026, time.January, 1), []Date{
		d(2026, time.March, 29),
		d(2026, time.October, 25),
		d(2027, time.March, 28),
		d(2027, time.October, 31),
	})
	checkPreview("yearly last day of feb", d(2026, time.January, 1), []Date{
		d(2026, time.February, 28),
		d(2027, time.February, 28),
		d(2028, time.February, 29),
	})
	checkPreview("every 2 years on the 3rd wednesday of october", d(2026, time.January, 1), []Date{
		d(2026, time.October, 21),
		d(2028, time.October, 18),
	})

	dst, err := ParseRule("last sunday of mar, oct", d(2026, time.November, 1))
	if err != nil {
		t.Fatal(err)
	}
	if prev, ok := dst.Rule.PrevBefore(d(2026, time.November, 1)); !ok || !prev.Equal(d(2026, time.October, 25)) {
		t.Fatalf("last sunday of mar, oct PrevBefore = %s (%v)", prev, ok)
	}
}

func TestAsNeededRepeatable(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "anytime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	today := d(2026, time.November, 30)
	yesterday := d(2026, time.November, 29)

	dishes, err := st.SaveItem(Item{
		Title:  "Dishes",
		Kind:   KindChore,
		Effort: EffortSmall,
		Rule:   Rule{Freq: FreqAnytime},
	})
	if err != nil {
		t.Fatal(err)
	}

	c1, err := st.Complete(dishes, Date{}, yesterday, false)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := st.Complete(dishes, Date{}, today, false)
	if err != nil {
		t.Fatal(err)
	}
	c3, err := st.Complete(dishes, Date{}, today, false)
	if err != nil {
		t.Fatal(err)
	}
	if c1.XP != 10 || c2.XP != 10 || c3.XP != 10 || c2.ID == c3.ID {
		t.Fatalf("completions = %+v, %+v, %+v", c1, c2, c3)
	}

	items, _ := st.Items()
	comps, _ := st.Completions()
	w := BuildWindow(items, comps, yesterday, today.AddDays(6), today)
	if len(w.Earlier) != 0 {
		t.Fatalf("Earlier = %+v, want empty", w.Earlier)
	}
	if len(w.Unscheduled) != 1 || w.Unscheduled[0].DoneToday != 2 || !w.Unscheduled[0].LastDone.Equal(today) {
		t.Fatalf("Unscheduled = %+v", w.Unscheduled)
	}
	if len(w.Days[0].Entries) != 1 || w.Days[0].Entries[0].Status != StatusDone {
		t.Fatalf("yesterday entries = %+v", w.Days[0].Entries)
	}
	if len(w.Days[1].Entries) != 2 || w.Days[1].Entries[0].Completion.ID == w.Days[1].Entries[1].Completion.ID {
		t.Fatalf("today entries = %+v", w.Days[1].Entries)
	}

	stats := ComputeStats(comps, today)
	if stats.TotalXP != 30 || stats.DoneToday != 2 || stats.Heatmap[26] != 1 || stats.Heatmap[27] != 2 {
		t.Fatalf("stats = %+v", stats)
	}

	if err := st.Uncomplete(c2.ID); err != nil {
		t.Fatal(err)
	}
	comps, _ = st.Completions()
	w2 := BuildWindow(items, comps, yesterday, today.AddDays(6), today)
	if w2.Unscheduled[0].DoneToday != 1 || len(w2.Days[1].Entries) != 1 {
		t.Fatalf("after uncomplete: Unscheduled=%+v today=%+v", w2.Unscheduled, w2.Days[1].Entries)
	}
	if s2 := ComputeStats(comps, today); s2.TotalXP != 20 || s2.DoneToday != 1 {
		t.Fatalf("stats after uncomplete = %+v", s2)
	}
}

func TestRuleCadence(t *testing.T) {
	ref := d(2026, time.November, 30)
	cases := []struct {
		expr string
		want Cadence
	}{
		{"as-needed", CadenceAsNeeded},
		{"one-off", CadenceOnce},
		{"daily", CadenceDaily},
		{"every 3d", CadenceDaily},
		{"every 14d", CadenceWeekly},
		{"weekly", CadenceWeekly},
		{"every 2w", CadenceWeekly},
		{"every 30d", CadenceMonthly},
		{"every 2m last sat", CadenceMonthly},
		{"every 3m", CadenceQuarterly},
		{"quarterly", CadenceQuarterly},
		{"jan 15, apr 15, jul 15, oct 15", CadenceQuarterly},
		{"every 2q", CadenceYearly},
		{"last sun of mar, oct", CadenceYearly},
		{"yearly mar 14", CadenceYearly},
		{"easter", CadenceYearly},
	}
	for _, tc := range cases {
		pr, err := ParseRule(tc.expr, ref)
		if err != nil {
			t.Fatalf("ParseRule(%q): %v", tc.expr, err)
		}
		if got := pr.Rule.Cadence(); got != tc.want {
			t.Fatalf("Cadence(%q) = %s, want %s", tc.expr, got, tc.want)
		}
	}
}
