// Package history suggests IPs for new measurements. Past rates never count
// as samples in a current run.
package history

import (
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"
)

const (
	maxBatches = 60
	maxBytes   = 4 << 20
	lookback   = 7 * 24 * time.Hour
)

// Entry counts distinct successful batches, not individual test rounds.
// Median, PeakMedian and P10 are in MiB/s.
type Entry struct {
	IP                      string
	Samples, PeakSamples    int
	Median, PeakMedian, P10 float64
	LastSeen                time.Time
}

// Decode only the fields needed for selection. In particular, ignore any
// connection settings, historical summaries and individual attempts.
type batch struct {
	Profile string
	Started time.Time
	Ranking []sample
}

type sample struct {
	IP                          string
	Rate, P10                   float64
	Failures, Stalls, Completed int
}

func (s sample) valid() bool {
	ip, err := netip.ParseAddr(s.IP)
	return err == nil && ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		s.Rate > 0 && s.P10 >= 0 && s.Failures == 0 && s.Stalls >= 0 && s.Completed >= 0
}

func readBatch(path string) (b batch) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return batch{}
	}
	f, err := os.Open(path)
	if err != nil {
		return batch{}
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return batch{}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &b) != nil {
		return batch{}
	}
	return b
}

func peak(t time.Time) bool { return t.Hour() >= 19 }

// Load reads the most recent valid batches for this profile. The caller's
// clock determines the local 19:00–23:59 peak window, regardless of the
// offset in the persisted timestamp.
func Load(root, profile string, now time.Time) ([]Entry, error) {
	if profile == "" || root == "" {
		return nil, nil
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	cutoff := now.Add(-lookback)
	recent := make([]batch, 0, maxBatches+1)
	for _, dir := range dirs {
		if !dir.IsDir() || dir.Type()&os.ModeSymlink != 0 {
			continue
		}
		b := readBatch(filepath.Join(root, dir.Name(), "run.json"))
		if b.Profile != profile || b.Started.IsZero() || b.Started.Before(cutoff) || b.Started.After(now) {
			continue
		}
		// Directory names and file modification times need not be chronological.
		i := sort.Search(len(recent), func(i int) bool { return b.Started.After(recent[i].Started) })
		if i >= maxBatches {
			continue
		}
		seen := make(map[string]bool)
		valid := make([]sample, 0)
		for _, row := range b.Ranking {
			if !seen[row.IP] && row.valid() {
				valid = append(valid, row)
				seen[row.IP] = true
			}
		}
		if len(valid) == 0 {
			continue
		}
		b.Ranking = valid
		b.Started = b.Started.In(now.Location())
		recent = slices.Insert(recent, i, b)
		if len(recent) > maxBatches {
			recent = recent[:maxBatches]
		}
	}
	return summarize(recent, peak(now)), nil
}

type series struct {
	rates, peaks, p10 []float64
	last              time.Time
}

func summarize(recent []batch, evening bool) []Entry {
	byIP := make(map[string]*series)
	for _, b := range recent {
		for _, row := range b.Ranking {
			s := byIP[row.IP]
			if s == nil {
				// Batches are in reverse chronological order.
				s = &series{last: b.Started}
				byIP[row.IP] = s
			}
			s.rates = append(s.rates, row.Rate)
			s.p10 = append(s.p10, row.P10)
			if peak(b.Started) {
				s.peaks = append(s.peaks, row.Rate)
			}
		}
	}
	out := make([]Entry, 0, len(byIP))
	priority := make(map[string]float64, len(byIP))
	for ip, s := range byIP {
		entry := Entry{IP: ip, Samples: len(s.rates), PeakSamples: len(s.peaks), LastSeen: s.last,
			Median: median(s.rates), PeakMedian: median(s.peaks), P10: median(s.p10)}
		out = append(out, entry)
		// Use peak observations only once repeated. With just two observations
		// use the lower of the two for selection so a single spike cannot win.
		rates, ref := s.rates, entry.Median
		if evening && entry.PeakSamples >= 2 {
			rates, ref = s.peaks, entry.PeakMedian
		}
		if len(rates) == 2 {
			ref = min(rates[0], rates[1])
		}
		priority[ip] = ref
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Samples > 1) != (b.Samples > 1) {
			return a.Samples > 1
		}
		if priority[a.IP] != priority[b.IP] {
			return priority[a.IP] > priority[b.IP]
		}
		if a.P10 != b.P10 {
			return a.P10 > b.P10
		}
		if a.Samples != b.Samples {
			return a.Samples > b.Samples
		}
		if !a.LastSeen.Equal(b.LastSeen) {
			return a.LastSeen.After(b.LastSeen)
		}
		return a.IP < b.IP
	})
	return out
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	m := len(values) / 2
	if len(values)%2 != 0 {
		return values[m]
	}
	return values[m-1] + (values[m]-values[m-1])/2
}
