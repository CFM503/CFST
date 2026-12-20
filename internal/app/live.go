package app

import (
	"sync"
	"time"

	"cfst/internal/edge"
)

// Only web runs attach a liveProgress. It contains no credentials, command
// lines or raw failure messages, and never participates in ranking.
type liveProgress struct {
	mu    sync.Mutex
	state liveSnapshot
}

type liveSnapshot struct {
	Stage                 string
	Done, Total           int
	Checked, Passed       int
	QuickDone, QuickTotal int
	Expanded, ExpandTotal int
	IP, Colo              string
	Round                 int
	Direction             string
	Points                []livePoint
	Latest                []liveResult
}

type livePoint struct {
	At            int64 // Unix milliseconds at the start of the interval
	Rate          float64
	Direction, IP string
}

type liveResult struct {
	IP, Colo string
	Round    int
	Down, Up float64
	Failed   bool
}

func (p *liveProgress) snapshot() liveSnapshot {
	if p == nil {
		return liveSnapshot{Points: []livePoint{}, Latest: []liveResult{}}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.state
	s.Points = append([]livePoint{}, s.Points...)
	s.Latest = append([]liveResult{}, s.Latest...)
	return s
}

// edge.Discover starts its counters at zero on each pass. Carry the first
// pass forward when checking neighboring IPs after the initial quick tests.
func (p *liveProgress) discovery(stage string, total int) func(int, int) {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	checked, passed := p.state.Checked, p.state.Passed
	p.state.Stage, p.state.Done, p.state.Total = stage, 0, total
	if stage == "expand" {
		p.state.ExpandTotal = total
	}
	p.state.IP, p.state.Colo, p.state.Direction = "", "", ""
	p.state.Round = 0
	p.mu.Unlock()
	return func(n, ok int) {
		p.mu.Lock()
		p.state.Done = n
		p.state.Checked, p.state.Passed = checked+n, passed+ok
		if stage == "expand" {
			p.state.Expanded = n
		}
		p.mu.Unlock()
	}
}

func (p *liveProgress) begin(c edge.Candidate, round, index, size, rounds int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.IP, p.state.Colo, p.state.Round = c.IP, c.Colo, round
	p.state.Direction = ""
	p.state.Stage, p.state.Done, p.state.Total = "quick", index, size
	if round > 0 {
		p.state.Stage = "deep"
		p.state.Done += (round - 1) * size
		p.state.Total *= rounds
	} else {
		p.state.QuickTotal = size
	}
}

func (p *liveProgress) retry() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.state.Stage = "retry"
	p.mu.Unlock()
}

func (p *liveProgress) finish(a attempt) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Done++
	if a.Round == 0 {
		p.state.QuickDone = p.state.Done
	}
	row := liveResult{IP: p.state.IP, Colo: p.state.Colo, Round: p.state.Round, Failed: a.Failure != ""}
	if a.Down != nil {
		row.Down = a.Down.Rate
	}
	if a.Up != nil {
		row.Up = a.Up.Rate
	}
	p.state.Latest = append([]liveResult{row}, p.state.Latest[:min(23, len(p.state.Latest))]...)
}

// Sample the pinned tunnel's cumulative TCP payload independently of reads
// so a stalled transfer also emits zeroes. Includes warmup and framing.
func (p *liveProgress) watch(ip string, upload bool, readBytes func() (int64, int64)) func() {
	direction := "down"
	if upload {
		direction = "up"
	}
	p.mu.Lock()
	p.state.Direction = direction
	p.mu.Unlock()

	count := func() int64 {
		up, down := readBytes()
		if upload {
			return up
		}
		return down
	}
	start, previous := time.Now(), count()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			final := false
			select {
			case <-ticker.C:
			case <-stop:
				final = true
			}
			now, current := time.Now(), count()
			// Retain the last second even if stop wins the race with a
			// timer tick. Avoid extrapolating tiny tails into spikes.
			if elapsed := now.Sub(start); elapsed >= 500*time.Millisecond {
				rate := float64(current-previous) / (1 << 20) / elapsed.Seconds()
				p.addPoint(livePoint{At: start.UnixMilli(), Rate: rate, Direction: direction, IP: ip})
				start, previous = now, current
			}
			if final {
				return
			}
		}
	}()
	return func() {
		close(stop)
		<-done // Join before the next IP or the opposite direction starts.
		p.mu.Lock()
		p.state.Direction = ""
		p.mu.Unlock()
	}
}

func (p *liveProgress) addPoint(point livePoint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Points = append(p.state.Points, point)
	if len(p.state.Points) > 300 {
		p.state.Points = p.state.Points[1:]
	}
}
