package dm8

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

// assertDT checks every wire field so time.Date cannot hide an invalid date by normalizing it.
func assertDT(t *testing.T, got, want []int) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("datetime fields (year, month, day, hour, minute, second, nanosecond, timezone): got %v, want %v", got, want)
	}
}

// TestAddDay covers both directions, multiple months, and Gregorian leap-year boundaries.
func TestAddDay(t *testing.T) {
	tests := []struct {
		name  string
		start string
		days  int
		want  string
	}{
		{"previous shorter month", "2026-12-01", -1, "2026-11-30"},
		{"previous longer month", "2026-11-01", -1, "2026-10-31"},
		{"common February", "2026-03-01", -1, "2026-02-28"},
		{"leap February", "2024-03-01", -1, "2024-02-29"},
		{"non leap century", "1900-03-01", -1, "1900-02-28"},
		{"leap century", "2000-03-01", -1, "2000-02-29"},
		{"previous year", "2026-01-01", -1, "2025-12-31"},
		{"next year", "2026-12-31", 1, "2027-01-01"},
		{"next shorter month", "2026-01-31", 1, "2026-02-01"},
		{"multiple months forward", "2026-01-31", 60, "2026-04-01"},
		{"multiple months backward", "2026-05-01", -60, "2026-03-02"},
		{"no change", "2024-02-29", 0, "2024-02-29"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, err := time.Parse("2006-01-02", tt.start)
			if err != nil {
				t.Fatal(err)
			}
			want, err := time.Parse("2006-01-02", tt.want)
			if err != nil {
				t.Fatal(err)
			}
			dt := toDTFromTime(start)
			assertDT(t, addDay(dt, tt.days), toDTFromTime(want))
			assertDT(t, dt, toDTFromTime(want))
		})
	}
}

// TestAddDayGregorianCycle compares month boundaries over a complete 400-year leap cycle.
func TestAddDayGregorianCycle(t *testing.T) {
	for year := 1800; year < 2200; year++ {
		for month := time.January; month <= time.December; month++ {
			first := time.Date(year, month, 1, 12, 34, 56, 123456000, time.UTC)
			last := first.AddDate(0, 1, -1)
			for _, start := range []time.Time{first, last} {
				for _, days := range []int{-400, -62, -31, -1, 0, 1, 31, 62, 400} {
					got := addDay(toDTFromTime(start), days)
					want := toDTFromTime(start.AddDate(0, 0, days))
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("%s %+d days: got %v, want %v", start, days, got, want)
					}
				}
			}
		}
	}
}

// TestAddMonth checks clamping against the destination year, including century rules.
func TestAddMonth(t *testing.T) {
	tests := []struct {
		start  time.Time
		months int
		want   time.Time
	}{
		{time.Date(2023, 12, 31, 0, 0, 0, 0, time.UTC), 2, time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)},
		{time.Date(2025, 1, 31, 0, 0, 0, 0, time.UTC), -11, time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)},
		{time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC), 12, time.Date(2025, 2, 28, 0, 0, 0, 0, time.UTC)},
		{time.Date(2000, 2, 29, 0, 0, 0, 0, time.UTC), -1200, time.Date(1900, 2, 28, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), 0, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%+d", tt.start.Format("2006-01-02"), tt.months), func(t *testing.T) {
			assertDT(t, addMonth(toDTFromTime(tt.start), tt.months), toDTFromTime(tt.want))
		})
	}
}

// TestGetDaysOfMonth checks explicit expectations, including invalid months and DM's BCE range.
func TestGetDaysOfMonth(t *testing.T) {
	tests := []struct {
		year  int
		month int
		want  int
	}{
		{2026, 1, 31},
		{2026, 4, 30},
		{2026, 2, 28},
		{2024, 2, 29},
		{1900, 2, 28},
		{2000, 2, 29},
		{-4712, 2, 29},
		{-4711, 2, 28},
		{0, 2, 29},
		{9999, 12, 31},
		{2026, 0, 0},
		{2026, 13, 0},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d/%d", tt.year, tt.month), func(t *testing.T) {
			if got := getDaysOfMonth(tt.year, tt.month); got != tt.want {
				t.Fatalf("month length: got %d, want %d", got, tt.want)
			}
		})
	}
}

// TestCalendarWireFields ensures library conversion preserves time, precision and implicit timezone.
func TestCalendarWireFields(t *testing.T) {
	start := []int{-4712, 3, 1, 12, 34, 56, 123456789, INVALID_VALUE}
	want := []int{-4712, 2, 29, 12, 34, 56, 123456789, INVALID_VALUE}
	assertDT(t, addDay(start, -1), want)
	assertDT(t, start, want)
	assertDT(t, addMonth(start, 12), []int{-4711, 2, 28, 12, 34, 56, 123456789, INVALID_VALUE})

	// No date is present in a TIME wire value; a zero-day adjustment must keep that representation.
	timeOnly := []int{0, 0, 0, 12, 34, 56, 123456789, INVALID_VALUE}
	assertDT(t, addDay(timeOnly, 0), []int{0, 0, 0, 12, 34, 56, 123456789, INVALID_VALUE})
}

// TestTimeZoneTimestampBinding exercises the same parameter encoder as SQL time.Time writes.
func TestTimeZoneTimestampBinding(t *testing.T) {
	dates := []time.Time{
		time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(2026, 11, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(2026, 3, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(2024, 3, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(1900, 3, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(2000, 3, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC),
		time.Date(2026, 12, 31, 23, 59, 59, 123456000, time.UTC),
		time.Date(2024, 2, 29, 23, 59, 59, 123456000, time.UTC),
	}
	for _, date := range dates {
		for _, sourceTZ := range []int{-779, 0, 330, 480, 840} {
			input := time.Date(date.Year(), date.Month(), date.Day(), date.Hour(), date.Minute(), date.Second(), date.Nanosecond(), time.FixedZone("", sourceTZ*60))
			for _, destTZ := range []int{-779, 0, 480, 840} {
				for _, colType := range []int32{DATE, DATETIME, DATETIME2, DATETIME_TZ} {
					t.Run(fmt.Sprintf("%s/src%d/dest%d/type%d", date.Format(time.RFC3339Nano), sourceTZ, destTZ, colType), func(t *testing.T) {
						conn := &DmConnection{dmConnector: &DmConnector{localTimezone: int16(destTZ)}, DbTimezone: 480}
						col := column{colType: colType}
						data, err := G2DB.fromTime(input, parameter{column: col}, conn)
						if err != nil {
							t.Fatalf("encode time parameter: %v", err)
						}
						wantTime := input.In(time.FixedZone("", destTZ*60))
						if colType == DATE {
							wantTime = time.Date(wantTime.Year(), wantTime.Month(), wantTime.Day(), 0, 0, 0, 0, wantTime.Location())
						}
						want := toDTFromTime(wantTime)
						if colType != DATETIME_TZ {
							want[OFFSET_TIMEZONE] = INVALID_VALUE
						}
						assertDT(t, decode(data, false, col, destTZ, 480), want)
					})
				}
			}
		}
	}
}

// TestLocalTimestampRoundTrip checks both timezone conversions for local-time-zone columns.
func TestLocalTimestampRoundTrip(t *testing.T) {
	for _, input := range []time.Time{
		time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.FixedZone("", 480*60)),
		time.Date(2024, 3, 1, 0, 0, 0, 123456000, time.FixedZone("", 480*60)),
		time.Date(2026, 12, 31, 23, 59, 59, 123456000, time.UTC),
	} {
		for _, dbTZ := range []int16{-779, 0, 480, 840} {
			t.Run(fmt.Sprintf("%s/db%d", input.Format(time.RFC3339Nano), dbTZ), func(t *testing.T) {
				conn := &DmConnection{dmConnector: &DmConnector{localTimezone: 0}, DbTimezone: dbTZ}
				col := column{colType: DATETIME, mask: MASK_LOCAL_DATETIME}
				data, err := G2DB.fromTime(input, parameter{column: col}, conn)
				if err != nil {
					t.Fatalf("encode local timestamp: %v", err)
				}
				stored := toDTFromTime(input.In(time.FixedZone("", int(dbTZ)*60)))
				stored[OFFSET_TIMEZONE] = INVALID_VALUE
				assertDT(t, dmdtDecodeFast(data), stored)
				want := toDTFromTime(input.UTC())
				if dbTZ == 0 {
					// With no conversion, the wire timestamp keeps its implicit timezone.
					want[OFFSET_TIMEZONE] = INVALID_VALUE
				}
				decoded := decode(data, false, col, 0, int(dbTZ))
				assertDT(t, decoded, want)
				if got := toTimeFromDT(decoded, 0); !got.Equal(input) {
					t.Fatalf("round trip: got %s, want instant %s", got, input)
				}
			})
		}
	}
}
