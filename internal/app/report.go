package app

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cfst/internal/dashboard"
	"cfst/internal/edge"
	"cfst/internal/history"
	"cfst/internal/ranking"
)

type report struct {
	Started                               time.Time
	Profile, Source, Mode, Baseline       string
	Seed                                  int64
	Seconds, QuickSeconds, Warmup, Rounds int
	Scanned                               []string
	Candidates                            []edge.Candidate
	Attempts                              []attempt
	Ranking                               []ranking.Row
	History                               []history.Entry
}

func (o options) compare(ctx context.Context, r report) error {
	r.Source = "vps"
	if o.target.Origin == "" {
		u, _ := url.Parse(o.target.URL)
		r.Source = "tunnel+" + u.Hostname()
		fmt.Printf("GoWay 隧道下载 · 路径包含 VPS → %s，受出口到下载源影响。\n", u.Hostname())
	} else {
		fmt.Printf("GoWay 隧道 → VPS 测速服务 · %s\n", o.mode)
	}
	if err := os.MkdirAll(o.out, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(o.out, r.Started.Format("20060102-150405-"))
	if err != nil {
		return err
	}
	problem := o.tournament(ctx, &r, o.measureRound)
	fmt.Println("本次结果目录", dir)
	if ctx.Err() != nil {
		problem = ctx.Err()
		r.Ranking = nil
	}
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
	if len(r.Candidates) == 1 {
		fmt.Println("只有一个候选通过握手，本次仅供基线参考。")
	}

	var choices []string
	for _, row := range r.Ranking {
		choices = append(choices, o.goWayParams(row.IP))
	}
	fmt.Println("GoWay 连接参数（保留原密钥和其他设置）", choices[0])
	if err := os.WriteFile(filepath.Join(dir, "best.txt"), []byte(choices[0]+"\n"), 0600); err != nil {
		return err
	}
	if len(choices) > 1 {
		if err := os.WriteFile(filepath.Join(dir, "standby.txt"), []byte(strings.Join(choices[1:], "\n")+"\n"), 0600); err != nil {
			return err
		}
	}
	return r.html(dir, choices[0])
}

func (r report) html(dir, best string) error {
	var buf bytes.Buffer
	err := dashboard.Render(&buf, dashboard.Data{Started: r.Started, Source: r.Source, Mode: r.Mode,
		Baseline: r.Baseline, Candidates: r.Candidates, Ranking: r.Ranking, History: r.History, Best: best})
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "report.html")
	// Never follow an existing symlink when regenerating a report.
	tmp, err := os.CreateTemp(dir, ".cfst-report-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = buf.WriteTo(tmp)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	fmt.Println("本地报告", path)
	return nil
}

// Regenerate an offline report from a v3 or v4 run without starting GoWay,
// reading the local configuration or passing historical data into a new rank.
func renderExisting(args []string) error {
	f := flag.NewFlagSet("cfst report", flag.ContinueOnError)
	f.Usage = func() { fmt.Println("cfst report <批次目录或 run.json> · 在同目录生成 report.html") }
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return errors.New("请指定批次目录或 run.json")
	}
	dir := filepath.Clean(f.Arg(0))
	if filepath.Base(dir) == "run.json" {
		dir = filepath.Dir(dir)
	}
	file, err := os.Open(filepath.Join(dir, "run.json"))
	if err != nil {
		return err
	}
	defer file.Close()
	var r report
	if err = json.NewDecoder(io.LimitReader(file, 32<<20)).Decode(&r); err != nil {
		return err
	}
	if len(r.Ranking) == 0 {
		return errors.New("该批次没有完整排名")
	}
	base := filepath.Base(dir)
	if r.Started.IsZero() && len(base) >= 15 {
		r.Started, _ = time.ParseInLocation("20060102-150405", base[:15], time.Local)
	}
	best := ""
	if o, ok := bestOptions(dir, r.Ranking[0].IP); ok {
		best = o.goWayParams(o.baseline)
	}
	return r.html(dir, best)
}

func (o options) goWayParams(ip string) string {
	return fmt.Sprintf("-up %s -fakehost %s", o.up(ip), o.edge.FakeHost)
}

// Recover only CFST's two public options. The saved winner must match this
// batch before using its protocol, port, path and Host for other ranked IPs.
func bestOptions(dir, winner string) (options, bool) {
	p := strings.Fields(string(resultBytes(filepath.Join(dir, "best.txt"), 16<<10)))
	if len(p) != 4 || p[0] != "-up" || p[2] != "-fakehost" {
		return options{}, false
	}
	o := options{check: true, edge: edge.Config{FakeHost: p[3], Concurrency: 1, Timeout: time.Second}}
	if o.validate(p[1]) != nil || o.baseline != winner {
		return options{}, false
	}
	return o, true
}

// Ignore missing, oversized or linked files while reading saved results.
func resultBytes(path string, limit int64) []byte {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}
