// Package ranking 按 GoWay 隧道的实测吞吐量排列候选 IP。
package ranking

import (
	"math"
	"sort"
	"time"
)

// Sample 记录一个方向的平均速率、秒级速率 P10（MiB/s）和断流秒数。
type Sample struct {
	Rate, P10 float64
	Stalls    int
}

// Result 保存同一 IP 的多轮测试。未测试的方向可留空。
type Result struct {
	IP       string
	Latency  time.Duration
	Down, Up []Sample
	Failures int
}

// Row 中各方向的 Rate 和 P10 为多轮中位数，Stalls 为各轮断流秒数之和。
type Row struct {
	IP                          string
	Latency                     time.Duration
	Down, Up                    Sample
	Rate, P10                   float64
	Stalls, Completed, Failures int
}

// Rank 仅返回完整通过指定轮数的候选。mode 可选 down、up 或 both。
// 双向排名取两个方向的调和平均值，避免单向高速掩盖另一方向的瓶颈。
func Rank(results []Result, mode string, rounds int) []Row {
	if rounds < 1 || (mode != "down" && mode != "up" && mode != "both") {
		return nil
	}
	rows := make([]Row, 0, len(results))
	for _, r := range results {
		if r.IP == "" || r.Latency < 0 || r.Failures != 0 {
			continue
		}
		row := Row{IP: r.IP, Latency: r.Latency, Completed: rounds}
		var ok bool
		if mode != "up" {
			if row.Down, ok = summarize(r.Down, rounds); !ok {
				continue
			}
		}
		if mode != "down" {
			if row.Up, ok = summarize(r.Up, rounds); !ok {
				continue
			}
		}
		if row.Down.Stalls > math.MaxInt-row.Up.Stalls {
			continue
		}
		row.Stalls = row.Down.Stalls + row.Up.Stalls
		switch mode {
		case "down":
			row.Rate, row.P10 = row.Down.Rate, row.Down.P10
		case "up":
			row.Rate, row.P10 = row.Up.Rate, row.Up.P10
		case "both":
			row.Rate = harmonic(row.Down.Rate, row.Up.Rate)
			row.P10 = harmonic(row.Down.P10, row.Up.P10)
		}
		rows = append(rows, row)
	}

	// 先按均速划分互不重叠的组。固定组内最快值，防止两两比较 5% 容差破坏传递性。
	sort.Slice(rows, func(i, j int) bool { return rows[i].Rate > rows[j].Rate })
	for start := 0; start < len(rows); {
		floor := rows[start].Rate * 0.95
		end := start + 1
		for end < len(rows) && rows[end].Rate >= floor {
			end++
		}
		group := rows[start:end]
		sort.Slice(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if a.P10 != b.P10 {
				return a.P10 > b.P10
			}
			if a.Stalls != b.Stalls {
				return a.Stalls < b.Stalls
			}
			if a.Rate != b.Rate {
				return a.Rate > b.Rate
			}
			if a.Latency != b.Latency {
				return a.Latency < b.Latency
			}
			return a.IP < b.IP
		})
		start = end
	}
	return rows
}

func summarize(samples []Sample, rounds int) (Sample, bool) {
	if len(samples) != rounds {
		return Sample{}, false
	}
	rates, p10s := make([]float64, rounds), make([]float64, rounds)
	stalls, stalledRounds := 0, 0
	for i, s := range samples {
		if !(s.Rate > 0 && s.Rate <= math.MaxFloat64 && s.P10 >= 0 && s.P10 <= math.MaxFloat64) ||
			s.Stalls < 0 || s.Stalls > math.MaxInt-stalls {
			return Sample{}, false
		}
		rates[i], p10s[i] = s.Rate, s.P10
		if s.Stalls > 0 {
			stalls += s.Stalls
			stalledRounds++
		}
	}
	// 单轮快测容忍一秒断流。多轮复测要求至少一轮全程没有断流。
	if stalledRounds == rounds && (rounds > 1 || stalls > 1) {
		return Sample{}, false
	}
	return Sample{Rate: median(rates), P10: median(p10s), Stalls: stalls}, true
}

func median(values []float64) float64 {
	sort.Float64s(values)
	mid := len(values) / 2
	if len(values)%2 != 0 {
		return values[mid]
	}
	lo, hi := values[mid-1], values[mid]
	return lo + (hi-lo)/2
}

func harmonic(a, b float64) float64 {
	if a > b {
		a, b = b, a
	}
	if a == 0 {
		return 0
	}
	return a / ((1 + a/b) / 2)
}
