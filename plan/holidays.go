package plan

import (
	"strings"
	"time"
)

func LatviaHolidays() []Item {
	fixed := func(title string, m time.Month, d int) Item {
		return Item{
			Title:    title,
			Kind:     KindHoliday,
			Category: "Holiday",
			Rule: Rule{
				Freq:     FreqYearly,
				Interval: 1,
				Month:    m,
				Day:      d,
				LeadDays: 7,
			},
		}
	}
	easter := func(title string, off int) Item {
		return Item{
			Title:    title,
			Kind:     KindHoliday,
			Category: "Holiday",
			Rule: Rule{
				Freq:     FreqEaster,
				Offset:   off,
				LeadDays: 7,
			},
		}
	}
	return []Item{
		fixed("New Year's Day", time.January, 1),
		easter("Good Friday", -2),
		easter("Easter Sunday", 0),
		easter("Easter Monday", 1),
		fixed("Labour Day", time.May, 1),
		fixed("Restoration of Independence Day", time.May, 4),
		{
			Title:    "Mother's Day",
			Kind:     KindHoliday,
			Category: "Holiday",
			Rule: Rule{
				Freq:     FreqYearly,
				Interval: 1,
				Month:    time.May,
				Nth:      2,
				Weekday:  time.Sunday,
				LeadDays: 7,
			},
		},
		fixed("Līgo Day", time.June, 23),
		fixed("Jāņi (Midsummer)", time.June, 24),
		fixed("Independence Day (Latvia)", time.November, 18),
		fixed("Christmas Eve", time.December, 24),
		fixed("Christmas Day", time.December, 25),
		fixed("Second Day of Christmas", time.December, 26),
		fixed("New Year's Eve", time.December, 31),
	}
}

// SeedHolidays adds any holidays not already present by case-insensitive title.
func (s *Store) SeedHolidays(holidays []Item) (int, error) {
	existing, err := s.Items()
	if err != nil {
		return 0, err
	}
	have := make(map[string]bool)
	for _, it := range existing {
		if it.Kind == KindHoliday {
			have[strings.ToLower(it.Title)] = true
		}
	}
	added := 0
	for _, h := range holidays {
		if have[strings.ToLower(h.Title)] {
			continue
		}
		if _, err := s.SaveItem(h); err != nil {
			return added, err
		}
		have[strings.ToLower(h.Title)] = true
		added++
	}
	return added, nil
}

// EnsureDefaultHolidays seeds LatviaHolidays once on a fresh database so user
// deletions stay respected on later starts.
func (s *Store) EnsureDefaultHolidays() error {
	v, err := s.Setting("holidays_seeded")
	if err != nil || v == "1" {
		return err
	}
	if _, err := s.SeedHolidays(LatviaHolidays()); err != nil {
		return err
	}
	return s.SetSetting("holidays_seeded", "1")
}
