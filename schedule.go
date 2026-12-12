package openhours

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Days are the week keys, Monday first, as stored by the PHP package.
var Days = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// Exception replaces the hours of one date ("2026-12-25") or of a date every year ("12-25").
// No hours = closed.
type Exception struct {
	Date  string   `json:"date"`
	Hours []string `json:"hours"`
	Note  *string  `json:"note"`
}

// ErrInvalid wraps every rejected definition: bad range, overlap, bad date or day.
var ErrInvalid = errors.New("openhours: invalid schedule")

// span is a range of minutes from midnight; end <= start runs overnight into the next day.
type span struct{ start, end int }

func (s span) overnight() bool { return s.end <= s.start }

// Schedule answers open/closed questions for a week and its exceptions in one location.
type Schedule struct {
	loc       *time.Location
	week      [7][]span // by time.Weekday
	dates     map[string][]span
	yearly    map[string][]span
	notes     map[string]string
	windowEnd int // days NextOpen/NextClose look ahead
}

var rangePattern = regexp.MustCompile(`^(\d{2}):(\d{2})-(\d{2}):(\d{2})$`)

func parseSpans(ranges []string) ([]span, error) {
	var out []span
	for _, r := range ranges {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		m := rangePattern.FindStringSubmatch(r)
		if m == nil {
			return nil, fmt.Errorf("%w: range %q is not HH:MM-HH:MM", ErrInvalid, r)
		}
		n := make([]int, 4)
		for i := range n {
			n[i], _ = strconv.Atoi(m[i+1])
		}
		start, end := n[0]*60+n[1], n[2]*60+n[3]
		if n[0] > 23 || n[1] > 59 || n[3] > 59 || end > 24*60 {
			return nil, fmt.Errorf("%w: range %q has an invalid time", ErrInvalid, r)
		}
		out = append(out, span{start, end})
	}
	slices.SortFunc(out, func(a, b span) int { return a.start - b.start })
	for i := 1; i < len(out); i++ {
		prev := out[i-1]
		if prev.overnight() || prev.end > out[i].start {
			return nil, fmt.Errorf("%w: ranges %02d:%02d and %02d:%02d overlap", ErrInvalid,
				prev.start/60, prev.start%60, out[i].start/60, out[i].start%60)
		}
	}
	return out, nil
}

// NewSchedule validates and builds a schedule. week maps monday..sunday to "HH:MM-HH:MM"
// ranges; a range ending at or before it starts runs overnight ("22:00-02:00"), and "24:00"
// closes at midnight. loc nil = UTC.
func NewSchedule(loc *time.Location, week map[string][]string, exceptions []Exception) (*Schedule, error) {
	if loc == nil {
		loc = time.UTC
	}
	s := &Schedule{loc: loc, dates: map[string][]span{}, yearly: map[string][]span{}, notes: map[string]string{}, windowEnd: 400}
	for day := range week {
		if !slices.Contains(Days, day) {
			return nil, fmt.Errorf("%w: unknown day %q", ErrInvalid, day)
		}
	}
	for i, day := range Days {
		spans, err := parseSpans(week[day])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", day, err)
		}
		s.week[(i+1)%7] = spans
	}
	for _, e := range exceptions {
		spans, err := parseSpans(e.Hours)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Date, err)
		}
		switch {
		case isDate("2006-01-02", e.Date):
			s.dates[e.Date] = spans
		case isDate("01-02", e.Date) || e.Date == "02-29":
			s.yearly[e.Date] = spans
		default:
			return nil, fmt.Errorf("%w: exception date %q is not YYYY-MM-DD or MM-DD", ErrInvalid, e.Date)
		}
		if e.Note != nil && *e.Note != "" {
			s.notes[e.Date] = *e.Note
		}
	}
	return s, nil
}

func isDate(layout, v string) bool {
	_, err := time.Parse(layout, v)
	return err == nil
}

// Location returns the schedule's location.
func (s *Schedule) Location() *time.Location { return s.loc }

// spansOn returns the spans of a calendar date and its exception note.
func (s *Schedule) spansOn(y int, m time.Month, d int) ([]span, string) {
	date := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if spans, ok := s.dates[date.Format("2006-01-02")]; ok {
		return spans, s.notes[date.Format("2006-01-02")]
	}
	if spans, ok := s.yearly[date.Format("01-02")]; ok {
		return spans, s.notes[date.Format("01-02")]
	}
	return s.week[date.Weekday()], ""
}

// Note returns the note of the exception that applies on t's date, "" for none.
func (s *Schedule) Note(t time.Time) string {
	t = t.In(s.loc)
	_, note := s.spansOn(t.Date())
	return note
}

// HoursOn returns the ranges of t's date ("09:00-18:00"), after exceptions.
func (s *Schedule) HoursOn(t time.Time) []string {
	t = t.In(s.loc)
	spans, _ := s.spansOn(t.Date())
	out := make([]string, len(spans))
	for i, sp := range spans {
		out[i] = fmt.Sprintf("%02d:%02d-%02d:%02d", sp.start/60, sp.start%60, sp.end/60, sp.end%60)
	}
	return out
}

type interval struct{ from, to time.Time }

// intervals lists the open intervals from the day before t to days after it, merged when they
// touch (22:00-24:00 then 00:00-02:00).
func (s *Schedule) intervals(t time.Time, days int) []interval {
	t = t.In(s.loc)
	y, m, d := t.Date()
	var out []interval
	for i := -1; i <= days; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, s.loc)
		spans, _ := s.spansOn(day.Date())
		for _, sp := range spans {
			from := time.Date(day.Year(), day.Month(), day.Day(), 0, sp.start, 0, 0, s.loc)
			end := sp.end
			if sp.overnight() {
				end += 24 * 60
			}
			to := time.Date(day.Year(), day.Month(), day.Day(), 0, end, 0, 0, s.loc)
			if n := len(out); n > 0 && !from.After(out[n-1].to) {
				if to.After(out[n-1].to) {
					out[n-1].to = to
				}
				continue
			}
			out = append(out, interval{from, to})
		}
	}
	return out
}

// IsOpenAt reports whether t falls in an open range, overnight ranges of the day before included.
func (s *Schedule) IsOpenAt(t time.Time) bool {
	for _, iv := range s.intervals(t, 1) {
		if !t.Before(iv.from) && t.Before(iv.to) {
			return true
		}
	}
	return false
}

// NextOpen returns when the next open range after t starts, false when it never opens again
// (within about a year).
func (s *Schedule) NextOpen(t time.Time) (time.Time, bool) {
	for _, iv := range s.intervals(t, s.windowEnd) {
		if iv.from.After(t) {
			return iv.from, true
		}
	}
	return time.Time{}, false
}

// NextClose returns when the open range holding t (or the next one) ends, false when it
// doesn't end within about a year (open 24/7) or never opens.
func (s *Schedule) NextClose(t time.Time) (time.Time, bool) {
	ivs := s.intervals(t, s.windowEnd)
	limit := time.Date(t.In(s.loc).Year(), t.In(s.loc).Month(), t.In(s.loc).Day()+s.windowEnd, 0, 0, 0, 0, s.loc)
	for _, iv := range ivs {
		if iv.to.After(t) {
			if !iv.to.Before(limit) {
				return time.Time{}, false
			}
			return iv.to, true
		}
	}
	return time.Time{}, false
}
