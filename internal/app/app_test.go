package app

import (
	"context"
	"encoding/csv"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cfst/internal/edge"
	"cfst/internal/measure"
	"cfst/internal/ranking"
)

func TestPickDefaultsAndKey(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	settings := localSettings{Up: "ws://192.0.2.1:2052", FakeHost: "gateway.example", Binary: bin}
	t.Setenv("CFST_GOWAY_KEY", "test-only")
	o, err := parseOptions(false, nil, settings)
	if err != nil {
		t.Fatal(err)
	}
	if o.edge.TLS || o.client.TLS || o.client.Path != "/" || o.client.FakeHost != settings.FakeHost || o.edge.Port != 2052 || o.client.Key != "test-only" || o.mode != "down" || o.target.URL != externalDownload {
		t.Fatal("unexpected default profile")
	}
	if o.count != 128 || o.pool != 24 || o.neighbors != 6 || o.reserve() != 6 || o.top != 6 {
		t.Fatalf("unexpected defaults: max=%d pool=%d neighbors=%d reserved=%d top=%d", o.count, o.pool, o.neighbors, o.reserve(), o.top)
	}
	if o.quick != 3 || o.rounds != 3 || o.warm != 2 || o.duration != 10 {
		t.Fatal("unexpected measurement timing")
	}
	key := filepath.Join(t.TempDir(), "key")
	if err = os.WriteFile(key, []byte("\ufeffanother-test\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o, err = parseOptions(false, []string{"-key-file", key, "-origin", "127.0.0.1:18443", "-up", "wss://192.0.2.2:8443/tunnel", "-cipher", "aead"}, settings)
	if err != nil || !o.client.TLS || !o.edge.TLS || o.mode != "both" || !o.client.AllowLocal || o.target.URL != "" || o.client.Key != "another-test" || o.edge.Path != "/tunnel" || o.client.Path != "/tunnel" {
		t.Fatal("wrong origin settings", err)
	}
	for _, bad := range [][]string{
		{"-mode", "up"}, {"-origin", "host:port"}, {"-origin", "192.0.2.1:80", "-url", "https://example.org/a"}, {"-url", "http://example.org"},
		{"-up", "ws://192.0.2.1:2052/path?q=s"}, {"-up", "ws://host:2052"}, {"-fakehost", "abc\r\nBad: host"},
		{"-rounds", "0"}, {"-warmup", "-2"}, {"-dt", "9999999"}, {"-qd", "0"}, {"-top", "0"}, {"-timeout", "0"},
		{"-key-file", key, "-open"}, {"-cipher", "aead", "-open"},
	} {
		if _, err := parseOptions(false, bad, settings); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if Run(context.Background(), []string{"legacy"}) == nil {
		t.Fatal("legacy command dispatched to network")
	}
}

func TestSavedComparisonIsScoped(t *testing.T) {
	settings := localSettings{Up: "ws://192.0.2.1:2052", FakeHost: "example.com", Compare: "192.0.2.2"}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, settings.Compare},
		{[]string{"-max", "1"}, ""},
		{[]string{"-f", "ips.txt"}, ""},
		{[]string{"-up", "ws://192.0.2.3:2052"}, ""},
		{[]string{"-fakehost", "another.example.com", "-compare", "192.0.2.4"}, "192.0.2.4"},
	} {
		got, err := parseOptions(true, tt.args, settings)
		if err != nil || got.compareIP != tt.want {
			t.Fatalf("args %v: comparison %q, error %v", tt.args, got.compareIP, err)
		}
	}
}

func TestTournamentKeepsBaselineAndTestsAllRounds(t *testing.T) {
	o := options{baseline: "192.0.2.1", pool: 4, mode: "down", top: 3, quick: 3, duration: 10, rounds: 3}
	r := report{Mode: o.mode, Source: "tunnel+test"}
	rates := map[string]float64{o.baseline: 8, "192.0.2.2": 100, "192.0.2.3": 40, "192.0.2.4": 23}
	for ip := range rates {
		r.Candidates = append(r.Candidates, edge.Candidate{IP: ip, Colo: "XYZ"})
	}
	order := make(map[int][]string)
	probe := func(ctx context.Context, ip string, round, seconds int) attempt {
		order[round] = append(order[round], ip)
		if round == 0 && seconds != 3 || round > 0 && seconds != 10 {
			t.Errorf("unexpected duration %d", seconds)
		}
		a := attempt{IP: ip, Round: round, Down: &ranking.Sample{Rate: rates[ip], P10: rates[ip]}}
		if ip == "192.0.2.2" && round == 2 {
			a.Failure = "lost connection"
			a.Down = nil
		}
		return a
	}
	if err := o.tournament(context.Background(), &r, probe); err != nil {
		t.Fatal(err)
	}
	if len(r.Ranking) != 2 || r.Ranking[0].IP != "192.0.2.3" || r.Ranking[1].IP != o.baseline || len(order[0]) != 4 || len(r.Attempts) != 13 {
		t.Fatalf("unexpected results %+v", r)
	}
	for i := 1; i <= 3; i++ {
		if len(order[i]) != 3 || slices.Contains(order[i], "192.0.2.4") || !slices.Contains(order[i], o.baseline) || (i > 1 && order[i][0] == order[i-1][0]) {
			t.Errorf("unbalanced rounds: %v", order)
		}
	}
	o.edge = edge.Config{Port: 2052, Path: "/test", FakeHost: "example.com"}
	o.client.Key = "never-export-this"
	dir := t.TempDir()
	if err := o.export(dir, r); err != nil {
		t.Fatal(err)
	}
	best, err := os.ReadFile(filepath.Join(dir, "best.txt"))
	if err != nil || string(best) != "-up ws://192.0.2.3:2052/test -fakehost example.com\n" {
		t.Fatal("incorrect best.txt", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "ranking.csv"))
	if err != nil || strings.Contains(string(b), o.client.Key) {
		t.Fatal("unexpected CSV content")
	}
	records, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil || len(records) != 3 || records[1][1] != "192.0.2.3" || records[2][1] != o.baseline {
		t.Fatal("ranking order", err)
	}
}

func TestNoWinnerOnFailureOrCancellation(t *testing.T) {
	o := options{baseline: "192.0.2.1", pool: 1, top: 1, rounds: 1, mode: "down"}
	r := report{Candidates: []edge.Candidate{{IP: o.baseline}}}
	fail := func(context.Context, string, int, int) attempt { return attempt{Failure: "failed"} }
	if err := o.tournament(context.Background(), &r, fail); err == nil || len(r.Ranking) > 0 {
		t.Fatal("ranked failed probe")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := o.tournament(ctx, &r, fail); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel ignored")
	}
}

func TestStopOnSourceLimit(t *testing.T) {
	o := options{baseline: "192.0.2.1", pool: 1, top: 1, rounds: 3, mode: "down"}
	r := report{Candidates: []edge.Candidate{{IP: o.baseline}}}
	err := o.tournament(context.Background(), &r, func(context.Context, string, int, int) attempt {
		return attempt{Failure: "HTTP 429", RetryAfter: time.Hour}
	})
	if err == nil || len(r.Ranking) > 0 || len(r.Attempts) != 1 {
		t.Fatal("ignored Retry-After")
	}
}

// Both GoWay processes and the target are on loopback. This checks the
// selector's byte accounting as well as authenticated transport and receipts.
func TestPickGoWayOrigin(t *testing.T) {
	bin := os.Getenv("CFST_TEST_GOWAY")
	if bin == "" {
		t.Skip("CFST_TEST_GOWAY is not set")
	}
	h, err := measure.Handler()
	if err != nil {
		t.Fatal(err)
	}
	origin := httptest.NewServer(h)
	defer origin.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("CFST_GOWAY_KEY", "loopback-only")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	server := exec.CommandContext(ctx, bin, "-p", addr, "-k", "loopback-only", "-no-server-block-local", "-log", "ERROR")
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); server.Wait() }()
	o, err := parseOptions(false, []string{"-max", "1", "-rounds", "1", "-warmup", "0", "-dt", "2", "-out", t.TempDir()}, localSettings{
		Up: "ws://" + addr, FakeHost: "localhost", Binary: bin, Origin: origin.Listener.Addr().String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := o.run(ctx); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(o.out, "*", "run.json"))
	if len(files) != 1 {
		t.Fatal("missing report")
	}
	b, err := os.ReadFile(files[0])
	if err != nil || strings.Contains(string(b), "loopback-only") || !strings.Contains(string(b), "BytesUp") {
		t.Fatal("invalid report", err)
	}
}
