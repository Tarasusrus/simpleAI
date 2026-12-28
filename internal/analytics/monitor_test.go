package analytics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMonitoringBoundary(t *testing.T) {
	r := Report{Entries: []Entry{
		{ID: "private", Date: "2026-12-31", Kind: "income", Currency: "RUB", Minor: 100},
		{Date: "2027-01-01", Kind: "expense", Currency: "THB", Minor: 50},
		{Date: "2027-01-02", Kind: "expense", Currency: "THB", Minor: 999},
	}}
	s := Periods(r, time.Date(2026, 12, 31, 17, 0, 0, 0, time.UTC))
	if s.LastEntry != "2027-01-01" || s.Periods[0].Expenses["THB"] != 50 || s.Periods[1].Count != 2 || s.Periods[3].Count != 1 || s.Periods[7].Income["RUB"] != 100 {
		t.Fatal(s)
	}
	dir := t.TempDir()
	for range 2 {
		if err := archive(dir, s); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 9 || readStatus(dir) == nil {
		t.Fatal(err, len(files))
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil || strings.Contains(string(b), "private") {
			t.Fatal("unsafe report")
		}
	}
}
