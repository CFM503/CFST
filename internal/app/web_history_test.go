package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cfst/internal/edge"
	"cfst/internal/ranking"
)

func saveWebRun(t *testing.T, root, id string, r report, best string) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if best != "" {
		if err := os.WriteFile(filepath.Join(dir, "best.txt"), []byte(best), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestWebHistoryBatches(t *testing.T) {
	root := t.TempDir()
	const first, second = "192.0.2.7", "192.0.2.9"
	const best = "-up wss://192.0.2.7:8443/ws -fakehost gateway.example"
	r := report{
		Mode: "down", Source: "tunnel+download.example", Baseline: second, Rounds: 3,
		Candidates: []edge.Candidate{{IP: first, Colo: "SIN"}, {IP: second, Colo: "LAX"}},
		Ranking: []ranking.Row{
			{IP: first, Completed: 3, Rate: 10, P10: 9, Down: ranking.Sample{Rate: 10}},
			{IP: second, Completed: 3, Rate: 10.1, Stalls: 1, Latency: 27 * time.Millisecond},
			{IP: "192.0.2.8 -k secret", Completed: 3, Rate: 14},
			{IP: "192.0.2.10", Completed: 2, Rate: 15},
		},
		Attempts: []attempt{
			{IP: second, Down: &ranking.Sample{Rate: 9}},
			{IP: first, Failure: "secret", Down: &ranking.Sample{Rate: 8}},
			{IP: first, Round: 1, Down: &ranking.Sample{Rate: 10}},
		},
	}
	// v3 has no Started or Scanned fields. The directory provides its date.
	at := time.Date(2026, 12, 20, 9, 15, 0, 0, time.Local)
	saveWebRun(t, root, "20261220-091500-1", r, best)
	r.Started, r.Scanned, r.Profile = at.Add(time.Minute), []string{first, second, "192.0.2.8"}, "secret"
	saveWebRun(t, root, "20261220-091600-2", r, best+" -k secret")
	r.Started = at.Add(2 * time.Minute)
	saveWebRun(t, root, "20261220-091700-3", r, strings.Replace(best, first, second, 1))
	r.Ranking = nil
	saveWebRun(t, root, "20261220-091800-4", r, "")
	got, err := webHistory(root)
	if err != nil || len(got) != 3 {
		t.Fatalf("unexpected batches %+v, %v", got, err)
	}
	old := got[2]
	if !old.Started.Equal(at) || old.Checked != 0 || old.Passed != 2 || got[1].Checked != 3 || len(old.Rows) != 2 ||
		old.Rows[0].Params != best || old.Rows[1].Params != strings.Replace(best, first, second, 1) ||
		old.Rows[1].Colo != "LAX" || old.Rows[1].Handshake != 27 || old.Rows[1].Stalls != 1 {
		t.Fatalf("old ranking or connection changed: %+v", old)
	}
	if len(old.Trend) != 2 || old.Trend[0].Down != 9 || old.Trend[1].Round != 1 || old.Trend[1].Up != 0 {
		t.Fatalf("unexpected trend %+v", old.Trend)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "secret") || got[0].Rows[0].Params != "" || got[1].Rows[0].Params != "" {
		t.Fatal("private data or unverified parameters in history")
	}
}

func TestWebHistoryBounds(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)
	r := report{Mode: "both", Source: "vps", Baseline: "192.0.2.3",
		Ranking: []ranking.Row{{IP: "192.0.2.3", Rate: 25, Completed: 3}}}
	for i := 0; i < 61; i++ {
		r.Started = at.Add(time.Duration(i) * time.Minute)
		saveWebRun(t, root, r.Started.Format("20060102-150405")+"-1", r, "")
	}
	r.Started = at.Add(2 * time.Hour)
	saveWebRun(t, root, "0-imported", r, "")
	got, err := webHistory(root)
	if err != nil || len(got) != 60 || !got[0].Started.Equal(r.Started) || !got[59].Started.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("incorrect history order or limit, %d batches, %v", len(got), err)
	}
	for i := 1; i <= 301; i++ {
		r.Attempts = append(r.Attempts, attempt{IP: r.Baseline, Down: &ranking.Sample{Rate: float64(i)}, Up: &ranking.Sample{Rate: 5}})
	}
	r.Attempts = append(r.Attempts, attempt{IP: r.Baseline, Down: &ranking.Sample{Rate: 99}})
	if trend := webMeasurements(r); len(trend) != 300 || trend[0].Down != 2 || trend[299].Down != 301 || trend[299].Up != 5 {
		t.Fatal("incomplete or out-of-order measurements")
	}
}

func TestWebHistoryIgnoresLinks(t *testing.T) {
	root := t.TempDir()
	r := report{Mode: "down", Source: "vps", Baseline: "192.0.2.3", Started: time.Now(),
		Ranking: []ranking.Row{{IP: "192.0.2.3", Rate: 25, Completed: 3}}}
	other := saveWebRun(t, t.TempDir(), "outside", r, "-up ws://192.0.2.3:2052/ -fakehost outside.example")
	if err := os.Symlink(other, filepath.Join(root, "dir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dir := saveWebRun(t, root, "local", r, "")
	if err := os.Symlink(filepath.Join(other, "best.txt"), filepath.Join(dir, "best.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "linked"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "run.json"), filepath.Join(root, "linked", "run.json")); err != nil {
		t.Fatal(err)
	}
	got, err := webHistory(root)
	if err != nil || len(got) != 1 || got[0].ID != "local" || got[0].Rows[0].Params != "" {
		t.Fatalf("followed link in history %+v, %v", got, err)
	}
}
