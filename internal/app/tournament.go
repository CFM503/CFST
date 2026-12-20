package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"cfst/internal/edge"
	"cfst/internal/measure"
	"cfst/internal/ranking"
	"cfst/internal/tunnel"
)

type attempt struct {
	IP                 string
	Round              int             // zero is the quick test
	Down, Up           *ranking.Sample `json:",omitempty"`
	BytesDown, BytesUp int64
	Failure            string        `json:",omitempty"`
	RetryAfter         time.Duration `json:"retry_after_ns,omitempty"`
}

func (o options) measureRound(ctx context.Context, ip string, round, seconds int) (a attempt) {
	a.IP, a.Round = ip, round
	for _, upload := range []bool{false, true} {
		if (upload && o.mode == "down") || (!upload && o.mode == "up") {
			continue
		}
		sample, n, err := o.transfer(ctx, ip, upload, seconds)
		if err != nil {
			var limit *measure.RateLimit
			if errors.As(err, &limit) {
				a.RetryAfter = limit.Wait
			}
			a.Failure = err.Error()
			return
		}
		if upload {
			a.Up, a.BytesUp = &sample, n
		} else {
			a.Down, a.BytesDown = &sample, n
		}
	}
	return
}

// Ending a timed GET cancels a still-active stream. Closing its GoWay
// session first prevents queued inbound frames from interfering with upload.
func (o options) transfer(ctx context.Context, ip string, upload bool, seconds int) (ranking.Sample, int64, error) {
	addr := net.JoinHostPort(ip, strconv.Itoa(o.edge.Port))
	session, err := tunnel.Start(ctx, o.client, addr)
	if err != nil {
		return ranking.Sample{}, 0, err
	}
	defer session.Close()
	u0, d0 := session.Bytes()
	if o.live != nil {
		stop := o.live.watch(ip, upload, session.Bytes)
		defer stop()
	}
	sample, n, err := o.target.Run(ctx, session.DialContext, upload, o.warm, seconds)
	if err != nil {
		return ranking.Sample{}, 0, err
	}
	u, d := session.Bytes()
	if n <= 0 || (upload && u-u0 < n) || (!upload && d-d0 < n) {
		return ranking.Sample{}, 0, errors.New("选定 IP 字节数不足，无法确认实际传输路径")
	}
	return sample, n, nil
}

type probeRound func(context.Context, string, int, int) attempt

func (o options) tournament(ctx context.Context, r *report, probe probeRound) error {
	return o.testCandidates(ctx, r, probe, edge.Discover)
}

func (o options) testCandidates(ctx context.Context, r *report, probe probeRound, discover discoverFunc) error {
	pool := edge.Select(r.Candidates, o.baseline, o.pool, o.preferred...)
	byIP := make(map[string]edge.Candidate, len(pool))
	for _, c := range pool {
		byIP[c.IP] = c
	}
	run := func(c edge.Candidate, round, seconds, index int, result *ranking.Result) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Printf("%-15s %-4s  ", c.IP, c.Colo)
		var a attempt
		for retries := 0; ; retries++ {
			o.live.begin(c, round, index, len(pool), o.rounds)
			a = probe(ctx, c.IP, round, seconds)
			r.Attempts = append(r.Attempts, a)
			if err := ctx.Err(); err != nil {
				return err
			}
			if a.RetryAfter <= 0 {
				break
			}
			if retries >= 2 || a.RetryAfter > 2*time.Minute {
				return fmt.Errorf("下载源持续限流，至少等待 %s 后重新测试，当前结果不排名", a.RetryAfter)
			}
			delay := max(a.RetryAfter, time.Duration(1<<retries)*5*time.Second)
			o.live.retry()
			fmt.Printf("测速源限流，等待 %s 后重测同一 IP… ", delay)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		o.live.finish(a)
		result.IP, result.Latency = c.IP, c.Latency
		if a.Failure != "" {
			result.Failures++
			fmt.Printf("未通过 · %s\n", a.Failure)
			return nil
		}
		if a.Down != nil {
			result.Down = append(result.Down, *a.Down)
			fmt.Printf("↓ %.2f (P10 %.2f)  ", a.Down.Rate, a.Down.P10)
		}
		if a.Up != nil {
			result.Up = append(result.Up, *a.Up)
			fmt.Printf("↑ %.2f (P10 %.2f)  ", a.Up.Rate, a.Up.P10)
		}
		fmt.Println("MiB/s")
		return nil
	}
	if len(pool) > o.top {
		fmt.Printf("串行快测 · 每方向 %ds，预热 %ds\n", o.quick, o.warm)
		quick := make([]ranking.Result, len(pool))
		split := len(pool) - min(o.reserve(), len(pool)-o.top)
		for i, c := range pool[:split] {
			if err := run(c, 0, o.quick, i, &quick[i]); err != nil {
				return err
			}
		}
		if split < len(pool) {
			leaders := ranking.Rank(quick[:split], o.mode, 1)
			extra, err := o.expand(ctx, r, leaders, len(pool)-split, discover)
			if err != nil {
				return err
			}
			copy(pool[split:], extra)
			for i := split; i < len(pool); i++ {
				c := pool[i]
				byIP[c.IP] = c
				if err := run(c, 0, o.quick, i, &quick[i]); err != nil {
					return err
				}
			}
		}
		ranked := ranking.Rank(quick, o.mode, 1)
		if len(ranked) == 0 {
			return errors.New("快测无有效数据，请检查 GoWay 密钥、加密方式及测速源")
		}
		pool = nil
		for _, row := range ranked {
			pool = append(pool, byIP[row.IP])
			if len(pool) == o.top {
				break
			}
		}
		// Keep a reachable baseline even after an unlucky quick test. Always
		// leave at least one slot for a challenger.
		if base, ok := byIP[o.baseline]; ok && o.top > 1 {
			included := false
			for _, c := range pool {
				included = included || c.IP == o.baseline
			}
			if !included {
				pool = append(pool[:min(len(pool), o.top-1)], base)
			}
		}
	}
	full := make([]ranking.Result, len(pool))
	for round := 1; round <= o.rounds; round++ {
		fmt.Printf("复测 %d/%d · 每方向 %ds，预热 %ds\n", round, o.rounds, o.duration, o.warm)
		for i := range pool {
			// Rotate the starting position to spread time-of-day drift.
			pos := (i + round - 1) % len(pool)
			if err := run(pool[pos], round, o.duration, i, &full[pos]); err != nil {
				return err
			}
		}
	}
	r.Ranking = ranking.Rank(full, o.mode, o.rounds)
	if len(r.Ranking) == 0 {
		return errors.New("没有候选完整通过复测，不生成推荐 IP")
	}
	return nil
}
