package app

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

type webBatch struct {
	ID                     string
	Started                time.Time
	Mode, Source, Baseline string
	Checked, Passed        int
	Rows                   []webRow
	Trend                  []webTrend
}

type webRow struct {
	IP, Colo, Params          string
	Rate, P10, Down, Up       float64
	Stalls, Handshake, Rounds int
}

type webTrend struct {
	IP       string
	Round    int
	Down, Up float64
}

func webHistory(root string) ([]webBatch, error) {
	const limit = 60
	batches := make([]webBatch, 0, limit+1)
	if root == "" {
		return batches, nil
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if os.IsNotExist(err) || (err == nil && info.Mode()&os.ModeSymlink != 0) {
		return batches, nil
	}
	if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	// The timestamp prefix lets us skip older CFST batches without opening
	// them. Imported batches with other names use the recorded start time.
	for i := len(dirs) - 1; i >= 0; i-- {
		dir := dirs[i]
		if !dir.IsDir() || dir.Type()&os.ModeSymlink != 0 {
			continue
		}
		if len(batches) == limit && len(dir.Name()) >= 15 {
			stamp, err := time.ParseInLocation("20060102-150405", dir.Name()[:15], time.Local)
			if err == nil && !stamp.Add(time.Second).After(batches[limit-1].Started) {
				continue
			}
		}
		b := readWebBatch(filepath.Join(root, dir.Name()))
		if len(b.Rows) == 0 {
			continue
		}
		pos := sort.Search(len(batches), func(i int) bool { return b.Started.After(batches[i].Started) })
		if pos < limit {
			batches = slices.Insert(batches, pos, b)
			batches = batches[:min(len(batches), limit)]
		}
	}
	return batches, nil
}

func readWebBatch(dir string) webBatch {
	// Expose only validated measurements, never the entire on-disk report.
	var r report
	data := resultBytes(filepath.Join(dir, "run.json"), 32<<20)
	if json.Unmarshal(data, &r) != nil || len(r.Ranking) == 0 {
		return webBatch{}
	}
	id := filepath.Base(dir)
	if r.Started.IsZero() && len(id) >= 15 {
		r.Started, _ = time.ParseInLocation("20060102-150405", id[:15], time.Local)
	}
	if r.Started.IsZero() || !webIPv4(r.Baseline) || (r.Mode != "down" && r.Mode != "up" && r.Mode != "both") {
		return webBatch{}
	}
	if host, ok := strings.CutPrefix(r.Source, "tunnel+"); r.Source != "vps" && (!ok || !hostPattern.MatchString(host)) {
		r.Source = ""
	}
	b := webBatch{ID: id, Started: r.Started, Mode: r.Mode, Source: r.Source, Baseline: r.Baseline,
		Checked: len(r.Scanned), Passed: len(r.Candidates), Trend: webMeasurements(r)}
	colos := make(map[string]string)
	for _, c := range r.Candidates {
		if len(c.Colo) == 3 {
			colos[c.IP] = c.Colo
		}
	}
	o, canCopy := bestOptions(dir, r.Ranking[0].IP)
	seen := make(map[string]bool)
	for _, row := range r.Ranking {
		if !webIPv4(row.IP) || seen[row.IP] || row.Completed < 1 || row.Failures != 0 ||
			(r.Rounds > 0 && row.Completed != r.Rounds) || row.Rate <= 0 || row.P10 < 0 ||
			row.Stalls < 0 || row.Latency < 0 || row.Down.Rate < 0 || row.Up.Rate < 0 {
			continue
		}
		seen[row.IP] = true
		item := webRow{IP: row.IP, Colo: colos[row.IP], Rate: row.Rate, P10: row.P10,
			Down: row.Down.Rate, Up: row.Up.Rate, Stalls: row.Stalls,
			Handshake: int(row.Latency.Milliseconds()), Rounds: row.Completed}
		if canCopy {
			item.Params = o.goWayParams(row.IP)
		}
		b.Rows = append(b.Rows, item)
	}
	return b
}

func webMeasurements(r report) []webTrend {
	trend := make([]webTrend, 0, min(300, len(r.Attempts)))
	for i := len(r.Attempts) - 1; i >= 0 && len(trend) < 300; i-- {
		a := r.Attempts[i]
		if a.Failure != "" || a.RetryAfter != 0 || !webIPv4(a.IP) || a.Round < 0 || (r.Rounds > 0 && a.Round > r.Rounds) {
			continue
		}
		p := webTrend{IP: a.IP, Round: a.Round}
		if r.Mode != "up" {
			if a.Down == nil || a.Down.Rate <= 0 {
				continue
			}
			p.Down = a.Down.Rate
		}
		if r.Mode != "down" {
			if a.Up == nil || a.Up.Rate <= 0 {
				continue
			}
			p.Up = a.Up.Rate
		}
		trend = append(trend, p)
	}
	slices.Reverse(trend)
	return trend
}

func webIPv4(ip string) bool {
	a, err := netip.ParseAddr(ip)
	return err == nil && a.Is4() && !a.IsUnspecified() && !a.IsMulticast()
}
