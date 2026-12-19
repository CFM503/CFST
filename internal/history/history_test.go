package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cfst/internal/ranking"
)

const (
	profile = "ws-up"
	ipA     = "192.0.2.1"
	ipB     = "192.0.2.2"
	ipC     = "192.0.2.3"
)

func writeRun(t *testing.T, root, dir string, data []byte) string {
	t.Helper()
	sub := filepath.Join(root, dir)
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "run.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func run(t *testing.T, root, dir, key string, at time.Time, rows ...ranking.Row) string {
	t.Helper()
	data, err := json.Marshal(struct {
		Profile string
		Started time.Time
		Ranking []ranking.Row
		Extra   string
	}{key, at.UTC(), rows, "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	return writeRun(t, root, dir, data)
}

func row(ip string, rate, p10 float64) ranking.Row {
	return ranking.Row{IP: ip, Rate: rate, P10: p10, Completed: 3}
}

func TestLoadLocalPeakAndMedians(t *testing.T) {
	root := t.TempDir()
	zone := time.FixedZone("UTC+8", 8*3600)
	at := time.Date(2026, 12, 18, 19, 0, 0, 0, zone)
	run(t, root, "one", profile, at.Add(-time.Minute), row(ipA, 40, 30), row(ipB, 15, 10))
	run(t, root, "two", profile, at, row(ipA, 5, 1), row(ipB, 21, 19))
	run(t, root, "three", profile, at.Add(5*time.Hour-time.Second), row(ipA, 7, 5), row(ipB, 23, 21))
	run(t, root, "four", profile, at.Add(5*time.Hour), row(ipA, 42, 32), row(ipB, 17, 12))
	run(t, root, "five", profile, at.Add(6*time.Hour), row(ipA, 48, 34), row(ipB, 16, 11))
	day := at.Add(24*time.Hour - time.Second)
	got, err := Load(root, profile, day)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].IP != ipA || got[0].Samples != 5 || got[0].PeakSamples != 2 ||
		got[0].Median != 40 || got[0].PeakMedian != 6 || got[0].P10 != 30 ||
		!got[0].LastSeen.Equal(at.Add(6*time.Hour)) {
		t.Fatalf("daytime history %+v", got)
	}
	got, err = Load(root, profile, day.Add(time.Second))
	if err != nil || len(got) != 2 || got[0].IP != ipB || got[0].PeakMedian != 22 {
		t.Fatalf("evening history %+v, err %v", got, err)
	}
}

func TestOutliersAndDuplicateRows(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	run(t, root, "earlier", profile, now.Add(-time.Hour), row(ipA, 400, 20), row(ipB, 28, 24))
	run(t, root, "newest", profile, now, row(ipA, 1, 0), row(ipB, 30, 28), row(ipC, 999, 999), row(ipC, 999, 999))
	got, err := Load(root, profile, now)
	if err != nil || len(got) != 3 || got[0].IP != ipB || got[0].Median != 29 || got[0].P10 != 26 ||
		got[1].IP != ipA || got[1].Median != 200.5 || got[2].IP != ipC || got[2].Samples != 1 {
		t.Fatalf("outlier or duplicate changed priority %+v, %v", got, err)
	}
}

func TestLatestValidSixtyByStartTime(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// The newest record sits in the middle of the directory ordering.
	for i := 0; i < 63; i++ {
		run(t, root, fmt.Sprintf("batch-%02d", (i+30)%63), profile, now.Add(-time.Duration(i)*time.Minute), row(ipA, float64(i+1), 0))
	}
	run(t, root, "empty", profile, now)
	run(t, root, "invalid", profile, now, row(ipB, -1, 0))
	run(t, root, "other-profile", "ws-down", now, row(ipC, 999, 999))
	got, err := Load(root, profile, now)
	if err != nil || len(got) != 1 || got[0].Median != 30.5 || got[0].Samples != 60 || !got[0].LastSeen.Equal(now) {
		t.Fatalf("bad history limit: %+v, %v", got, err)
	}
}

func TestReadOnlyValidBatches(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	valid := row(ipA, 10, 9)
	bad := row(ipC, 70, 60)
	bad.Failures = 1
	run(t, root, "valid", profile, now.Add(-7*24*time.Hour), valid, bad, row(ipB, 0, 0), row(ipC, 40, -1),
		row("not-an-ip", 50, 30), row("127.0.0.1", 50, 30), row("::1", 50, 30), row("10.0.0.1", 50, 30))
	run(t, root, "expired", profile, now.Add(-7*24*time.Hour-time.Nanosecond), row(ipC, 300, 200))
	run(t, root, "future", profile, now.Add(time.Nanosecond), row(ipC, 300, 200))
	run(t, root, "legacy", "", now, row(ipC, 300, 200))
	run(t, root, "cross", "WS-up", now, row(ipC, 300, 200))
	writeRun(t, root, "broken", []byte("{"))
	writeRun(t, root, "partial", []byte(`{"Profile":"ws-up","Started":"2026-12-19T09:00:00Z","Ranking":[{"IP":"192.0.2.3","Rate":10}]} trailing`))
	big := run(t, root, "oversized", profile, now, row(ipB, 99, 95))
	// Ensure rejection is due to size even for otherwise valid JSON.
	f, err := os.OpenFile(big, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	padding := make([]byte, maxBytes)
	for i := range padding {
		padding[i] = ' '
	}
	_, err = f.Write(padding)
	if e := f.Close(); e != nil {
		t.Fatal(e)
	}
	if err != nil {
		t.Fatal(err)
	}
	got, err := Load(root, profile, now)
	if err != nil || len(got) != 1 || got[0].IP != ipA || got[0].Samples != 1 || got[0].PeakMedian != 0 || got[0].PeakSamples != 0 {
		t.Fatalf("bad history leaked into results %+v, %v", got, err)
	}
	for _, cfg := range [][2]string{{root, ""}, {filepath.Join(root, "missing"), profile}} {
		if got, err := Load(cfg[0], cfg[1], now); err != nil || len(got) != 0 {
			t.Fatalf("non-empty history %+v, %v", got, err)
		}
	}
}

func TestIgnoreSymlinks(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	now := time.Now()
	target := run(t, other, "external", profile, now, row(ipA, 10, 8))
	link := filepath.Join(root, "symlink")
	if err := os.Symlink(other, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Dir(target), filepath.Join(root, "link-to-dir")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "link-to-file")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "run.json")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, link} {
		if got, err := Load(path, profile, now); err != nil || len(got) != 0 {
			t.Fatalf("followed link: %+v, %v", got, err)
		}
	}
}

func TestDeterministicTies(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	run(t, dir, "one", profile, now, row(ipC, 10, 1), row(ipB, 10, 8), row(ipA, 10, 8))
	got, err := Load(dir, profile, now)
	if err != nil || len(got) != 3 || got[0].IP != ipA || got[1].IP != ipB || got[2].IP != ipC {
		t.Fatalf("unexpected tie order %+v, err %v", got, err)
	}
}
