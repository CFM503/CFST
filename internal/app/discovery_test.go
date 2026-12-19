package app

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cfst/internal/edge"
	"cfst/internal/history"
	"cfst/internal/ranking"
)

func TestHistorySeparationAndPriority(t *testing.T) {
	o := options{baseline: "104.16.0.2", compareIP: "104.16.2.3", count: 96, mode: "down", useHistory: true}
	o.edge.FakeHost = "one.example"
	o.target.URL = externalDownload
	prev := o.profile()
	o.client.Key = "other-key"
	o.baseline = "104.16.0.3"
	if o.profile() != prev {
		t.Fatal("baseline or key entered profile")
	}
	o.edge.TLS = true
	if o.profile() == prev {
		t.Fatal("mixed WS and WSS measurements")
	}
	o.edge.TLS = false
	o.mode = "up"
	if o.profile() == prev {
		t.Fatal("mixed directions")
	}
	h := []history.Entry{{IP: "127.0.0.1"}, {IP: o.baseline}, {IP: o.compareIP}, {IP: "192.0.2.1"}, {IP: "104.18.3.5"}, {IP: "104.19.4.8"}, {IP: "104.20.1.1"}}
	if got := o.preferences(h); !slices.Equal(got, []string{o.compareIP, "104.18.3.5", "104.19.4.8"}) {
		t.Fatalf("unexpected picks: %v", got)
	}
	o.file = "list"
	o.compareIP = ""
	if len(o.preferences(h)) != 0 {
		t.Fatal("mixed history with explicit file")
	}
}

func TestHotPrefixBudget(t *testing.T) {
	for _, ok := range []bool{true, false} {
		o := options{baseline: "104.16.3.1", mode: "down", count: 10, pool: 6, top: 2, neighbors: 2, rounds: 2, quick: 2, duration: 4}
		r := report{}
		for _, ip := range []string{o.baseline, "104.17.1.1", "104.18.1.1", "104.19.1.1", "104.20.1.1", "104.21.1.1", "104.22.1.1", "104.23.1.1"} {
			r.Scanned = append(r.Scanned, ip)
			r.Candidates = append(r.Candidates, edge.Candidate{IP: ip})
		}
		var extra []string
		discover := func(_ context.Context, _ edge.Config, ips []string, _ func(int, int)) ([]edge.Candidate, error) {
			if len(ips) != 2 {
				t.Fatalf("expected 2 adjacent samples, got %v", ips)
			}
			extra = ips
			if !ok {
				return nil, os.ErrDeadlineExceeded
			}
			return []edge.Candidate{{IP: ips[0]}, {IP: ips[1]}}, nil
		}
		probe := func(_ context.Context, ip string, round, seconds int) attempt {
			speed := 1.0
			if ip == o.baseline {
				speed = 5
			}
			if slices.Contains(extra, ip) {
				speed = 20
			}
			return attempt{IP: ip, Round: round, Down: &ranking.Sample{Rate: speed, P10: speed}}
		}
		if err := o.testCandidates(context.Background(), &r, probe, discover); err != nil {
			t.Fatal(err)
		}
		if len(r.Scanned) != o.count || len(r.Attempts) != o.pool+o.top*o.rounds {
			t.Fatalf("budget exceeded or lost: %v", r)
		}
		if slices.Contains(extra, r.Ranking[0].IP) != ok {
			t.Fatal("winner did not reflect measured rates")
		}
		seen := map[string]bool{}
		for _, a := range r.Attempts[:o.pool] {
			if seen[a.IP] || !candidatesIn(r.Candidates, a.IP) {
				t.Fatal("duplicate or unverified quick candidate", a.IP)
			}
			seen[a.IP] = true
		}
		if !netip.MustParsePrefix("104.16.0.0/20").Contains(netip.MustParseAddr(extra[0])) {
			t.Fatalf("wrong group %v", extra)
		}
		o.file = "explicit"
		if o.reserve() != 0 {
			t.Fatal("expanded explicit file")
		}
	}
}

func candidatesIn(nodes []edge.Candidate, ip string) bool {
	for _, item := range nodes {
		if item.IP == ip {
			return true
		}
	}
	return false
}

func TestReportFromOlderBatch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "20261220-120400-3")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(dir, "run.json")
	json := `{"Baseline":"192.0.2.1","Mode":"down","Source":"tunnel+test.example","Ranking":[{"IP":"192.0.2.1","Rate":12.2,"P10":11,"Completed":3}]}`
	if err := os.WriteFile(run, []byte(json), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := "-up ws://192.0.2.1:2052/ -fakehost gateway.example"
	for _, suffix := range []string{"", " -k never-in-report"} {
		if err := os.WriteFile(filepath.Join(dir, "best.txt"), []byte(cmd+suffix), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), []string{"report", run}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "report.html"))
		if err != nil || !strings.Contains(string(b), "192.0.2.1") || strings.Contains(string(b), "never-in-report") || (suffix == "" && !strings.Contains(string(b), "gateway.example")) {
			t.Fatal("invalid HTML report", err)
		}
	}
}
