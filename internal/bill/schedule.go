package bill

import (
	"errors"
	"time"
)

// Schedule says when a bill comes up. Dates are written 2006-01-02 and compare
// as text.
type Schedule struct {
	Start string `json:"start"`
	// Every is how many Units separate two rounds; 0 means once.
	Every int    `json:"every"`
	Unit  string `json:"unit"`
	// At is the time of day messages go out, 15:04.
	At string `json:"at"`
}

func (s Schedule) check() error {
	d, err := time.Parse(time.DateOnly, s.Start)
	if err != nil || d.Year() < 2020 || d.Year() > 2100 {
		return errors.New("Choose a valid first date.")
	}
	if t, err := time.Parse("15:04", s.At); err != nil || t.Format("15:04") != s.At {
		return errors.New("Choose a valid time.")
	}
	if s.Every < 0 || s.Every > 100 || (s.Every > 0 && s.Unit != "week" && s.Unit != "month" && s.Unit != "year") {
		return errors.New("Choose how often the bill comes back.")
	}
	return nil
}

// next returns the first occurrence on or after a date, or "" if there is none.
func (s Schedule) next(from string) string {
	start, err := time.Parse(time.DateOnly, s.Start)
	if err != nil {
		return ""
	}
	if s.Every == 0 {
		if s.Start >= from {
			return s.Start
		}
		return ""
	}
	for n := 0; ; n += s.Every {
		var d time.Time
		switch s.Unit {
		case "week":
			d = start.AddDate(0, 0, 7*n)
		case "year":
			d = addMonths(start, 12*n)
		default:
			d = addMonths(start, n)
		}
		if d.Year() > 9000 {
			return ""
		}
		if day := d.Format(time.DateOnly); day >= from {
			return day
		}
	}
}

// addMonths counts from the first date, so the 31st becomes the 28th in
// February and the 31st again in March.
func addMonths(start time.Time, n int) time.Time {
	first := time.Date(start.Year(), start.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(start.Day(), last)-1)
}

func dayAfter(date string) string {
	d, _ := time.Parse(time.DateOnly, date)
	return d.AddDate(0, 0, 1).Format(time.DateOnly)
}
