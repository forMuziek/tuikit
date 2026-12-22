package plan

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a civil calendar date with no time-of-day or timezone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

func Today() Date { return DateOf(time.Now()) }

func DateOf(t time.Time) Date {
	return Date{Year: t.Year(), Month: t.Month(), Day: t.Day()}
}

func NewDate(y int, m time.Month, d int) Date {
	if y == 0 && m == 0 && d == 0 {
		return Date{}
	}
	return DateOf(time.Date(y, m, d, 12, 0, 0, 0, time.UTC))
}

func ParseDate(s string) (Date, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Date{}, nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q: %w", s, err)
	}
	return DateOf(t), nil
}

func (d Date) IsZero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// Time uses noon UTC so date arithmetic never drifts across DST transitions.
func (d Date) Time() time.Time {
	if d.IsZero() {
		return time.Time{}
	}
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC)
}

func (d Date) Weekday() time.Weekday { return d.Time().Weekday() }

func (d Date) Compare(o Date) int {
	if d.Year != o.Year {
		return cmp.Compare(d.Year, o.Year)
	}
	if d.Month != o.Month {
		return cmp.Compare(d.Month, o.Month)
	}
	return cmp.Compare(d.Day, o.Day)
}

func (d Date) Before(o Date) bool { return d.Compare(o) < 0 }
func (d Date) After(o Date) bool  { return d.Compare(o) > 0 }
func (d Date) Equal(o Date) bool  { return d.Compare(o) == 0 }

func (d Date) AddDays(n int) Date {
	if d.IsZero() {
		return Date{}
	}
	return DateOf(d.Time().AddDate(0, 0, n))
}

func (d Date) DaysSince(o Date) int {
	return int(d.Time().Sub(o.Time()) / (24 * time.Hour))
}

func DaysInMonth(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 12, 0, 0, 0, time.UTC).Day()
}

// AddMonthsClamped adds n months, clamping to the target month's length.
// wantDay < 0 picks the last day; wantDay == 0 keeps d.Day when possible.
func (d Date) AddMonthsClamped(n int, wantDay int) Date {
	if d.IsZero() {
		return Date{}
	}
	total := d.Year*12 + int(d.Month-1) + n
	y := total / 12
	rem := total % 12
	if rem < 0 {
		rem += 12
		y--
	}
	m := time.Month(rem + 1)
	dim := DaysInMonth(y, m)
	day := wantDay
	switch {
	case day < 0:
		day = dim
	case day == 0:
		day = min(d.Day, dim)
	default:
		day = min(day, dim)
	}
	return Date{Year: y, Month: m, Day: day}
}

// NthWeekdayOfMonth returns the nth (1..5, or -1 for last) occurrence of wd in y-m.
func NthWeekdayOfMonth(y int, m time.Month, wd time.Weekday, nth int) (Date, bool) {
	dim := DaysInMonth(y, m)
	if nth == -1 {
		last := Date{Year: y, Month: m, Day: dim}
		diff := (int(last.Weekday()) - int(wd) + 7) % 7
		return Date{Year: y, Month: m, Day: dim - diff}, true
	}
	if nth < 1 || nth > 5 {
		return Date{}, false
	}
	first := Date{Year: y, Month: m, Day: 1}
	diff := (int(wd) - int(first.Weekday()) + 7) % 7
	day := 1 + diff + (nth-1)*7
	if day > dim {
		return Date{}, false
	}
	return Date{Year: y, Month: m, Day: day}, true
}

func ISOWeekMonday(d Date) Date {
	wd := (int(d.Weekday()) + 6) % 7
	return d.AddDays(-wd)
}

// GregorianEaster computes Easter Sunday for year y using the Anonymous Gregorian computus.
func GregorianEaster(y int) Date {
	a := y % 19
	b := y / 100
	c := y % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := ((h + l - 7*m + 114) % 31) + 1
	return Date{Year: y, Month: time.Month(month), Day: day}
}

func (d Date) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

func (d *Date) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	parsed, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// MonthDay is a yearly recurring month and day, serialized as MM-DD.
type MonthDay struct {
	Month time.Month
	Day   int
}

func (md MonthDay) Valid() bool {
	return md.Month >= time.January && md.Month <= time.December && md.Day >= 1 && md.Day <= DaysInMonth(2024, md.Month)
}

func (md MonthDay) InYear(y int) Date {
	day := min(md.Day, DaysInMonth(y, md.Month))
	return Date{Year: y, Month: md.Month, Day: day}
}

func (md MonthDay) String() string {
	return fmt.Sprintf("%02d-%02d", int(md.Month), md.Day)
}

func (md MonthDay) Compare(o MonthDay) int {
	if md.Month != o.Month {
		return cmp.Compare(md.Month, o.Month)
	}
	return cmp.Compare(md.Day, o.Day)
}

func ParseMonthDay(s string) (MonthDay, error) {
	s = strings.TrimSpace(s)
	var m, d int
	if _, err := fmt.Sscanf(s, "%d-%d", &m, &d); err != nil || len(s) != 5 || s[2] != '-' {
		return MonthDay{}, fmt.Errorf("invalid month-day %q", s)
	}
	md := MonthDay{Month: time.Month(m), Day: d}
	if !md.Valid() {
		return MonthDay{}, fmt.Errorf("invalid month-day %q", s)
	}
	return md, nil
}

func (md MonthDay) MarshalJSON() ([]byte, error) {
	return json.Marshal(md.String())
}

func (md *MonthDay) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	parsed, err := ParseMonthDay(s)
	if err != nil {
		return err
	}
	*md = parsed
	return nil
}
