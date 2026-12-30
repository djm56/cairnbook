package addons

import (
	"errors"
	"fmt"
	"regexp"
	"time"
	// The zone database is compiled into the binary, so a zone name loads on a host that has no zoneinfo files
	// (a minimal container, a static binary on a bare host). It adds about 450 KB to the binary. DESIGN §10.3
	// holds the decision.
	_ "time/tzdata"
)

// The values of the schedule setting of an add-on whose job may run daily (PLAN M6.8 item 10).
const (
	// ScheduleEveryHours runs the job a set number of hours after the end of the last run. It is the default.
	ScheduleEveryHours = "every-hours"
	// ScheduleDaily runs the job once a day at a time of day in a named time zone.
	ScheduleDaily = "daily"
)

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
//   - a time of day that the clock shows twice (the clock goes back) runs once, at its first showing;
//   - so a clock change neither loses a day's run nor doubles it.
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

// onDate returns the first instant on the civil date y-m-day, in d.Zone, whose local clock is at or past the
// time of day, and whether there is one. It walks minute by minute from three hours before local midnight
// (enough to start before the date whatever the offset change) over 30 hours, because time.Date cannot be
// trusted for a time that is skipped or shown twice: its choice between the two offsets is not defined. A walk
// of at most 1800 steps, once per run, is cheap.
func (d DailyAt) onDate(y int, m time.Month, day int) (time.Time, bool) {
	start := time.Date(y, m, day, 0, 0, 0, 0, d.Zone).Add(-3 * time.Hour)
	for k := 0; k < 30*60; k++ {
		c := start.Add(time.Duration(k) * time.Minute)
		l := c.In(d.Zone)
		if ly, lm, ld := l.Date(); ly != y || lm != m || ld != day {
			continue
		}
		if l.Hour()*60+l.Minute() >= d.Minute {
			return c, true
		}
	}
	return time.Time{}, false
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

// ScheduleFromValues reads the schedule out of the checked values of an add-on's settings (the map core passes
// to Addon.CheckValues and stores): it returns the interval for Job.Every and the daily schedule for
// Job.Daily, of which exactly one is meaningful. With the schedule setting "daily" it returns a DailyAt and a
// zero interval; otherwise it returns the number of hours and a nil DailyAt. A setting that is missing or of
// the wrong type is an error.
func ScheduleFromValues(values map[string]any) (every time.Duration, daily *DailyAt, err error) {
	switch mode, _ := values[SettingSchedule].(string); mode {
	case ScheduleDaily:
		at, _ := values[SettingDailyTime].(string)
		zone, _ := values[SettingTimeZone].(string)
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
		hours, ok := values[SettingEveryHours].(int64)
		if !ok || hours < 1 {
			return 0, nil, errors.New("run every (hours) is missing")
		}
		return time.Duration(hours) * time.Hour, nil, nil
	}
	return 0, nil, errors.New("schedule is missing")
}
