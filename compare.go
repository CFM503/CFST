package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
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
type report struct {
	Source, Mode, Baseline                string
	Seed                                  int64
	Seconds, QuickSeconds, Warmup, Rounds int
	Candidates                            []edge.Candidate
	Attempts                              []attempt
	Ranking                               []ranking.Row
}

func (o options) measureRound(ctx context.Context, ip string, round, seconds int) (a attempt) {
	a.IP, a.Round = ip, round
	addr := net.JoinHostPort(ip, strconv.Itoa(o.edge.Port))
	// Start a fresh client each round to avoid reusing multiplexed connections
	// across edges. Only the GoWay SOCKS dialer can reach the test origin.
	session, err := tunnel.Start(ctx, o.client, addr)
	if err != nil {
		a.Failure = err.Error()
		return
	}
	defer session.Close()
	for _, upload := range []bool{false, true} {
		if (upload && o.mode == "down") || (!upload && o.mode == "up") {
			continue
		}
		u0, d0 := session.Bytes()
		sample, n, err := o.target.Run(ctx, session.DialContext, upload, o.warm, seconds)
		if err != nil {
			var limit *measure.RateLimit
			if errors.As(err, &limit) {
				a.RetryAfter = limit.Wait
			}
			a.Failure = err.Error()
			return
		}
		u, d := session.Bytes()
		if n <= 0 || (upload && u-u0 < n) || (!upload && d-d0 < n) {
			a.Failure = "选定 IP 字节数不足，无法确认实际传输路径"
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

type probeRound func(context.Context, string, int, int) attempt

func (o options) tournament(ctx context.Context, r *report, probe probeRound) error {
	pool := edge.Select(r.Candidates, o.baseline, o.pool, o.compareIP)
	byIP := make(map[string]edge.Candidate, len(pool))
	for _, c := range pool {
		byIP[c.IP] = c
	}
	run := func(c edge.Candidate, round, seconds int, result *ranking.Result) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Printf("%-15s %-4s  ", c.IP, c.Colo)
		var a attempt
		for retries := 0; ; retries++ {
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
			fmt.Printf("测速源限流，等待 %s 后重测同一 IP… ", delay)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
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
		for i, c := range pool {
			if err := run(c, 0, o.quick, &quick[i]); err != nil {
				return err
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
			if err := run(pool[pos], round, o.duration, &full[pos]); err != nil {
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

func (o options) compare(ctx context.Context, nodes []edge.Candidate) error {
	source := "vps"
	if o.target.Origin == "" {
		u, _ := url.Parse(o.target.URL)
		source = "tunnel+" + u.Hostname()
		fmt.Printf("GoWay 隧道下载 · 路径包含 VPS → %s，受出口到下载源影响。\n", u.Hostname())
	} else {
		fmt.Printf("GoWay 隧道 → VPS 测速服务 · %s\n", o.mode)
	}
	if err := os.MkdirAll(o.out, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(o.out, time.Now().Format("20060102-150405-"))
	if err != nil {
		return err
	}
	r := report{Source: source, Mode: o.mode, Baseline: o.baseline, Seed: o.seed, Seconds: o.duration,
		QuickSeconds: o.quick, Warmup: o.warm, Rounds: o.rounds, Candidates: nodes}
	problem := o.tournament(ctx, &r, o.measureRound)
	fmt.Println("本次结果目录", dir)
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "run.json"), raw, 0600); err != nil {
		return err
	}
	if problem != nil {
		return problem
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return o.export(dir, r)
}

func value(s *ranking.Sample) string {
	if s == nil || s.Rate == 0 {
		return ""
	}
	return fmt.Sprintf("%.3f", s.Rate)
}

func (o options) export(dir string, r report) error {
	if len(r.Ranking) == 0 {
		return errors.New("无推荐结果")
	}
	f, err := os.Create(filepath.Join(dir, "ranking.csv"))
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err = w.Write([]string{"Rank", "IP", "Colo", "Source", "Mode", "Rate_MiB_s", "P10_MiB_s", "Down_MiB_s", "Up_MiB_s", "Stall_seconds", "Handshake_ms", "Rounds", "Baseline"}); err != nil {
		return err
	}
	colos := map[string]string{}
	for _, c := range r.Candidates {
		colos[c.IP] = c.Colo
	}
	fmt.Println("排名  IP               机房    速率     P10    断流    (MiB/s)")
	for i, row := range r.Ranking {
		base := row.IP == o.baseline
		marker := ""
		if base {
			marker = " 原用"
		}
		fmt.Printf("%3d   %-15s  %-4s %7.2f %7.2f %5ds%s\n", i+1, row.IP, colos[row.IP], row.Rate, row.P10, row.Stalls, marker)
		err = w.Write([]string{strconv.Itoa(i + 1), row.IP, colos[row.IP], r.Source, r.Mode,
			fmt.Sprintf("%.3f", row.Rate), fmt.Sprintf("%.3f", row.P10), value(&row.Down), value(&row.Up),
			strconv.Itoa(row.Stalls), strconv.FormatInt(row.Latency.Milliseconds(), 10), strconv.Itoa(row.Completed), strconv.FormatBool(base)})
		if err != nil {
			return err
		}
	}
	w.Flush()
	if err = w.Error(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	best := r.Ranking[0]
	if len(r.Candidates) == 1 {
		fmt.Println("只有一个候选通过握手，本次仅供基线参考。")
	}
	line := fmt.Sprintf("-up %s -fakehost %s", o.up(best.IP), o.edge.FakeHost)
	fmt.Println("GoWay 连接参数（保留原密钥和其他设置）", line)
	return os.WriteFile(filepath.Join(dir, "best.txt"), []byte(line+"\n"), 0600)
}
