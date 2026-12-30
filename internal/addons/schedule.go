package addons

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"time"
	// The zone database is compiled into the binary, so a zone name loads on a host that has no zoneinfo files
	// (a minimal container, a static binary on a bare host). It adds about 400 KB to the binary (measured
	// 2026-12-30, linux/amd64: 413696 bytes). DESIGN §10.3 holds the decision.
	_ "time/tzdata"
)

// The values of the schedule setting of an add-on whose job may run daily (PLAN M6.8 item 10).
const (
	// ScheduleEveryHours runs the job a set number of hours after the end of the last run. It is the default.
	ScheduleEveryHours = "every-hours"
	// ScheduleDaily runs the job once a day at a time of day in a named time zone.
	ScheduleDaily = "daily"
)

// MaxEveryHours is the most hours ScheduleFromValues accepts for an every-hours schedule: the largest whole
// number of hours that fits a time.Duration (an int64 of nanoseconds), about 292 years. The setting's own
// schema caps it far lower; this bound only keeps the conversion to a Duration from overflowing for any value
// a stored row can hold, since a value above it is refused rather than wrapped to a negative interval.
const MaxEveryHours = int64(math.MaxInt64 / int64(time.Hour))

// DailyAt is a schedule of one run a day at a wall-clock time in a time zone. The zone is a name from the
// time zone database, so the run follows the zone's clock changes: it stays at the same local time through
// the change.
type DailyAt struct {
	// Minute is the time of day in minutes after local midnight, 0 (00:00) to 1439 (23:59).
	Minute int
	// Zone is the time zone the time of day is read in. It must not be nil.
	Zone *time.Location
}

// maxDaysAhead bounds the days Next looks over. A day with no valid local time at all does not occur in a real
// zone, so this is only a bound that keeps the loop finite.
const maxDaysAhead = 8

// Next returns the first run time strictly after after. It reads the time of day in d.Zone:
//   - a time of day that the zone skips (the clock jumps over it on a day its clock goes forward) runs once, at
//     the instant the clock jumps, which is the first moment the local clock is at or past that time of day;
//   - a clock that jumps over the end of a local date, so that no instant on that date reaches the time of day
//     (23:00 becomes 00:00 of the next date, the time of day 23:30), runs that date's run at the jump, on the
//     next date;
//   - a time of day that the clock shows twice (the clock goes back) runs once, at its first showing;
//   - so a clock change neither loses a day's run nor doubles it. The one exception is a date that the zone drops
//     from its calendar outright (every instant of it skipped): it has no run.
//
// The result is a whole minute. A zone with no usable day in the next maxDaysAhead days (never in the zone
// database) falls back to 24 hours after.
func (d DailyAt) Next(after time.Time) time.Time {
	y, m, day := after.In(d.Zone).Date()
	for i := 0; i < maxDaysAhead; i++ {
		// time.Date normalises a day past the end of the month, so this counts civil days.
		cy, cm, cd := time.Date(y, m, day+i, 12, 0, 0, 0, time.UTC).Date()
		if t, ok := d.onDate(cy, cm, cd); ok && t.After(after) {
			return t
		}
	}
	return after.Add(DefaultEvery)
}

// onDate returns the run time for the civil date y-m-day, in d.Zone, and whether there is one: the first instant
// on that date whose local clock is at or past the time of day. When the date has instants but none is at or
// past the time, because the clock jumps over the end of the date (23:00 becomes 00:00 of the next date, with
// a time of day of 23:30), the run for the date is the first instant after the jump, which is on a later date.
// When the whole date is dropped from the calendar (no instant at all) there is no run for it.
//
// It walks minute by minute from three hours before local midnight (enough to start before the date whatever
// the offset change) over 30 hours, because time.Date cannot be trusted for a time that is skipped or shown
// twice: its choice between the two offsets is not defined. A walk of at most 1800 steps, once per run, is cheap.
func (d DailyAt) onDate(y int, m time.Month, day int) (time.Time, bool) {
	start := time.Date(y, m, day, 0, 0, 0, 0, d.Zone).Add(-3 * time.Hour)
	var last time.Time // the last instant seen on the date
	for k := 0; k < 30*60; k++ {
		c := start.Add(time.Duration(k) * time.Minute)
		l := c.In(d.Zone)
		if ly, lm, ld := l.Date(); ly != y || lm != m || ld != day {
			continue
		}
		last = c
		if l.Hour()*60+l.Minute() >= d.Minute {
			return c, true
		}
	}
	if last.IsZero() {
		return time.Time{}, false
	}
	// No instant on the date reaches the time of day, so the clock jumped over the date's end. The minute after
	// the last instant on the date is the first one after the jump.
	jump := last.Add(time.Minute)
	if jy, jm, jd := jump.In(d.Zone).Date(); jy == y && jm == m && jd == day {
		return time.Time{}, false // not a jump out of the date: the walk ended inside it
	}
	return jump, true
}

// ParseTimeOfDay reads a time of day written HH:MM on the 24-hour clock, 00:00 to 23:59, with two digits each,
// and returns it as minutes after midnight. The error is a fixed sentence that holds no typed text.
func ParseTimeOfDay(raw string) (int, error) {
	bad := errors.New("must be a time of day written HH:MM, from 00:00 to 23:59")
	if len(raw) != 5 || raw[2] != ':' {
		return 0, bad
	}
	for _, i := range []int{0, 1, 3, 4} {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, bad
		}
	}
	h := int(raw[0]-'0')*10 + int(raw[1]-'0')
	mi := int(raw[3]-'0')*10 + int(raw[4]-'0')
	if h > 23 || mi > 59 {
		return 0, bad
	}
	return h*60 + mi, nil
}

// zoneNamePattern is the form of a time zone name: letters, digits and the characters _ + - and /.
var zoneNamePattern = regexp.MustCompile(`^[A-Za-z0-9_+/-]+$`)

// maxZoneLen is the longest time zone name taken.
const maxZoneLen = 64

// LoadZone loads the time zone called name (time.LoadLocation, with the embedded database as the fallback). An
// empty name and "Local" are refused: the first would mean UTC and the second the host's own zone, which a
// saved setting must not depend on. The error is a fixed sentence that holds no typed text.
func LoadZone(name string) (*time.Location, error) {
	bad := errors.New("must be the name of a time zone in the time zone database, such as UTC")
	if name == "" || name == "Local" || len(name) > maxZoneLen || !zoneNamePattern.MatchString(name) {
		return nil, bad
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, bad
	}
	return loc, nil
}

// validateTimeOfDay is the Setting.Validate of the daily time.
func validateTimeOfDay(raw string) error {
	_, err := ParseTimeOfDay(raw)
	return err
}

// validateZone is the Setting.Validate of the time zone.
func validateZone(raw string) error {
	_, err := LoadZone(raw)
	return err
}

// ScheduleFromValues reads the schedule out of the values of an add-on's settings. It reads both the checked
// map core passes to Addon.CheckValues (numbers are int64) and the stored settings core gives back
// (core.decodeAddonSettings: numbers are float64, and a row saved before the schedule settings existed, or no
// row at all, has none of the keys). A key that is missing takes its default: every-hours, 24 hours, 03:00 and
// UTC. It returns the interval for Job.Every and the daily schedule for Job.Daily, of which exactly one is
// meaningful. With the schedule setting "daily" it returns a DailyAt and a zero interval; otherwise it returns
// the number of hours and a nil DailyAt. A value that is present but of the wrong type, not a whole number of
// hours of 1 or more, above MaxEveryHours (it would overflow a time.Duration), or not a valid time or zone, is
// an error.
func ScheduleFromValues(values map[string]any) (every time.Duration, daily *DailyAt, err error) {
	mode := ScheduleEveryHours
	if v, present := values[SettingSchedule]; present {
		s, ok := v.(string)
		if !ok {
			return 0, nil, errors.New("schedule is not text")
		}
		mode = s
	}
	switch mode {
	case ScheduleDaily:
		at, zone := "03:00", "UTC"
		if v, present := values[SettingDailyTime]; present {
			at, _ = v.(string) // a non-string gives "", which ParseTimeOfDay refuses
		}
		if v, present := values[SettingTimeZone]; present {
			zone, _ = v.(string) // a non-string gives "", which LoadZone refuses
		}
		minute, err := ParseTimeOfDay(at)
		if err != nil {
			return 0, nil, fmt.Errorf("daily time: %w", err)
		}
		loc, err := LoadZone(zone)
		if err != nil {
			return 0, nil, fmt.Errorf("time zone: %w", err)
		}
		return 0, &DailyAt{Minute: minute, Zone: loc}, nil
	case ScheduleEveryHours:
		hours := int64(DefaultEvery / time.Hour)
		if v, present := values[SettingEveryHours]; present {
			switch n := v.(type) {
			case int64:
				hours = n
			case float64:
				if n != math.Trunc(n) || n < 1 || n > float64(MaxEveryHours) {
					return 0, nil, errors.New("run every (hours) must be a whole number of hours")
				}
				hours = int64(n)
			default:
				return 0, nil, errors.New("run every (hours) must be a whole number of hours")
			}
		}
		if hours < 1 {
			return 0, nil, errors.New("run every (hours) must be 1 or more")
		}
		if hours > MaxEveryHours {
			return 0, nil, errors.New("run every (hours) is too large")
		}
		return time.Duration(hours) * time.Hour, nil, nil
	}
	return 0, nil, errors.New("schedule must be every-hours or daily")
}
