package japantime

import (
	"testing"
	"time"
)

func TestDay(t *testing.T) {
	want := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name string
		in   time.Time
		want time.Time
	}{
		{"14:59 UTC is 23:59 of the same day", time.Date(2020, 1, 10, 14, 59, 0, 0, time.UTC), want(2020, 1, 10)},
		{"15:00 UTC is 00:00 of the next day", time.Date(2020, 1, 10, 15, 0, 0, 0, time.UTC), want(2020, 1, 11)},
		{"midnight in UTC stays its own day", time.Date(2020, 1, 10, 0, 0, 0, 0, time.UTC), want(2020, 1, 10)},
		{"a time in Japan time", time.Date(2020, 1, 11, 0, 30, 0, 0, zone), want(2020, 1, 11)},
		{"a time in another zone", time.Date(2020, 12, 31, 12, 0, 0, 0, time.FixedZone("UTC-5", -5*60*60)), want(2021, 1, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Day(tc.in)
			if !got.Equal(tc.want) || got.Location() != time.UTC {
				t.Errorf("Day(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestToday(t *testing.T) {
	before := Day(time.Now())
	got := Today()
	after := Day(time.Now())
	if (!got.Equal(before) && !got.Equal(after)) || got.Location() != time.UTC {
		t.Errorf("Today() = %v, want %v or %v", got, before, after)
	}
}

func TestZone(t *testing.T) {
	name, offset := time.Date(2020, 7, 1, 0, 0, 0, 0, Zone()).Zone()
	if name != "JST" || offset != 9*60*60 {
		t.Errorf("Zone() = %s %+d, want JST +32400", name, offset)
	}
}
