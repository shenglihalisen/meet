package group

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DailySchedule is a repeating meeting window.  Times are local wall-clock
// times in "HH:MM", so a host writes "09:00" and sees "09:00" again in the
// room list.  An end at or before the start means the window runs past
// midnight.
type DailySchedule struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

func dailyMinutes(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	return h*60 + m, nil
}

// Valid checks both ends of the window.  A window is rejected when it
// would run for a whole day or more, which would make "before the meeting"
// meaningless.
func (d *DailySchedule) Valid() bool {
	if d == nil {
		return false
	}
	start, err := dailyMinutes(d.Start)
	if err != nil {
		return false
	}
	end, err := dailyMinutes(d.End)
	if err != nil {
		return false
	}
	if end <= start {
		end += 24 * 60
	}
	return end-start < 24*60
}

// meetingWindow returns the window containing now, or the next one.  The
// second result is true when now is inside the window.
//
// before < 0: the meeting has not started yet;
// before > 0: today's meeting has ended;
// before == 0: it is on now.
func meetingWindow(d *Description, now time.Time) (start, end time.Time, before int, ok bool) {
	if !d.DailySchedule.Valid() {
		return time.Time{}, time.Time{}, 0, false
	}
	offset := 0
	if d.DailyTZ != nil {
		offset = *d.DailyTZ
	}
	zone := time.FixedZone("room", offset*60)
	now = now.In(zone)
	startMin, _ := dailyMinutes(d.DailySchedule.Start)
	endMin, _ := dailyMinutes(d.DailySchedule.End)
	if endMin <= startMin {
		endMin += 24 * 60
	}

	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayStart := midnight.Add(time.Duration(startMin) * time.Minute)
	todayEnd := midnight.Add(time.Duration(endMin) * time.Minute)

	// An overnight window that began yesterday is still live in the early
	// hours of today: 22:00-02:00 covers 01:30, and its "next" window is
	// tonight, not this morning.
	if endMin > 24*60 {
		earlyEnd := midnight.Add(time.Duration(endMin-24*60) * time.Minute)
		if now.Before(earlyEnd) {
			return todayStart.AddDate(0, 0, -1),
				todayEnd.AddDate(0, 0, -1), 0, true
		}
	}

	switch {
	case now.Before(todayStart):
		return todayStart, todayEnd, -1, false
	case now.Before(todayEnd):
		return todayStart, todayEnd, 0, true
	default:
		next := midnight.AddDate(0, 0, 1)
		return next.Add(time.Duration(startMin) * time.Minute),
			next.Add(time.Duration(endMin) * time.Minute), 1, false
	}
}

// dailyRefusal returns the message a guest gets outside the window.  Ops
// never get here: they may enter before the meeting and after it.
func dailyRefusal(d *Description, now time.Time) error {
	if !d.DailySchedule.Valid() {
		return nil
	}
	_, _, before, ok := meetingWindow(d, now)
	if ok {
		return nil
	}
	if before < 0 {
		return UserError("this meeting has not started yet")
	}
	return UserError("today's meeting has ended")
}
