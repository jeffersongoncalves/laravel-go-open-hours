# Laravel Go Open Hours

[![Release](https://img.shields.io/github/v/release/jeffersongoncalves/laravel-go-open-hours?style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-open-hours/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/jeffersongoncalves/laravel-go-open-hours/tests.yml?branch=main&label=tests&style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-open-hours/actions/workflows/tests.yml)
[![License](https://img.shields.io/github/license/jeffersongoncalves/laravel-go-open-hours?style=flat-square)](LICENSE.md)

Opening hours for a [Laravel for Go](https://go.laravel.com) app: a weekly schedule, holidays and special dates (once or every year) and a timezone, stored as a settings group, with open/closed answers, the next opening or closing time and a status line ("Closed · opens Monday at 09:00").

Go take on [jeffersongoncalves/laravel-open-hours](https://github.com/jeffersongoncalves/laravel-open-hours). Its own schedule engine replaces spatie/opening-hours. The settings rows are the PHP package's (group `open-hours`), read and written with [laravel-go-settings](https://github.com/jeffersongoncalves/laravel-go-settings), so a Go app and a PHP app can share them.

> Laravel for Go is in beta (0.x). This module follows it and may break with it until 1.0.

## Installation

```bash
go get github.com/jeffersongoncalves/laravel-go-open-hours
```

```go
import (
	openhours "github.com/jeffersongoncalves/laravel-go-open-hours"
	settings "github.com/jeffersongoncalves/laravel-go-settings"
)

laravel.Options{
	Packages: []laravel.Package{settings.New(), openhours.New()},
}
```

| Env | Default | |
|---|---|---|
| `OPEN_HOURS_TIMEZONE` | `UTC` | used when the stored timezone is empty |
| `OPEN_HOURS_TIME_FORMAT` | `15:04` | Go layout of the time in the status line |

While no `open-hours` row is stored (or the settings table can't be read), `Config.Defaults` is used: Monday to Friday 09:00-18:00, like the PHP config. Change it with `openhours.New(func(c *openhours.Config) { c.Defaults.Week["saturday"] = []string{"09:00-13:00"} })`.

## Usage

```go
hours := openhours.From(ctx)

open, err := hours.IsOpen(ctx)
text, err := hours.StatusText(ctx) // "Open now · closes at 18:00"
st, err := hours.Status(ctx)       // Open, Next (close when open, opening when closed), Note
st, err = hours.StatusAt(ctx, t)

s := hours.Settings(ctx)
s.Week["saturday"] = []string{"09:00-13:00"}
s.Exceptions = append(s.Exceptions, openhours.Exception{Date: "12-25", Note: &christmas}) // no hours = closed
err = hours.Save(ctx, s) // openhours.ErrInvalid for a bad range, overlap, date or timezone
```

Ranges are `HH:MM-HH:MM`. A range that ends at or before it starts runs overnight (`22:00-02:00`), and `24:00` closes at midnight. Exception dates are `YYYY-MM-DD`, or `MM-DD` to repeat every year; a dated exception wins over a yearly one.

The engine works without the framework too:

```go
s, err := openhours.NewSchedule(loc, map[string][]string{"monday": {"09:00-18:00"}}, nil)
s.IsOpenAt(t)
next, ok := s.NextOpen(t)   // ok false: never opens again (within about a year)
next, ok = s.NextClose(t)   // ok false: open 24/7
s.HoursOn(t)                // ["09:00-18:00"], after exceptions
```

### Status lines

`Config.Messages` holds the lines (`Open now`, `Open now · closes at %s`, `Closed · opens %[2]s at %[1]s`, ...) and `DayName`, so an app can translate them.

## Differences from the PHP package

- `nextOpen()`/`nextClose()` returning `null` become `ok == false`; errors come back as `error`.
- No Blade `@openhours` directive or status component: use `IsOpen` and `StatusText` in your templates.

## Testing

```bash
go test ./...
```

## License

MIT. See [LICENSE.md](LICENSE.md).
