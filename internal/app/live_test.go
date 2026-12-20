package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cfst/internal/edge"
	"cfst/internal/ranking"
)

func TestLiveTournament(t *testing.T) {
	var live liveProgress
	o := options{live: &live, baseline: "104.16.1.1", mode: "down", count: 5, pool: 3, top: 2, neighbors: 1, rounds: 2}
	r := report{Scanned: []string{o.baseline, "104.17.1.1", "104.18.1.1", "104.19.1.1"}}
	for _, ip := range r.Scanned[:3] {
		r.Candidates = append(r.Candidates, edge.Candidate{IP: ip, Colo: "SIN"})
	}
	live.discovery("handshake", 4)(4, 3)
	discover := func(_ context.Context, _ edge.Config, ips []string, progress func(int, int)) ([]edge.Candidate, error) {
		s := live.snapshot()
		if s.Stage != "expand" || s.Done != 0 || s.Total != 1 || s.IP != "" || s.Checked != 4 || s.Passed != 3 {
			t.Fatalf("unexpected expansion state: %+v", s)
		}
		progress(1, 1)
		return []edge.Candidate{{IP: ips[0], Colo: "SIN"}}, nil
	}
	quick, deep := 0, 0
	probe := func(_ context.Context, ip string, round, seconds int) attempt {
		s := live.snapshot()
		if s.IP != ip || s.Colo != "SIN" || s.Round != round {
			t.Fatalf("probe metadata mismatch: %+v", s)
		}
		if round == 0 {
			if s.Stage != "quick" || s.Done != quick || s.Total != 3 {
				t.Fatalf("unexpected quick progress: %+v", s)
			}
			quick++
		} else {
			if s.Stage != "deep" || s.Done != deep || s.Total != 4 {
				t.Fatalf("unexpected deep progress: %+v", s)
			}
			deep++
		}
		return attempt{IP: ip, Round: round, Down: &ranking.Sample{Rate: 7}}
	}
	if err := o.testCandidates(context.Background(), &r, probe, discover); err != nil {
		t.Fatal(err)
	}
	s := live.snapshot()
	if s.QuickDone != 3 || s.QuickTotal != 3 || s.Expanded != 1 || s.ExpandTotal != 1 {
		t.Fatalf("completed stages lost after switching to deep tests: %+v", s)
	}
	if s.Done != 4 || s.Checked != 5 || s.Passed != 4 || len(s.Latest) != 7 || s.Latest[0].IP != r.Attempts[6].IP || s.Latest[0].Down != 7 {
		t.Fatalf("unexpected final snapshot: %+v", s)
	}
}

func TestLiveWindow(t *testing.T) {
	var p liveProgress
	for i := 1; i <= 301; i++ {
		p.addPoint(livePoint{At: int64(i)})
	}
	for round := 1; round <= 25; round++ {
		p.begin(edge.Candidate{}, round, 0, 1, 25)
		p.finish(attempt{Failure: "private error"})
	}
	s := p.snapshot()
	if len(s.Points) != 300 || s.Points[0].At != 2 || len(s.Latest) != 24 || !s.Latest[0].Failed || s.Latest[23].Round != 2 {
		t.Fatal("wrong live window bounds")
	}
	s.Points[0].At = 0
	s.Latest[0].Round = 0
	if next := p.snapshot(); next.Points[0].At != 2 || next.Latest[0].Round != 25 {
		t.Fatal("snapshot aliases mutable buffers")
	}
}

func TestLiveTunnelSamples(t *testing.T) {
	var p liveProgress
	var down atomic.Int64
	counts := func() (int64, int64) { return 0, down.Load() }
	stop := p.watch("192.0.2.1", false, counts)
	down.Add(1 << 20)
	time.Sleep(time.Second)
	stop()
	first := p.snapshot()
	if len(first.Points) == 0 || first.Points[0].Rate <= 0 || first.Points[0].IP != "192.0.2.1" || first.Points[0].Direction != "down" {
		t.Fatalf("short download lost: %+v", first)
	}
	stop = p.watch("192.0.2.2", true, counts)
	down.Add(2 << 20)
	time.Sleep(time.Second)
	stop()
	points := p.snapshot().Points[len(first.Points):]
	if len(points) == 0 {
		t.Fatal("idle second lost")
	}
	for _, point := range points {
		if point.Direction != "up" || point.IP != "192.0.2.2" || point.Rate != 0 {
			t.Fatalf("misattributed sample: %+v", point)
		}
	}
}
