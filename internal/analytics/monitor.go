package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"simpleAI/internal/plan"
	"time"
)

// Period contains only aggregates. No entries, identifiers or descriptions are archived.
type Period struct {
	Kind, From, To   string
	Count            int
	Income, Expenses map[string]int64
}
type Status struct {
	Checked   string
	LastEntry string
	Periods   []Period
}

func Periods(r Report, now time.Time) Status {
	loc := time.FixedZone("ICT", 7*3600)
	now = now.In(loc)
	d := plan.DateOf(now, loc)
	month := d.AddDays(1 - d.Day)
	quarter := month.AddMonths(-(d.Month - 1) % 3)
	week := d.AddDays(-(int(now.Weekday()) + 6) % 7)
	s := Status{Checked: now.Format(time.RFC3339)}
	for _, p := range []struct {
		k    string
		a, b plan.Date
	}{
		{"day", d, d}, {"week", week, d}, {"month", month, d}, {"quarter", quarter, d},
		{"yesterday", d.AddDays(-1), d.AddDays(-1)}, {"previousWeek", week.AddDays(-7), week.AddDays(-1)}, {"previousMonth", month.AddMonths(-1), month.AddDays(-1)}, {"previousQuarter", quarter.AddMonths(-3), quarter.AddDays(-1)},
	} {
		v := Period{Kind: p.k, From: p.a.String(), To: p.b.String(), Income: map[string]int64{}, Expenses: map[string]int64{}}
		for _, e := range r.Entries {
			if e.Date > s.LastEntry && e.Date <= d.String() {
				s.LastEntry = e.Date
			}
			if e.Date < v.From || e.Date > v.To {
				continue
			}
			v.Count++
			switch e.Kind {
			case "expense":
				v.Expenses[e.Currency] += e.Minor
			case "income":
				v.Income[e.Currency] += e.Minor
			}
		}
		s.Periods = append(s.Periods, v)
	}
	return s
}
func File() string {
	if path := os.Getenv("PLAN_ANALYTICS_FILE"); path != "" {
		return path
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(dir, "simpleai", "analytics.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return ""
	}
	return path
}
func readStatus(dir string) *Status {
	var s Status
	data, err := os.ReadFile(filepath.Join(dir, "latest.json"))
	if err != nil || json.Unmarshal(data, &s) != nil || s.Checked == "" {
		return nil
	}
	return &s
}
func Latest() *Status {
	if file := File(); file != "" {
		return readStatus(filepath.Join(filepath.Dir(file), "reports"))
	}
	return nil
}
func save(dir, name string, value any) error {
	f, err := os.CreateTemp(dir, ".report-")
	if err != nil {
		return err
	}
	defer func() {
		if e := os.Remove(f.Name()); e != nil && !os.IsNotExist(e) {
			slog.Warn("report cleanup failed")
		}
	}()
	err = json.NewEncoder(f).Encode(value)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(f.Name(), filepath.Join(dir, name+".json"))
}
func archive(dir string, s Status) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, p := range s.Periods {
		if err := save(dir, p.Kind+"-"+p.From, p); err != nil {
			return err
		}
	}
	return save(dir, "latest", s)
}
func Monitor(ctx context.Context, r Reader, logger *slog.Logger) {
	file := File()
	if file == "" {
		return
	}
	dir := filepath.Join(filepath.Dir(file), "reports")
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		check, cancel := context.WithTimeout(ctx, 45*time.Second)
		today := Today()
		result, err := Build(check, r, today, true)
		cancel()
		now := time.Now()
		if err == nil && today != plan.DateOf(now, time.FixedZone("ICT", 7*3600)) {
			continue
		}
		if err == nil {
			err = archive(dir, Periods(result, now))
		}
		if err != nil {
			logger.Warn("finance monitor refresh failed")
		} else {
			logger.Info("finance monitor refreshed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
