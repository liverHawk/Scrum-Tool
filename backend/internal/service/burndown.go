package service

import (
	"sort"
	"strconv"
	"time"
)

// histEvent is one change of a tracked field, ordered by time.
type histEvent struct {
	at         time.Time
	oldV, newV string
}

// valueAt returns the field value at cutoff by replaying events (sorted ascending).
// With no events before cutoff it falls back to the first event's old value (the
// value before any recorded change), or to current when the field never changed.
func valueAt(events []histEvent, cutoff time.Time, current string) string {
	if len(events) == 0 {
		return current
	}
	val := events[0].oldV
	for _, e := range events {
		if !e.at.Before(cutoff) {
			break
		}
		val = e.newV
	}
	return val
}

func sortEvents(ev []histEvent) {
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].at.Before(ev[j].at) })
}

// burnIssue carries the history needed to reconstruct an issue's state on any day.
type burnIssue struct {
	curSprint, curStatus string
	curPoints            int
	sprintEv, statusEv   []histEvent
	pointsEv             []histEvent
}

func (b *burnIssue) stateAt(cutoff time.Time, sprintID string, done map[string]bool) (inSprint, isDone bool, points int) {
	if valueAt(b.sprintEv, cutoff, b.curSprint) != sprintID {
		return false, false, 0
	}
	pv := valueAt(b.pointsEv, cutoff, strconv.Itoa(b.curPoints))
	points, _ = strconv.Atoi(pv)
	return true, done[valueAt(b.statusEv, cutoff, b.curStatus)], points
}

type burnPoint struct {
	date   string
	ideal  float64
	actual float64 // -1 when the day is after today (no data yet)
}

// computeBurndown builds the ideal/actual remaining-points series for each calendar day
// of [start, end]. Days after today get actual = -1.
func computeBurndown(sprintID string, start, end, today time.Time, issues []*burnIssue, done map[string]bool) (total int, pts []burnPoint) {
	if end.Before(start) {
		return 0, nil
	}
	dayEnd := func(d time.Time) time.Time { return d.AddDate(0, 0, 1) } // exclusive cutoff
	for _, is := range issues {
		if in, _, p := is.stateAt(dayEnd(start), sprintID, done); in {
			total += p
		}
	}
	n := int(end.Sub(start).Hours()/24) + 1
	for i := 0; i < n; i++ {
		d := start.AddDate(0, 0, i)
		ideal := float64(total)
		if n > 1 {
			ideal = float64(total) * (1 - float64(i)/float64(n-1))
		}
		p := burnPoint{date: d.Format(dateLayout), ideal: ideal, actual: -1}
		if !d.After(today) {
			rem := 0
			for _, is := range issues {
				if in, dn, pt := is.stateAt(dayEnd(d), sprintID, done); in && !dn {
					rem += pt
				}
			}
			p.actual = float64(rem)
		}
		pts = append(pts, p)
	}
	return total, pts
}
