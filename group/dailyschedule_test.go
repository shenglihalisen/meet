package group

import (
	"testing"
	"time"
)

func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 7, hour, minute, 0, 0, time.UTC)
}

func TestDailyWindow(t *testing.T) {
	d := &Description{DailySchedule: &DailySchedule{Start: "09:00", End: "10:30"}}

	cases := []struct {
		now    time.Time
		open   bool
		before int
		start  string
	}{
		{at(8, 59), false, -1, "2026-12-07T09:00:00Z"},
		{at(9, 0), true, 0, "2026-12-07T09:00:00Z"},
		{at(10, 29), true, 0, "2026-12-07T09:00:00Z"},
		// The end is exclusive: the meeting is over at 10:30, and the next
		// one is tomorrow, not still today.
		{at(10, 30), false, 1, "2026-12-08T09:00:00Z"},
		{at(23, 0), false, 1, "2026-12-08T09:00:00Z"},
	}
	for _, c := range cases {
		start, end, before, open := meetingWindow(d, c.now)
		if open != c.open || before != c.before {
			t.Errorf("at %v: open=%v before=%d, want %v/%d",
				c.now, open, before, c.open, c.before)
		}
		if got := start.Format(time.RFC3339); got != c.start {
			t.Errorf("at %v: start %s, want %s", c.now, got, c.start)
		}
		if !end.After(start) {
			t.Errorf("at %v: end %v is not after start %v", c.now, end, start)
		}
	}
}

func TestDailyWindowOverMidnight(t *testing.T) {
	d := &Description{DailySchedule: &DailySchedule{Start: "22:00", End: "02:00"}}

	_, _, before, open := meetingWindow(d, at(23, 30))
	if !open || before != 0 {
		t.Errorf("23:30 should be inside the overnight window")
	}
	_, _, before, open = meetingWindow(d, at(1, 30))
	if !open || before != 0 {
		t.Errorf("01:30 should still be inside yesterday's window")
	}
	start, _, before, open := meetingWindow(d, at(3, 0))
	if open || before != -1 || start.Format(time.RFC3339) != "2026-12-07T22:00:00Z" {
		t.Errorf("03:00 should point at tonight's window, got %v %d %v",
			start, before, open)
	}
	start, _, before, _ = meetingWindow(d, at(20, 0))
	if before != -1 || start.Format(time.RFC3339) != "2026-12-07T22:00:00Z" {
		t.Errorf("20:00 should point at tonight's window, got %v %d", start, before)
	}
}

func TestDailyScheduleValidation(t *testing.T) {
	good := []DailySchedule{
		{"09:00", "10:00"},
		{"00:00", "23:59"},
		{"22:00", "02:00"},
		{"09:00", "09:01"},
	}
	for _, s := range good {
		if !s.Valid() {
			t.Errorf("%+v should be valid", s)
		}
	}
	bad := []DailySchedule{
		{"", "10:00"},
		{"9:00", "10:00"},
		{"25:00", "10:00"},
		{"09:60", "10:00"},
		{"09:00", ""},
		{"09:00", "09:00"}, // a whole day
	}
	for _, s := range bad {
		if s.Valid() {
			t.Errorf("%+v should be invalid", s)
		}
	}
}

func TestNoScheduleMeansAlwaysOpen(t *testing.T) {
	_, _, before, open := meetingWindow(&Description{}, at(3, 0))
	if open || before != 0 {
		t.Errorf("a room without a schedule must not be gated")
	}
	if err := dailyRefusal(&Description{}, at(3, 0)); err != nil {
		t.Errorf("a room without a schedule refused a guest: %v", err)
	}
}

func TestDailyScheduleUsesHostTimezone(t *testing.T) {
	offset := 8 * 60
	d := &Description{
		DailySchedule: &DailySchedule{Start: "09:00", End: "10:00"},
		DailyTZ:       &offset,
	}
	// 09:00 in UTC+8 is 01:00 UTC.  A server running in UTC must still open
	// the room at the host's nine in the morning.
	start, _, _, open := meetingWindow(d,
		time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC))
	if !open {
		t.Errorf("01:00 UTC should be 09:00 in UTC+8")
	}
	if got := start.Format(time.RFC3339); got != "2026-12-07T09:00:00+08:00" {
		t.Errorf("start = %s, want the host's local nine", got)
	}
	_, _, _, open = meetingWindow(d,
		time.Date(2026, 12, 7, 0, 59, 0, 0, time.UTC))
	if open {
		t.Errorf("01:00 UTC is the earliest opening instant")
	}
}
