// Package openhours keeps a business's opening hours in a Laravel for Go app: a weekly schedule,
// holidays and special dates (once or every year) and a timezone, stored as a settings group,
// with open/closed answers, the next opening or closing time and a status line.
//
// A Go take on jeffersongoncalves/laravel-open-hours. Its own schedule engine replaces
// spatie/opening-hours; the settings rows are the PHP package's (group open-hours), read and
// written with laravel-go-settings.
package openhours

import (
	"context"
	"fmt"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/model"

	settings "github.com/jeffersongoncalves/laravel-go-settings"
)

// Settings is the open-hours settings group, same properties as the PHP package.
type Settings struct {
	Timezone   string              `json:"timezone"` // empty = Config.Timezone
	Week       map[string][]string `json:"week"`
	Exceptions []Exception         `json:"exceptions"`
}

// Group is the settings group, shared with the PHP package.
func (Settings) Group() string { return "open-hours" }

// Defaults are the PHP config defaults: Monday to Friday 09:00-18:00.
func (Settings) Defaults() Settings {
	week := map[string][]string{"saturday": {}, "sunday": {}}
	for _, d := range Days[:5] {
		week[d] = []string{"09:00-18:00"}
	}
	return Settings{Week: week, Exceptions: []Exception{}}
}

// Messages are the status lines; %s is the time, %[2]s the day name.
type Messages struct {
	Open, OpenToday, OpenOn, Closed, ClosedToday, ClosedOn string
	// DayName names a weekday (default the English name).
	DayName func(time.Weekday) string
}

// DefaultMessages are the PHP package's English lines.
func DefaultMessages() Messages {
	return Messages{
		Open:        "Open now",
		OpenToday:   "Open now · closes at %s",
		OpenOn:      "Open now · closes %[2]s at %[1]s",
		Closed:      "Closed",
		ClosedToday: "Closed · opens at %s",
		ClosedOn:    "Closed · opens %[2]s at %[1]s",
		DayName:     time.Weekday.String,
	}
}

// Config is the package configuration.
type Config struct {
	Timezone   string   // OPEN_HOURS_TIMEZONE, default UTC; used when the settings leave it empty
	TimeFormat string   // OPEN_HOURS_TIME_FORMAT (Go layout), default 15:04
	Defaults   Settings // used while no open-hours row is stored, default Settings.Defaults()
	Messages   Messages
}

// Package installs the settings table and the configuration.
type Package struct {
	configure []func(cfg *Config)
	config    Config
}

// New returns the package; configure runs after the environment is read. Add settings.New()
// to the packages too, unless a PHP app already created the settings table.
func New(configure ...func(cfg *Config)) *Package { return &Package{configure: configure} }

func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		Timezone:   env.String("OPEN_HOURS_TIMEZONE", "UTC"),
		TimeFormat: env.String("OPEN_HOURS_TIME_FORMAT", "15:04"),
		Defaults:   Settings{}.Defaults(),
		Messages:   DefaultMessages(),
	}
	for _, c := range p.configure {
		c(&cfg)
	}
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		return fmt.Errorf("openhours: timezone: %w", err)
	}
	if _, err := cfg.Defaults.Schedule(cfg.Timezone); err != nil {
		return err
	}
	p.config = cfg
	app.Services(p)
	return nil
}

// From returns the registered package.
func From(ctx context.Context) *Package { return laravel.ServicesOf[*Package](ctx) }

// Schedule validates the settings and builds their schedule; fallbackTZ is used when Timezone
// is empty. It doubles as validation before Save.
func (s Settings) Schedule(fallbackTZ string) (*Schedule, error) {
	tz := s.Timezone
	if tz == "" {
		tz = fallbackTZ
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("%w: timezone %q", ErrInvalid, tz)
	}
	return NewSchedule(loc, s.Week, s.Exceptions)
}

// Settings returns the stored settings, or Config.Defaults while none are stored or the
// settings table can't be read (migrations pending), like the PHP package.
func (p *Package) Settings(ctx context.Context) Settings {
	stored, err := model.Query[settings.Setting]().WhereEq("group", Settings{}.Group()).Exists(ctx)
	if err != nil || !stored {
		return p.config.Defaults
	}
	s, err := settings.Get[Settings](ctx)
	if err != nil {
		return p.config.Defaults
	}
	return s
}

// Save validates and stores the settings.
func (p *Package) Save(ctx context.Context, s Settings) error {
	if _, err := s.Schedule(p.config.Timezone); err != nil {
		return err
	}
	if s.Exceptions == nil {
		s.Exceptions = []Exception{}
	}
	return settings.Save(ctx, s)
}

// Schedule returns the schedule of the stored settings.
func (p *Package) Schedule(ctx context.Context) (*Schedule, error) {
	return p.Settings(ctx).Schedule(p.config.Timezone)
}

// Status is whether the business is open at a moment and when that changes.
type Status struct {
	Open bool
	At   time.Time // the moment asked, in the schedule's location
	// Next is the next close when open, the next opening when closed; zero when it never changes.
	Next time.Time
	Note string // note of the exception that applies today
}

// StatusAt answers for t.
func (p *Package) StatusAt(ctx context.Context, t time.Time) (Status, error) {
	s, err := p.Schedule(ctx)
	if err != nil {
		return Status{}, err
	}
	t = t.In(s.Location())
	st := Status{Open: s.IsOpenAt(t), At: t, Note: s.Note(t)}
	if st.Open {
		st.Next, _ = s.NextClose(t)
	} else {
		st.Next, _ = s.NextOpen(t)
	}
	return st, nil
}

// Status answers for now (date.Now, so tests can travel).
func (p *Package) Status(ctx context.Context) (Status, error) { return p.StatusAt(ctx, date.Now(ctx)) }

// IsOpen reports whether the business is open now.
func (p *Package) IsOpen(ctx context.Context) (bool, error) {
	st, err := p.Status(ctx)
	return st.Open, err
}

// Text is the status line: "Open now · closes at 18:00", "Closed · opens Monday at 09:00".
func (p *Package) Text(st Status) string {
	m := p.config.Messages
	if m.DayName == nil {
		m.DayName = time.Weekday.String
	}
	if st.Next.IsZero() {
		if st.Open {
			return m.Open
		}
		return m.Closed
	}
	clock := st.Next.Format(p.config.TimeFormat)
	sameDay := st.Next.YearDay() == st.At.YearDay() && st.Next.Year() == st.At.Year()
	switch {
	case st.Open && sameDay:
		return fmt.Sprintf(m.OpenToday, clock)
	case st.Open:
		return fmt.Sprintf(m.OpenOn, clock, m.DayName(st.Next.Weekday()))
	case sameDay:
		return fmt.Sprintf(m.ClosedToday, clock)
	default:
		return fmt.Sprintf(m.ClosedOn, clock, m.DayName(st.Next.Weekday()))
	}
}

// StatusText is the status line for now.
func (p *Package) StatusText(ctx context.Context) (string, error) {
	st, err := p.Status(ctx)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(p.Text(st)), nil
}
