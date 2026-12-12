package openhours_test

import (
	"errors"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	settings "github.com/jeffersongoncalves/laravel-go-settings"

	openhours "github.com/jeffersongoncalves/laravel-go-open-hours"
)

var sp, _ = time.LoadLocation("America/Sao_Paulo")

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, sp)
	if err != nil {
		panic(err)
	}
	return t
}

func TestScheduleEngine(t *testing.T) {
	note := "Christmas"
	s, err := openhours.NewSchedule(sp, map[string][]string{
		"monday": {"09:00-12:00", "13:00-18:00"},
		"friday": {"22:00-02:00"}, // overnight into Saturday
		"sunday": {"00:00-24:00"},
	}, []openhours.Exception{
		{Date: "12-25", Note: &note},                         // every year, closed
		{Date: "2026-12-14", Hours: []string{"10:00-11:00"}}, // a Monday
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		"2026-12-07 08:59": false, // Monday
		"2026-12-07 09:00": true,
		"2026-12-07 12:30": false,
		"2026-12-07 17:59": true,
		"2026-12-07 18:00": false,
		"2026-12-11 23:00": true, // Friday night
		"2026-12-12 01:59": true, // Saturday, Friday's overnight range
		"2026-12-12 02:00": false,
		"2026-12-13 12:00": true,  // Sunday all day
		"2026-12-14 09:30": false, // exception Monday
		"2026-12-14 10:30": true,
		"2027-12-25 12:00": false, // yearly exception (a Saturday anyway) — and 2028 a Monday:
		"2028-12-25 10:00": false,
		"2028-12-18 10:00": true,
	}
	for when, want := range cases {
		if got := s.IsOpenAt(at(when)); got != want {
			t.Errorf("IsOpenAt(%s) = %v, want %v", when, got, want)
		}
	}
	if n := s.Note(at("2030-12-25 10:00")); n != "Christmas" {
		t.Errorf("note = %q", n)
	}

	next, ok := s.NextOpen(at("2026-12-07 12:30"))
	if !ok || !next.Equal(at("2026-12-07 13:00")) {
		t.Errorf("NextOpen = %v %v", next, ok)
	}
	next, _ = s.NextOpen(at("2026-12-07 18:30")) // next is Friday 22:00
	if !next.Equal(at("2026-12-11 22:00")) {
		t.Errorf("NextOpen after Monday = %v", next)
	}
	next, _ = s.NextClose(at("2026-12-11 23:00"))
	if !next.Equal(at("2026-12-12 02:00")) {
		t.Errorf("NextClose overnight = %v", next)
	}
	next, _ = s.NextClose(at("2026-12-13 10:00")) // Sunday until Monday 00:00, merged into Monday? no: Monday opens 09:00
	if !next.Equal(at("2026-12-14 00:00")) {
		t.Errorf("NextClose Sunday = %v", next)
	}

	always, _ := openhours.NewSchedule(nil, map[string][]string{
		"monday": {"00:00-24:00"}, "tuesday": {"00:00-24:00"}, "wednesday": {"00:00-24:00"}, "thursday": {"00:00-24:00"},
		"friday": {"00:00-24:00"}, "saturday": {"00:00-24:00"}, "sunday": {"00:00-24:00"},
	}, nil)
	if _, ok := always.NextClose(time.Now()); ok {
		t.Error("24/7 should never close")
	}
	never, _ := openhours.NewSchedule(nil, nil, nil)
	if _, ok := never.NextOpen(time.Now()); ok {
		t.Error("empty schedule should never open")
	}
}

func TestInvalidDefinitions(t *testing.T) {
	for name, week := range map[string]map[string][]string{
		"format":  {"monday": {"9-18"}},
		"hour":    {"monday": {"25:00-26:00"}},
		"overlap": {"monday": {"09:00-12:00", "11:00-13:00"}},
		"day":     {"funday": {"09:00-12:00"}},
	} {
		if _, err := openhours.NewSchedule(nil, week, nil); !errors.Is(err, openhours.ErrInvalid) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
	if _, err := openhours.NewSchedule(nil, nil, []openhours.Exception{{Date: "25/12"}}); !errors.Is(err, openhours.ErrInvalid) {
		t.Errorf("bad date accepted: %v", err)
	}
	if _, err := openhours.NewSchedule(nil, nil, []openhours.Exception{{Date: "02-29"}}); err != nil {
		t.Errorf("Feb 29 yearly refused: %v", err)
	}
}

func TestPackageStoredSettingsAndStatus(t *testing.T) {
	client := laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{settings.New(), openhours.New()},
	}, laraveltest.Env(map[string]string{
		"DATABASE_URL":        "sqlite::memory:",
		"OPEN_HOURS_TIMEZONE": "America/Sao_Paulo",
	}), laraveltest.RefreshDatabase)
	ctx := client.Context()
	hours := openhours.From(ctx)

	// Nothing stored: the defaults, Monday-Friday 09:00-18:00.
	client.TravelTo(at("2026-12-07 10:00"))
	if text, _ := hours.StatusText(client.Context()); text != "Open now · closes at 18:00" {
		t.Errorf("text = %q", text)
	}
	client.TravelTo(at("2026-12-11 19:00")) // Friday evening
	if text, _ := hours.StatusText(client.Context()); text != "Closed · opens Monday at 09:00" {
		t.Errorf("text = %q", text)
	}

	s := hours.Settings(ctx)
	s.Week["saturday"] = []string{"10:00-14:00"}
	s.Exceptions = []openhours.Exception{{Date: "2026-12-12"}}
	if err := hours.Save(ctx, s); err != nil {
		t.Fatal(err)
	}
	bad := s
	bad.Week = map[string][]string{"monday": {"x"}}
	if err := hours.Save(ctx, bad); !errors.Is(err, openhours.ErrInvalid) {
		t.Fatalf("invalid saved: %v", err)
	}

	client.TravelTo(at("2026-12-12 11:00")) // Saturday, closed by exception
	if open, _ := hours.IsOpen(client.Context()); open {
		t.Error("open on the exception date")
	}
	client.TravelTo(at("2026-12-19 11:00")) // next Saturday
	st, _ := hours.Status(client.Context())
	if !st.Open || hours.Text(st) != "Open now · closes at 14:00" {
		t.Errorf("status = %+v, %q", st, hours.Text(st))
	}
}
