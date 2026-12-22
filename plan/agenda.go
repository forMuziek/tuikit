package plan

import (
	"cmp"
	"slices"
	"strings"
)

const EarlyBonusXP = 5

type EntryStatus int

const (
	StatusPending EntryStatus = iota
	StatusDone
	StatusSkipped
	StatusEvent
	StatusProjected
)

type Entry struct {
	Item         Item
	DisplayDate  Date
	Scheduled    Date
	Completion   Completion
	Status       EntryStatus
	CarryOver    bool
	DeltaDays    int
	LeadDaysLeft int
	Age          int
	LastDone     Date
	DoneToday    int
}

type DayBucket struct {
	Date    Date
	Entries []Entry
}

type Window struct {
	Start       Date
	End         Date
	Today       Date
	Days        []DayBucket
	Earlier     []Entry
	Upcoming    []Entry
	Unscheduled []Entry
}

type Stats struct {
	TotalXP   int
	Level     int
	LevelXP   int
	LevelNeed int
	DoneToday int
	DoneWeek  int
	DoneMonth int
	TotalDone int
	Heatmap   []int // 28 days ending at today
}

type schedKey struct {
	itemID int64
	date   Date
}

func inDateRange(d, start, end Date) bool {
	return !d.IsZero() && !d.Before(start) && !d.After(end)
}

func BuildWindow(items []Item, completions []Completion, start, end, today Date) Window {
	w := Window{Start: start, End: end, Today: today}
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return w
	}
	nDays := end.DaysSince(start) + 1
	w.Days = make([]DayBucket, nDays)
	for i := 0; i < nDays; i++ {
		w.Days[i].Date = start.AddDays(i)
	}

	byItem := make(map[int64][]Completion)
	bySched := make(map[schedKey]Completion)
	latest := make(map[int64]Completion)
	for _, c := range completions {
		byItem[c.ItemID] = append(byItem[c.ItemID], c)
		if !c.ScheduledDate.IsZero() {
			k := schedKey{c.ItemID, c.ScheduledDate}
			if prev, ok := bySched[k]; !ok || c.ID > prev.ID {
				bySched[k] = c
			}
		}
		if prev, ok := latest[c.ItemID]; !ok || c.CompletedDate.After(prev.CompletedDate) || (c.CompletedDate.Equal(prev.CompletedDate) && c.ID > prev.ID) {
			latest[c.ItemID] = c
		}
	}

	addDay := func(d Date, e Entry) {
		idx := d.DaysSince(start)
		if idx >= 0 && idx < len(w.Days) {
			e.DisplayDate = d
			w.Days[idx].Entries = append(w.Days[idx].Entries, e)
		}
	}

	for _, it := range items {
		if it.Archived {
			continue
		}
		comps := byItem[it.ID]

		if it.Kind.IsEvent() {
			cur, first := start, true
			for i := 0; i < nDays+2; i++ {
				occ, ok := it.Rule.NextAfter(cur, first)
				first = false
				if !ok || occ.After(end) {
					break
				}
				age := 0
				if it.OriginYear > 0 && occ.Year >= it.OriginYear {
					age = occ.Year - it.OriginYear
				}
				addDay(occ, Entry{Item: it, Scheduled: occ, Status: StatusEvent, Age: age})
				cur = occ
			}
			if it.Rule.LeadDays > 0 && !start.After(today) {
				after := end
				if today.After(after) {
					after = today
				}
				if next, ok := it.Rule.NextAfter(after, false); ok {
					left := next.DaysSince(today)
					if left >= 0 && left <= it.Rule.LeadDays {
						age := 0
						if it.OriginYear > 0 && next.Year >= it.OriginYear {
							age = next.Year - it.OriginYear
						}
						w.Upcoming = append(w.Upcoming, Entry{
							Item:         it,
							DisplayDate:  next,
							Scheduled:    next,
							Status:       StatusEvent,
							LeadDaysLeft: left,
							Age:          age,
						})
					}
				}
			}
			continue
		}

		// Repeatable as-needed chore: always stays in Unscheduled and logs every completion on its date.
		if it.Rule.Freq == FreqAnytime {
			var lastDone Date
			doneToday := 0
			for _, c := range comps {
				if !c.Skipped {
					if lastDone.IsZero() || c.CompletedDate.After(lastDone) {
						lastDone = c.CompletedDate
					}
					if c.CompletedDate.Equal(today) {
						doneToday++
					}
				}
				if inDateRange(c.CompletedDate, start, end) {
					st := StatusDone
					if c.Skipped {
						st = StatusSkipped
					}
					addDay(c.CompletedDate, Entry{Item: it, Completion: c, Status: st})
				}
			}
			w.Unscheduled = append(w.Unscheduled, Entry{
				Item:      it,
				Status:    StatusPending,
				LastDone:  lastDone,
				DoneToday: doneToday,
			})
			continue
		}

		// Undated one-off chore.
		if it.Rule.Freq == FreqOnce && it.Rule.Anchor.IsZero() {
			if c, ok := latest[it.ID]; ok {
				st := StatusDone
				if c.Skipped {
					st = StatusSkipped
				}
				if inDateRange(c.CompletedDate, start, end) {
					addDay(c.CompletedDate, Entry{Item: it, Completion: c, Status: st})
				}
			} else {
				w.Unscheduled = append(w.Unscheduled, Entry{Item: it, Status: StatusPending})
			}
			continue
		}

		// Dated one-off chore or deadline.
		if it.Rule.Freq == FreqOnce {
			due := it.Rule.Anchor
			if c, ok := bySched[schedKey{it.ID, due}]; ok {
				st := StatusDone
				if c.Skipped {
					st = StatusSkipped
				}
				delta := c.CompletedDate.DaysSince(due)
				e := Entry{Item: it, Scheduled: due, Completion: c, Status: st, DeltaDays: delta}
				if inDateRange(due, start, end) {
					addDay(due, e)
				} else if inDateRange(c.CompletedDate, start, end) {
					addDay(c.CompletedDate, e)
				}
			} else {
				switch {
				case inDateRange(due, start, end):
					addDay(due, Entry{Item: it, Scheduled: due, Status: StatusPending})
				case due.Before(start) && !start.After(today):
					w.Earlier = append(w.Earlier, Entry{
						Item:        it,
						DisplayDate: due,
						Scheduled:   due,
						Status:      StatusPending,
						CarryOver:   true,
					})
				case due.After(end) && !start.After(today) && it.Rule.LeadDays > 0:
					left := due.DaysSince(today)
					if left >= 0 && left <= it.Rule.LeadDays {
						w.Upcoming = append(w.Upcoming, Entry{
							Item:         it,
							DisplayDate:  due,
							Scheduled:    due,
							Status:       StatusPending,
							LeadDaysLeft: left,
						})
					}
				}
			}
			continue
		}

		// Rolling (after-done) recurring chore.
		if it.Rule.Mode == AnchorAfterDone {
			for _, c := range comps {
				if inDateRange(c.CompletedDate, start, end) {
					st := StatusDone
					if c.Skipped {
						st = StatusSkipped
					}
					delta := 0
					if !c.ScheduledDate.IsZero() {
						delta = c.CompletedDate.DaysSince(c.ScheduledDate)
					}
					addDay(c.CompletedDate, Entry{
						Item:       it,
						Scheduled:  c.ScheduledDate,
						Completion: c,
						Status:     st,
						DeltaDays:  delta,
					})
				}
			}
			var curDue Date
			hasDue := true
			if last, ok := latest[it.ID]; ok {
				base := last.CompletedDate
				if last.Skipped && last.ScheduledDate.After(base) {
					base = last.ScheduledDate
				}
				curDue, hasDue = it.Rule.AdvanceAfterDone(base)
			} else {
				curDue = it.Rule.Anchor
				if curDue.IsZero() {
					curDue = today
				}
			}
			if !hasDue || curDue.IsZero() {
				continue
			}
			switch {
			case curDue.Before(start) && !start.After(today):
				w.Earlier = append(w.Earlier, Entry{
					Item:        it,
					DisplayDate: curDue,
					Scheduled:   curDue,
					Status:      StatusPending,
					CarryOver:   true,
				})
			case inDateRange(curDue, start, end):
				addDay(curDue, Entry{Item: it, Scheduled: curDue, Status: StatusPending})
			case curDue.After(end) && !start.After(today) && it.Rule.LeadDays > 0:
				left := curDue.DaysSince(today)
				if left >= 0 && left <= it.Rule.LeadDays {
					w.Upcoming = append(w.Upcoming, Entry{
						Item:         it,
						DisplayDate:  curDue,
						Scheduled:    curDue,
						Status:       StatusPending,
						LeadDaysLeft: left,
					})
				}
			}
			projBase := curDue
			if today.After(projBase) {
				projBase = today
			}
			for i := 0; i < 64; i++ {
				next, ok := it.Rule.AdvanceAfterDone(projBase)
				if !ok || next.After(end) {
					break
				}
				if next.After(curDue) && !next.Before(start) {
					addDay(next, Entry{Item: it, Scheduled: next, Status: StatusProjected})
				}
				projBase = next
			}
			continue
		}

		// Fixed recurring chore.
		hasPendingToToday := false
		seenOcc := make(map[Date]bool)
		cur, first := start, true
		for i := 0; i < nDays+2; i++ {
			occ, ok := it.Rule.NextAfter(cur, first)
			first = false
			if !ok || occ.After(end) {
				break
			}
			seenOcc[occ] = true
			if c, ok := bySched[schedKey{it.ID, occ}]; ok {
				st := StatusDone
				if c.Skipped {
					st = StatusSkipped
				}
				addDay(occ, Entry{
					Item:       it,
					Scheduled:  occ,
					Completion: c,
					Status:     st,
					DeltaDays:  c.CompletedDate.DaysSince(occ),
				})
			} else {
				addDay(occ, Entry{Item: it, Scheduled: occ, Status: StatusPending})
				if !occ.After(today) {
					hasPendingToToday = true
				}
			}
			cur = occ
		}

		// Show completions logged during this window whose scheduled date fell outside it
		// (late carry-overs completed now or early completions of future dates).
		for _, c := range comps {
			if inDateRange(c.CompletedDate, start, end) && !seenOcc[c.ScheduledDate] {
				st := StatusDone
				if c.Skipped {
					st = StatusSkipped
				}
				delta := 0
				if !c.ScheduledDate.IsZero() {
					delta = c.CompletedDate.DaysSince(c.ScheduledDate)
				}
				addDay(c.CompletedDate, Entry{
					Item:       it,
					Scheduled:  c.ScheduledDate,
					Completion: c,
					Status:     st,
					DeltaDays:  delta,
				})
			}
		}

		if !hasPendingToToday && !start.After(today) {
			if prev, ok := it.Rule.PrevBefore(start); ok {
				_, donePrev := bySched[schedKey{it.ID, prev}]
				coveredLater := false
				for _, c := range comps {
					if (!c.ScheduledDate.IsZero() && !c.ScheduledDate.Before(prev)) || (c.ScheduledDate.IsZero() && !c.CompletedDate.Before(prev)) {
						coveredLater = true
						break
					}
				}
				if !donePrev && !coveredLater {
					w.Earlier = append(w.Earlier, Entry{
						Item:        it,
						DisplayDate: prev,
						Scheduled:   prev,
						Status:      StatusPending,
						CarryOver:   true,
					})
				}
			}
		}

		if it.Rule.LeadDays > 0 && !start.After(today) {
			after := end
			if today.After(after) {
				after = today
			}
			if next, ok := it.Rule.NextAfter(after, false); ok {
				left := next.DaysSince(today)
				if left >= 0 && left <= it.Rule.LeadDays {
					if _, doneNext := bySched[schedKey{it.ID, next}]; !doneNext {
						w.Upcoming = append(w.Upcoming, Entry{
							Item:         it,
							DisplayDate:  next,
							Scheduled:    next,
							Status:       StatusPending,
							LeadDaysLeft: left,
						})
					}
				}
			}
		}
	}

	sortEntries(w.Earlier, true)
	sortEntries(w.Upcoming, true)
	sortEntries(w.Unscheduled, false)
	for i := range w.Days {
		sortEntries(w.Days[i].Entries, false)
	}
	return w
}

func statusRank(s EntryStatus) int {
	switch s {
	case StatusEvent:
		return 0
	case StatusPending:
		return 1
	case StatusProjected:
		return 2
	case StatusDone:
		return 3
	case StatusSkipped:
		return 4
	}
	return 5
}

func sortEntries(es []Entry, byDate bool) {
	slices.SortFunc(es, func(a, b Entry) int {
		if byDate {
			if c := a.DisplayDate.Compare(b.DisplayDate); c != 0 {
				return c
			}
		}
		if c := cmp.Compare(statusRank(a.Status), statusRank(b.Status)); c != 0 {
			return c
		}
		if a.Status == StatusPending && a.Item.Rule.Deadline != b.Item.Rule.Deadline {
			if a.Item.Rule.Deadline {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(a.Item.Title), strings.ToLower(b.Item.Title)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Item.ID, b.Item.ID); c != 0 {
			return c
		}
		return cmp.Compare(a.Completion.ID, b.Completion.ID)
	})
}

func LevelForXP(xp int) (level, into, need int) {
	if xp < 0 {
		xp = 0
	}
	lv := 1
	rem := xp
	for {
		need = 50 + lv*50
		if rem < need {
			return lv, rem, need
		}
		rem -= need
		lv++
	}
}

func ComputeStats(completions []Completion, today Date) Stats {
	var s Stats
	s.Heatmap = make([]int, 28)
	for _, c := range completions {
		if c.Skipped {
			continue
		}
		s.TotalXP += c.XP
		s.TotalDone++
		days := today.DaysSince(c.CompletedDate)
		if days == 0 {
			s.DoneToday++
		}
		if days >= 0 && days < 7 {
			s.DoneWeek++
		}
		if days >= 0 && days < 30 {
			s.DoneMonth++
		}
		if days >= 0 && days < 28 {
			s.Heatmap[27-days]++
		}
	}
	s.Level, s.LevelXP, s.LevelNeed = LevelForXP(s.TotalXP)
	return s
}
