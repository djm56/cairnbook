package addons

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"time"
)

// The daily schedule (PLAN M6.8 item 10): the next-run computation, the time of day and zone checks, and the
// schedule read out of the settings. No test names a region or city zone: a zone with daylight saving is built
// here from a hand-made time zone file, and the others are UTC and the fixed Etc/GMT zones.

// dstZone builds a location with daylight saving from an inline TZif (version 1) file, so the clock-change
// tests need no zone database and no city name. It is five hours behind UTC in winter (standard time, offset
// -5h) and four hours behind in summer. In 2030 the clock goes forward at 07:00 UTC on 10 March (02:00 becomes
// 03:00 local, so 02:00 to 02:59 never shows) and back at 06:00 UTC on 3 November (02:00 becomes 01:00 local,
// so 01:00 to 01:59 shows twice). Outside 2030 the file has no transition, so only 2030 is a valid test year.
func dstZone(t *testing.T) *time.Location {
	t.Helper()
	forward := time.Date(2030, time.March, 10, 7, 0, 0, 0, time.UTC).Unix()
	back := time.Date(2030, time.November, 3, 6, 0, 0, 0, time.UTC).Unix()
	var b bytes.Buffer
	w := func(v any) {
		if err := binary.Write(&b, binary.BigEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	abbrev := []byte("TSTS\x00TSTD\x00")
	b.WriteString("TZif")
	b.WriteByte(0)                                                   // version 1: 32-bit times, no footer rule
	b.Write(make([]byte, 15))                                        // reserved
	for _, n := range []uint32{0, 0, 0, 2, 2, uint32(len(abbrev))} { // isut, isstd, leap, times, types, chars
		w(n)
	}
	w(int32(forward))
	w(int32(back))
	b.Write([]byte{1, 0}) // after the first transition: type 1 (summer); after the second: type 0 (winter)
	w(int32(-5 * 3600))
	b.Write([]byte{0, 0}) // type 0: standard, abbreviation at 0
	w(int32(-4 * 3600))
	b.Write([]byte{1, 5}) // type 1: daylight saving, abbreviation at 5
	b.Write(abbrev)
	loc, err := time.LoadLocationFromTZData("TestDST", b.Bytes())
	if err != nil {
		t.Fatalf("the test zone does not load: %v", err)
	}
	// Self-check: the offsets the tests rely on.
	if _, off := time.Date(2030, time.January, 15, 12, 0, 0, 0, time.UTC).In(loc).Zone(); off != -5*3600 {
		t.Fatalf("winter offset = %d", off)
	}
	if _, off := time.Date(2030, time.July, 15, 12, 0, 0, 0, time.UTC).In(loc).Zone(); off != -4*3600 {
		t.Fatalf("summer offset = %d", off)
	}
	return loc
}

// midnightZone builds a location from an inline TZif (version 1) file whose only clock change goes forward over
// the end of a local day: it is at UTC+0 until 23:00 UTC on 1 June 2030, when the clock jumps one hour, from
// 23:00 on 1 June to 00:00 on 2 June (UTC+1 after). So 23:00 to 23:59 on 1 June never shows, and no instant on
// 1 June is at or past 23:30. Outside the jump it has no transition, so only that week of 2030 is a valid test.
func midnightZone(t *testing.T) *time.Location {
	t.Helper()
	jump := time.Date(2030, time.June, 1, 23, 0, 0, 0, time.UTC).Unix()
	var b bytes.Buffer
	w := func(v any) {
		if err := binary.Write(&b, binary.BigEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	abbrev := []byte("TMS\x00TMD\x00")
	b.WriteString("TZif")
	b.WriteByte(0)
	b.Write(make([]byte, 15))
	for _, n := range []uint32{0, 0, 0, 1, 2, uint32(len(abbrev))} { // isut, isstd, leap, times, types, chars
		w(n)
	}
	w(int32(jump))
	b.Write([]byte{1}) // after the jump: type 1
	w(int32(0))
	b.Write([]byte{0, 0}) // type 0: UTC+0, abbreviation at 0
	w(int32(3600))
	b.Write([]byte{0, 4}) // type 1: UTC+1, abbreviation at 4
	b.Write(abbrev)
	loc, err := time.LoadLocationFromTZData("TestMidnight", b.Bytes())
	if err != nil {
		t.Fatalf("the test zone does not load: %v", err)
	}
	// Self-check: the jump goes from 23:00 on 1 June to 00:00 on 2 June.
	if got := time.Date(2030, time.June, 1, 23, 0, 0, 0, time.UTC).In(loc); got.Day() != 2 || got.Hour() != 0 {
		t.Fatalf("the jump is not over midnight: %s", got)
	}
	return loc
}

// utc builds a UTC time.
func utc(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC)
}

// TestDailyNextInUTC: the next run is the first time of day strictly after the given time, and a run that has
// just been made is not made again the same day.
func TestDailyNextInUTC(t *testing.T) {
	d := DailyAt{Minute: 3 * 60, Zone: time.UTC}
	cases := []struct{ after, want time.Time }{
		{utc(2030, 1, 1, 2, 0), utc(2030, 1, 1, 3, 0)},
		{utc(2030, 1, 1, 3, 0), utc(2030, 1, 2, 3, 0)}, // exactly at the time: the next day
		{utc(2030, 1, 1, 3, 30), utc(2030, 1, 2, 3, 0)},
		{utc(2030, 1, 31, 4, 0), utc(2030, 2, 1, 3, 0)},    // across a month end
		{utc(2030, 12, 31, 23, 59), utc(2031, 1, 1, 3, 0)}, // across a year end
		{utc(2032, 2, 28, 12, 0), utc(2032, 2, 29, 3, 0)},  // a leap day
	}
	for _, c := range cases {
		if got := d.Next(c.after); !got.Equal(c.want) {
			t.Errorf("Next(%s) = %s, want %s", c.after, got, c.want)
		}
	}
}

// TestDailyNextInAFixedZone: the time of day is read in the zone, not in UTC. Etc/GMT-5 is five hours ahead of
// UTC (the sign of an Etc/GMT zone is reversed), so 03:00 there is 22:00 UTC the day before.
func TestDailyNextInAFixedZone(t *testing.T) {
	zone, err := LoadZone("Etc/GMT-5")
	if err != nil {
		t.Fatal(err)
	}
	d := DailyAt{Minute: 3 * 60, Zone: zone}
	if got, want := d.Next(utc(2030, 1, 1, 12, 0)), utc(2030, 1, 1, 22, 0); !got.Equal(want) {
		t.Errorf("Next = %s, want %s", got, want)
	}
	if got, want := d.Next(utc(2030, 1, 1, 22, 0)), utc(2030, 1, 2, 22, 0); !got.Equal(want) {
		t.Errorf("Next = %s, want %s", got, want)
	}
}

// TestDailyNextThroughAClockGoingForward: a time of day the clock skips runs once, when the clock jumps; a time
// of day after the jump runs at its local time, one hour earlier in UTC than the day before.
func TestDailyNextThroughAClockGoingForward(t *testing.T) {
	zone := dstZone(t)
	skipped := DailyAt{Minute: 2*60 + 30, Zone: zone} // 02:30, which does not exist on 10 March
	jump := utc(2030, 3, 10, 7, 0)
	// 02:30 local on 9 March is 07:30 UTC.
	if got, want := skipped.Next(utc(2030, 3, 9, 7, 30)), jump; !got.Equal(want) {
		t.Errorf("the skipped time: Next = %s, want the jump at %s", got, want)
	}
	// Once the run at the jump has been made, the next one is the following day at 02:30 local (06:30 UTC).
	if got, want := skipped.Next(jump), utc(2030, 3, 11, 6, 30); !got.Equal(want) {
		t.Errorf("after the jump: Next = %s, want %s", got, want)
	}
	// A time after the jump keeps its local time.
	later := DailyAt{Minute: 4 * 60, Zone: zone}
	if got, want := later.Next(utc(2030, 3, 9, 9, 0)), utc(2030, 3, 10, 8, 0); !got.Equal(want) {
		t.Errorf("a time after the jump: Next = %s, want %s", got, want)
	}
}

// TestDailyNextThroughAClockGoingBack: a time of day the clock shows twice runs once, at its first showing, and
// not again at the second.
func TestDailyNextThroughAClockGoingBack(t *testing.T) {
	zone := dstZone(t)
	twice := DailyAt{Minute: 1*60 + 30, Zone: zone} // 01:30, shown twice on 3 November
	first, second := utc(2030, 11, 3, 5, 30), utc(2030, 11, 3, 6, 30)
	// 01:30 local on 2 November is 05:30 UTC.
	if got := twice.Next(utc(2030, 11, 2, 5, 30)); !got.Equal(first) {
		t.Errorf("Next = %s, want the first showing, %s", got, first)
	}
	// A run made at the first showing, even one that ends after the second showing, is followed by the next day.
	nextDay := utc(2030, 11, 4, 6, 30) // 01:30 local on 4 November, in standard time
	for _, after := range []time.Time{first, utc(2030, 11, 3, 5, 45), second, utc(2030, 11, 3, 12, 0)} {
		if got := twice.Next(after); !got.Equal(nextDay) {
			t.Errorf("Next(%s) = %s, want %s: the second showing must not run again", after, got, nextDay)
		}
	}
	// A time after the repeated hour is read in standard time: 02:30 local is 07:30 UTC.
	after := DailyAt{Minute: 2*60 + 30, Zone: zone}
	if got, want := after.Next(utc(2030, 11, 2, 6, 30)), utc(2030, 11, 3, 7, 30); !got.Equal(want) {
		t.Errorf("Next = %s, want %s", got, want)
	}
}

// TestDailyNextThroughAJumpOverMidnight: when the clock jumps over the end of a local date, so that no instant
// on the date is at or past the time of day, the run for that date is the first instant after the jump (on the
// next date), and the dates around it keep their own runs.
func TestDailyNextThroughAJumpOverMidnight(t *testing.T) {
	zone := midnightZone(t)
	d := DailyAt{Minute: 23*60 + 30, Zone: zone} // 23:30, skipped on 1 June
	jump := utc(2030, 6, 1, 23, 0)
	want := []time.Time{
		utc(2030, 5, 31, 23, 30), // 31 May: 23:30 at UTC+0
		jump,                     // 1 June: 23:30 does not show, so the jump
		utc(2030, 6, 2, 22, 30),  // 2 June: 23:30 at UTC+1
		utc(2030, 6, 3, 22, 30),
	}
	cur := utc(2030, 5, 31, 12, 0)
	for i, w := range want {
		got := d.Next(cur)
		if !got.Equal(w) {
			t.Fatalf("run %d: Next(%s) = %s, want %s", i, cur, got, w)
		}
		cur = got
	}
	// From just before the jump, the run is the jump itself; a time of day that is shown stays where it is.
	if got := d.Next(utc(2030, 6, 1, 22, 59)); !got.Equal(jump) {
		t.Errorf("Next just before the jump = %s, want %s", got, jump)
	}
	shown := DailyAt{Minute: 22*60 + 30, Zone: zone} // 22:30, shown on 1 June at UTC+0
	if got, want := shown.Next(utc(2030, 6, 1, 12, 0)), utc(2030, 6, 1, 22, 30); !got.Equal(want) {
		t.Errorf("a time before the jump: Next = %s, want %s", got, want)
	}
}

// TestDailyRunsOncePerLocalDayAllYear: walking the schedule through the whole of 2030, in a zone with both clock
// changes, gives exactly one run on every local date, in order, whatever the time of day (including the skipped
// and the repeated ones). This is the property "a clock change neither loses nor doubles a run".
func TestDailyRunsOncePerLocalDayAllYear(t *testing.T) {
	zone := dstZone(t)
	for _, minute := range []int{0, 59, 1*60 + 30, 2 * 60, 2*60 + 30, 3 * 60, 12 * 60, 23*60 + 59} {
		d := DailyAt{Minute: minute, Zone: zone}
		cur := time.Date(2030, time.January, 1, 0, 0, 0, 0, zone).Add(-time.Second)
		prevDay := time.Date(2029, time.December, 31, 12, 0, 0, 0, time.UTC)
		for i := 0; i < 365; i++ {
			next := d.Next(cur)
			if !next.After(cur) {
				t.Fatalf("minute %d: Next(%s) = %s is not after", minute, cur, next)
			}
			y, m, day := next.In(zone).Date()
			got := time.Date(y, m, day, 12, 0, 0, 0, time.UTC)
			if want := prevDay.AddDate(0, 0, 1); !got.Equal(want) {
				t.Fatalf("minute %d: run %d is on %s, want %s (a day lost or doubled)", minute, i, got.Format("2006-01-02"), want.Format("2006-01-02"))
			}
			prevDay, cur = got, next
		}
	}
}

// TestJobNext: a job with no daily schedule is due one interval after, as before; a daily job is due at the next
// time of day.
func TestJobNext(t *testing.T) {
	from := utc(2030, 1, 1, 10, 0)
	if got, want := (Job{}).Next(from), from.Add(24*time.Hour); !got.Equal(want) {
		t.Errorf("a default job: Next = %s, want %s", got, want)
	}
	if got, want := (Job{Every: 90 * time.Minute}).Next(from), from.Add(90*time.Minute); !got.Equal(want) {
		t.Errorf("an interval job: Next = %s, want %s", got, want)
	}
	j := Job{Daily: &DailyAt{Minute: 3 * 60, Zone: time.UTC}}
	if got, want := j.Next(from), utc(2030, 1, 2, 3, 0); !got.Equal(want) {
		t.Errorf("a daily job: Next = %s, want %s", got, want)
	}
}

// TestDailyJobIsValidated: Register refuses a daily job with no zone or a time of day out of range.
func TestDailyJobIsValidated(t *testing.T) {
	base := Addon{Key: "x-addon", Name: "X", Description: "d"}
	for name, daily := range map[string]*DailyAt{
		"no zone": {Minute: 60}, "negative": {Minute: -1, Zone: time.UTC}, "past the day": {Minute: 1440, Zone: time.UTC},
	} {
		a := base
		a.Job = &Job{Daily: daily}
		if err := NewRegistry().Register(a); err == nil {
			t.Errorf("%s: a daily job that cannot run was registered", name)
		}
	}
	a := base
	a.Job = &Job{Daily: &DailyAt{Minute: 1439, Zone: time.UTC}}
	if err := NewRegistry().Register(a); err != nil {
		t.Errorf("a good daily job was refused: %v", err)
	}
}

// TestParseTimeOfDay: HH:MM from 00:00 to 23:59, two digits each, and nothing else.
func TestParseTimeOfDay(t *testing.T) {
	for raw, want := range map[string]int{"00:00": 0, "03:00": 180, "09:05": 545, "12:30": 750, "23:59": 1439} {
		if got, err := ParseTimeOfDay(raw); err != nil || got != want {
			t.Errorf("ParseTimeOfDay(%q) = %d, %v, want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "24:00", "23:60", "3:00", "03:0", "0300", "03.00", "03:00:00", " 03:00", "03:00 ", "ab:cd", "-1:00", "+3:00", "03:+1"} {
		if _, err := ParseTimeOfDay(raw); err == nil {
			t.Errorf("ParseTimeOfDay(%q) was accepted", raw)
		}
	}
}

// TestLoadZone: UTC and the fixed Etc/GMT zones load, with or without a zoneinfo directory on the host (the
// tzdata import is the fallback). An empty name, "Local", a path, a name with odd characters, a space, an
// over-long name and a name that is not in the database are refused, and no message repeats the name.
func TestLoadZone(t *testing.T) {
	for _, name := range []string{"UTC", "Etc/GMT", "Etc/GMT+5", "Etc/GMT-14", "Etc/UTC"} {
		if _, err := LoadZone(name); err != nil {
			t.Errorf("LoadZone(%q) = %v, want ok", name, err)
		}
	}
	long := make([]byte, maxZoneLen+1)
	for i := range long {
		long[i] = 'a'
	}
	for _, name := range []string{
		"", "Local", "local", "../etc/passwd", "/etc/localtime", "UTC ", " UTC", "UTC\n", "Etc/GMT+99", "Not/AZone",
		"Etc\\GMT", "Etc/GMT;x", string(long), "U\x00TC",
	} {
		_, err := LoadZone(name)
		if err == nil {
			t.Errorf("LoadZone(%q) was accepted", name)
			continue
		}
		if _, fixed := LoadZone(""); err.Error() != fixed.Error() {
			t.Errorf("LoadZone(%q) message is not the one fixed sentence: %v", name, err)
		}
	}
}

// TestScheduleFromValues: the default is every 24 hours; the daily choice builds a DailyAt; a daily choice with a
// bad time or zone, an unknown mode and a value of the wrong type are errors. Missing keys are defaults and are
// tested in TestScheduleFromValuesReadsStoredSettings.
func TestScheduleFromValues(t *testing.T) {
	every, daily, err := ScheduleFromValues(map[string]any{SettingSchedule: ScheduleEveryHours, SettingEveryHours: int64(24)})
	if err != nil || daily != nil || every != 24*time.Hour {
		t.Errorf("every 24 hours = %v, %v, %v", every, daily, err)
	}
	every, daily, err = ScheduleFromValues(map[string]any{
		SettingSchedule: ScheduleDaily, SettingEveryHours: int64(24), SettingDailyTime: "04:15", SettingTimeZone: "Etc/GMT+3",
	})
	if err != nil || every != 0 || daily == nil || daily.Minute != 255 || daily.Zone.String() != "Etc/GMT+3" {
		t.Errorf("daily = %v, %+v, %v", every, daily, err)
	}
	for name, v := range map[string]map[string]any{
		"an unknown mode":      {SettingSchedule: "weekly"},
		"a schedule not text":  {SettingSchedule: 5.0},
		"zero hours":           {SettingSchedule: ScheduleEveryHours, SettingEveryHours: int64(0)},
		"fractional hours":     {SettingSchedule: ScheduleEveryHours, SettingEveryHours: 1.5},
		"zero stored hours":    {SettingSchedule: ScheduleEveryHours, SettingEveryHours: 0.0},
		"hours not a number":   {SettingSchedule: ScheduleEveryHours, SettingEveryHours: "24"},
		"a bad time":           {SettingSchedule: ScheduleDaily, SettingDailyTime: "25:00", SettingTimeZone: "UTC"},
		"a bad zone":           {SettingSchedule: ScheduleDaily, SettingDailyTime: "03:00", SettingTimeZone: "Not/AZone"},
		"a time not text":      {SettingSchedule: ScheduleDaily, SettingDailyTime: 300.0},
		"an empty stored zone": {SettingSchedule: ScheduleDaily, SettingDailyTime: "03:00", SettingTimeZone: ""},
	} {
		if _, _, err := ScheduleFromValues(v); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// TestScheduleFromValuesRefusesHoursThatOverflow: an every-hours value, whether a stored float64 or a checked
// int64, above MaxEveryHours is refused and never converted to a Duration, which would wrap to a negative or
// small interval; MaxEveryHours itself is accepted and is a positive Duration.
func TestScheduleFromValuesRefusesHoursThatOverflow(t *testing.T) {
	every, _, err := ScheduleFromValues(map[string]any{SettingSchedule: ScheduleEveryHours, SettingEveryHours: MaxEveryHours})
	if err != nil || every <= 0 || every != time.Duration(MaxEveryHours)*time.Hour {
		t.Errorf("MaxEveryHours = %v, %v, want an exact positive duration", every, err)
	}
	for name, hours := range map[string]any{
		"one above, int64":     MaxEveryHours + 1,
		"the largest int64":    int64(math.MaxInt64),
		"one above, float64":   float64(MaxEveryHours + 1),
		"a huge float64":       1e18,
		"a float past int64":   1e30,
		"the old float limit":  float64(math.MaxInt32),
		"infinity":             math.Inf(1),
		"not a number (float)": math.NaN(),
	} {
		if every, _, err := ScheduleFromValues(map[string]any{SettingSchedule: ScheduleEveryHours, SettingEveryHours: hours}); err == nil {
			t.Errorf("%s was accepted, as %v", name, every)
		}
	}
}

// TestScheduleFromValuesReadsStoredSettings: the map core gives back for a saved row (numbers are float64, as
// JSON decoding makes them) and the map of an add-on with no row, or a row saved before the schedule settings
// existed, give the schedule the add-on really has, with the defaults for the keys that are missing.
func TestScheduleFromValuesReadsStoredSettings(t *testing.T) {
	// A stored every-hours row: the hours are a float64.
	every, daily, err := ScheduleFromValues(map[string]any{SettingSchedule: ScheduleEveryHours, SettingEveryHours: float64(6)})
	if err != nil || daily != nil || every != 6*time.Hour {
		t.Errorf("stored every 6 hours = %v, %v, %v", every, daily, err)
	}
	// A stored daily row.
	every, daily, err = ScheduleFromValues(map[string]any{
		SettingSchedule: ScheduleDaily, SettingEveryHours: float64(24), SettingDailyTime: "04:15", SettingTimeZone: "Etc/GMT+3",
	})
	if err != nil || every != 0 || daily == nil || daily.Minute != 255 || daily.Zone.String() != "Etc/GMT+3" {
		t.Errorf("stored daily = %v, %+v, %v", every, daily, err)
	}
	// A row saved before the schedule settings existed, an empty row and no row at all: every 24 hours.
	for name, v := range map[string]map[string]any{
		"an old row":    {SettingBaseURL: "http://example.test"},
		"an empty row":  {},
		"no row at all": nil,
	} {
		every, daily, err := ScheduleFromValues(v)
		if err != nil || daily != nil || every != DefaultEvery {
			t.Errorf("%s = %v, %v, %v, want every 24 hours", name, every, daily, err)
		}
	}
	// Daily chosen with the time and zone missing: 03:00 in UTC.
	_, daily, err = ScheduleFromValues(map[string]any{SettingSchedule: ScheduleDaily})
	if err != nil || daily == nil || daily.Minute != 3*60 || daily.Zone.String() != "UTC" {
		t.Errorf("daily with no time or zone = %+v, %v, want 03:00 UTC", daily, err)
	}
	// Every-hours chosen with no hours: the default of 24.
	every, _, err = ScheduleFromValues(map[string]any{SettingSchedule: ScheduleEveryHours})
	if err != nil || every != DefaultEvery {
		t.Errorf("every-hours with no hours = %v, %v", every, err)
	}
}
