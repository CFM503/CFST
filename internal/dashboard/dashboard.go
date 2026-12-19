// Package dashboard creates a self-contained local report. Rankings come from
// the same pass as the CSV export and must never be re-sorted for display.
package dashboard

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"strings"
	"time"

	"cfst/internal/edge"
	"cfst/internal/history"
	"cfst/internal/ranking"
)

type Data struct {
	Started                time.Time
	Source, Mode, Baseline string
	Candidates             []edge.Candidate
	Ranking                []ranking.Row
	History                []history.Entry
	Best                   string
}

//go:embed report.html
var page string

var report = template.Must(template.New("report").Funcs(template.FuncMap{
	"rate":     func(v float64) string { return fmt.Sprintf("%.2f", v) },
	"millis":   func(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d)/float64(time.Millisecond)) },
	"position": func(i int) int { return i + 1 },
}).Parse(page))

type view struct {
	Data
	Colo                 map[string]string
	Metric, DownloadHost string
	First, Compare       *ranking.Row
	CompareLabel, Delta  string
	Scale                float64
}

func Render(w io.Writer, data Data) error {
	v := view{Data: data, Colo: make(map[string]string)}
	for _, c := range data.Candidates {
		v.Colo[c.IP] = c.Colo
	}
	switch data.Mode {
	case "both":
		v.Metric = "双向调和平均"
	case "up":
		v.Metric = "上传"
	default:
		v.Metric = "下载"
	}
	v.DownloadHost = strings.TrimPrefix(data.Source, "tunnel+")
	if len(data.Ranking) > 0 {
		v.First = &data.Ranking[0]
		if v.First.IP == data.Baseline && len(data.Ranking) > 1 {
			v.Compare = &data.Ranking[1]
			v.CompareLabel = "备选"
		} else if v.First.IP != data.Baseline {
			for i := range data.Ranking {
				if data.Ranking[i].IP == data.Baseline {
					v.Compare = &data.Ranking[i]
					v.CompareLabel = "原用"
					break
				}
			}
		}
		if v.Compare != nil && v.Compare.Rate > 0 {
			v.Scale = max(v.First.Rate, v.Compare.Rate)
			// The higher-P10 route can win despite a slightly lower mean.
			v.Delta = fmt.Sprintf("%+.1f%%", 100*(v.First.Rate/v.Compare.Rate-1))
		}
	}
	return report.Execute(w, v)
}
