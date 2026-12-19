// Package analytics builds a read-only journal view shared by web and MCP.
// Never fold different currencies or infer a bank balance from a journal.
package analytics

import (
	"context"
	"errors"
	"sort"
	"time"

	"simpleAI/internal/plan"
	"simpleAI/internal/txedit"
)

type Reader interface {
	List(context.Context, txedit.ListQuery) (txedit.Page, error)
}
type Entry struct {
	ID, Date, Kind, Currency, Category string
	Minor                              int64
}
type Month struct {
	Period           string
	Income, Expenses map[string]int64
	Categories       map[string]map[string]int64
	Count            int
}
type Report struct {
	AsOf    string
	Pace    map[string]Comparison
	Months  []Month
	Entries []Entry `json:",omitempty"`
}

func Build(ctx context.Context, r Reader, today plan.Date, detail bool) (Report, error) {
	if !today.Valid() || r == nil {
		return Report{}, errors.New("journal unavailable")
	}
	start := today.AddDays(1 - today.Day)
	start = start.AddMonths(-11)
	result := Report{AsOf: today.String()}
	for i := 0; i < 12; i++ {
		result.Months = append(result.Months, Month{Period: start.AddMonths(i).String()[:7], Income: map[string]int64{}, Expenses: map[string]int64{}, Categories: map[string]map[string]int64{}})
	}
	q := txedit.ListQuery{From: &start, To: &today, Limit: txedit.MaxPage}
	seen := map[string]bool{}
	result.Pace = make(map[string]Comparison)
	periods := [4]Month{}
	cutoff := today.Day
	for i := 0; i < 4; i++ {
		last := start.AddMonths(12 - i).AddDays(-1).Day
		if last < cutoff {
			cutoff = last
		}
		periods[i] = Month{Expenses: map[string]int64{}, Categories: map[string]map[string]int64{}}
	}
	for {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		page, err := r.List(ctx, q)
		if err != nil {
			return Report{}, err
		}
		for _, t := range page.Rows {
			if t.Date.Compare(start) < 0 || t.Date.Compare(today) > 0 {
				continue
			}
			if seen[t.ID] {
				return Report{}, errors.New("duplicate transaction in pagination")
			}
			seen[t.ID] = true
			m := &result.Months[(t.Date.Year-start.Year)*12+t.Date.Month-start.Month]
			cur := string(t.Amount.Cur)
			n := t.Amount.Minor
			cat := t.Category
			if cat == "" {
				cat = "Без категории"
			}
			switch t.Kind {
			case "income":
				m.Income[cur] += n
			case "expense":
				m.Expenses[cur] += n
				if m.Categories[cur] == nil {
					m.Categories[cur] = map[string]int64{}
				}
				m.Categories[cur][cat] += n
				age := (today.Year-t.Date.Year)*12 + today.Month - t.Date.Month
				if age < 4 && t.Date.Day <= cutoff {
					window := &periods[age]
					if window.Categories[cur] == nil {
						window.Categories[cur] = map[string]int64{}
					}
					window.Categories[cur][cat] += n
					window.Expenses[cur] += n
				}
			default:
				return Report{}, errors.New("unknown operation kind")
			}
			m.Count++
			if detail {
				result.Entries = append(result.Entries, Entry{t.ID, t.Date.String(), t.Kind, cur, cat, n})
			}
		}
		if page.Next == "" {
			break
		}
		if page.Next == q.Cursor || len(page.Rows) == 0 {
			return Report{}, errors.New("stalled journal cursor")
		}
		q.Cursor = page.Next
	}
	for _, w := range periods {
		for cur := range w.Expenses {
			if _, ok := result.Pace[cur]; ok {
				continue
			}
			c := Comparison{Through: cutoff, Current: periods[0].Expenses[cur], Median: median(periods[1].Expenses[cur], periods[2].Expenses[cur], periods[3].Expenses[cur])}
			names := map[string]bool{}
			for i, p := range periods {
				if i > 0 && p.Expenses[cur] > 0 {
					c.History++
				}
				for name := range p.Categories[cur] {
					names[name] = true
				}
			}
			for name := range names {
				c.Changes = append(c.Changes, Change{name, periods[0].Categories[cur][name], median(periods[1].Categories[cur][name], periods[2].Categories[cur][name], periods[3].Categories[cur][name])})
			}
			sort.Slice(c.Changes, func(i, j int) bool {
				a, b := c.Changes[i], c.Changes[j]
				if a.Current-a.Median == b.Current-b.Median {
					return a.Category < b.Category
				}
				return a.Current-a.Median > b.Current-b.Median
			})
			result.Pace[cur] = c
		}
	}
	return result, nil
}
func Today() plan.Date { return plan.DateOf(time.Now(), time.FixedZone("ICT", 7*3600)) }

// Comparison uses the same days of each month, excluding shorter-month tails.
type Comparison struct {
	Through, History int
	Current, Median  int64
	Changes          []Change
}
type Change struct {
	Category        string
	Current, Median int64
}

func median(a, b, c int64) int64 {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b = c
	}
	if a > b {
		return a
	}
	return b
}
