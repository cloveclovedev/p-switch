// Package japantime turns a time into the day in Japan time.
package japantime

import "time"

// zone is the time zone of Japan, which has no daylight saving time.
var zone = time.FixedZone("JST", 9*60*60)

// Zone returns the time zone of Japan, which has no daylight saving time.
func Zone() *time.Location {
	return zone
}

// Day returns the day of t in Japan time, at midnight in UTC. It keeps a time
// at midnight in UTC on its day.
func Day(t time.Time) time.Time {
	y, m, d := t.In(zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Today returns the day in Japan time, at midnight in UTC.
func Today() time.Time {
	return Day(time.Now())
}
