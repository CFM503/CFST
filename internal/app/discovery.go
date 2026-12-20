package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"cfst/internal/candidates"
	"cfst/internal/edge"
	"cfst/internal/history"
	"cfst/internal/ranking"
)

// Compare history across IPs of the same deployment, but never mix origin
// and external-source measurements. No key, raw URL or path is persisted.
func (o options) profile() string {
	b, _ := json.Marshal([]any{o.edge.FakeHost, o.edge.TLS, o.edge.Port, o.edge.Path,
		o.client.Cipher, o.client.NoMux, o.client.MuxWindow, o.target.Origin, o.target.URL, o.mode})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Reserve rather than add slots. With an explicit file or a tiny budget,
// every candidate comes from the original selection.
func (o options) reserve() int {
	if o.check || o.file != "" || o.pool == 0 || o.count == 0 || o.count <= o.pool || o.top >= o.pool {
		return 0
	}
	return min(o.neighbors, o.pool/3, o.pool-o.top, o.count-o.pool)
}

func (o options) preferences(past []history.Entry) []string {
	var preferred []string
	if o.compareIP != "" {
		preferred = append(preferred, o.compareIP)
	}
	if o.file != "" || o.count == 1 || !o.useHistory {
		return preferred
	}
	saved := 0
	for _, item := range past {
		if item.IP == o.baseline || item.IP == o.compareIP || !candidates.InRanges(item.IP) {
			continue
		}
		preferred = append(preferred, item.IP)
		saved++
		if saved == 2 {
			break
		}
	}
	return preferred
}

func (o options) run(ctx context.Context) error {
	start := time.Now()
	profile := o.profile()
	var past []history.Entry
	if o.useHistory && o.file == "" && o.count != 1 && !o.check {
		var err error
		past, err = history.Load(o.out, profile, start)
		if err != nil {
			return fmt.Errorf("读取历史记录: %w", err)
		}
		if len(past) > 12 {
			past = past[:12]
		}
	}
	o.preferred = o.preferences(past)
	ranges := append(append([]string{}, o.preferred...), candidates.Ranges...)
	reserved := o.reserve()
	ips, err := candidates.Generate(ranges, o.baseline, o.file, o.count-reserved, o.seed)
	if err != nil {
		return err
	}
	fmt.Printf("CFST %s  |  %s  |  %d 个候选  |  seed %d\n", Version, o.up(o.baseline), len(ips)+reserved, o.seed)
	if !o.check {
		pool := len(ips) + reserved
		if o.pool > 0 {
			pool = min(pool, o.pool)
		}
		top := min(pool, o.top)
		seconds := top * o.rounds * (o.duration + o.warm)
		if pool > top {
			seconds += pool * (o.quick + o.warm)
		}
		if o.mode == "both" {
			seconds *= 2
		}
		fmt.Printf("并发握手 %d，串行测速最多 %d 个，深测 %d 个 × %d 轮 × %ds，预热 %ds。\n", o.edge.Concurrency, pool, top, o.rounds, o.duration, o.warm)
		fmt.Printf("满额传输 %d 秒（另计连接和重试），若均速 30 MiB/s 则约 %.1f GiB。按 Ctrl+C 停止。\n", seconds, float64(seconds)*30/1024)
	}
	progress := o.live.discovery("handshake", len(ips))
	nodes, err := edge.Discover(ctx, o.edge, ips, func(n, ok int) {
		if progress != nil {
			progress(n, ok)
		}
		if n%16 == 0 || n == len(ips) {
			fmt.Printf("握手 %d/%d，通过 %d\n", n, len(ips), ok)
		}
	})
	if err != nil {
		return err
	}
	if o.check {
		for _, n := range edge.Select(nodes, o.baseline, 0) {
			fmt.Printf("%-15s  %-4s  %6d ms\n", n.IP, n.Colo, n.Latency.Milliseconds())
		}
		fmt.Println("仅 WebSocket 握手通过，未验证 GoWay 认证或吞吐。")
		return nil
	}

	r := report{Started: start, Profile: profile, Mode: o.mode, Baseline: o.baseline, Seed: o.seed,
		Seconds: o.duration, QuickSeconds: o.quick, Warmup: o.warm, Rounds: o.rounds,
		History: past, Scanned: ips, Candidates: nodes}
	return o.compare(ctx, r)
}

// The additional candidates must pass the same upgrade and throughput tests.
// Empty or failing groups simply leave their slots to the original shortlist.
func (o options) expand(ctx context.Context, r *report, ranked []ranking.Row, slots int, discover discoverFunc) ([]edge.Candidate, error) {
	if slots <= 0 || len(ranked) == 0 {
		return nil, nil
	}
	leaders := []string{ranked[0].IP}
	if len(ranked) > 1 {
		leaders = append(leaders, ranked[1].IP)
	}
	ips, err := candidates.Neighbors(candidates.Ranges, leaders, r.Scanned, slots, o.seed+1)
	if err != nil || len(ips) == 0 {
		return nil, err
	}
	r.Scanned = append(r.Scanned, ips...)
	fmt.Printf("按快测结果复查高速 /20 网段，增加 %d 个握手候选。\n", len(ips))
	nodes, err := discover(ctx, o.edge, ips, o.live.discovery("expand", len(ips)))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		fmt.Println("同段握手未通过，使用原候选补足快测。")
		return nil, nil
	}
	nodes = edge.Select(nodes, "", slots)
	r.Candidates = append(r.Candidates, nodes...)
	return nodes, nil
}

type discoverFunc func(context.Context, edge.Config, []string, func(int, int)) ([]edge.Candidate, error)
