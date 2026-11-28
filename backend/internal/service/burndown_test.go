package service

import (
	"testing"
	"time"
)

func d(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestValueAt(t *testing.T) {
	ev := []histEvent{{d("2026-01-02T10:00:00Z"), "a", "b"}, {d("2026-01-04T10:00:00Z"), "b", "c"}}
	cases := []struct {
		cutoff, want string
	}{
		{"2026-01-02T00:00:00Z", "a"}, // before first change: the original value
		{"2026-01-03T00:00:00Z", "b"},
		{"2026-01-05T00:00:00Z", "c"},
	}
	for _, c := range cases {
		if got := valueAt(ev, d(c.cutoff), "c"); got != c.want {
			t.Errorf("cutoff %s: got %q want %q", c.cutoff, got, c.want)
		}
	}
	if got := valueAt(nil, d("2026-01-01T00:00:00Z"), "cur"); got != "cur" {
		t.Errorf("no events should return current, got %q", got)
	}
}

func TestComputeBurndown(t *testing.T) {
	done := map[string]bool{"done": true}
	issues := []*burnIssue{
		// 5pts, finished on Jan 2.
		{curSprint: "S", curStatus: "done", curPoints: 5,
			statusEv: []histEvent{{d("2026-01-02T12:00:00Z"), "todo", "done"}}},
		// 3pts, never finished.
		{curSprint: "S", curStatus: "todo", curPoints: 3},
		// 8pts, removed from the sprint on Jan 2: counted at the start only.
		{curSprint: "", curStatus: "todo", curPoints: 8,
			sprintEv: []histEvent{{d("2026-01-02T08:00:00Z"), "S", ""}}},
		// In another sprint: ignored.
		{curSprint: "other", curStatus: "todo", curPoints: 13},
	}
	start, end := d("2026-01-01T00:00:00Z"), d("2026-01-03T00:00:00Z")
	today := d("2026-01-02T00:00:00Z")
	total, pts := computeBurndown("S", start, end, today, issues, done)
	if total != 16 {
		t.Fatalf("total: got %d want 16", total)
	}
	want := []burnPoint{
		{"2026-01-01", 16, 16}, // all three still open
		{"2026-01-02", 8, 3},   // 5 done, 8 removed
		{"2026-01-03", 0, -1},  // future day
	}
	if len(pts) != len(want) {
		t.Fatalf("points: %+v", pts)
	}
	for i := range want {
		if pts[i] != want[i] {
			t.Errorf("day %d: got %+v want %+v", i, pts[i], want[i])
		}
	}
}
