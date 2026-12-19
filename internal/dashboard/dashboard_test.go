package dashboard

import (
	"errors"
	"html"
	"strings"
	"testing"
	"time"

	"cfst/internal/edge"
	"cfst/internal/history"
	"cfst/internal/ranking"
)

func fixture() Data {
	const current, alternative = "192.0.2.1", "192.0.2.2"
	return Data{
		Started: time.Date(2026, 1, 7, 21, 0, 0, 0, time.UTC),
		Mode:    "down", Source: "tunnel+example.org", Baseline: current,
		Best:       "-up ws://192.0.2.2:2052/ -fakehost gateway.example",
		Candidates: []edge.Candidate{{IP: current, Colo: "XYZ"}, {IP: alternative, Colo: "SEA"}},
		Ranking: []ranking.Row{
			{IP: alternative, Rate: 19.2, P10: 18, Completed: 3, Latency: time.Millisecond * 42},
			{IP: current, Rate: 20, P10: 5, Stalls: 2, Completed: 3},
		},
	}
}

func render(t *testing.T, data Data) string {
	t.Helper()
	var b strings.Builder
	if err := Render(&b, data); err != nil {
		t.Fatal(err)
	}
	doc := b.String()
	for _, bad := range []string{"ZgotmplZ", "<no value>", "<script src=", "<link ", "fetch(", "NaN", "Infinity"} {
		if strings.Contains(doc, bad) {
			t.Fatalf("unexpected output %q", bad)
		}
	}
	return doc
}

func TestRankOrderAndComparison(t *testing.T) {
	data := fixture()
	doc := html.UnescapeString(render(t, data))
	for _, want := range []string{"example.org", "推荐与原用速率对比", "-4.0%", "42.0 ms", "SEA", "本轮推荐 IP", data.Best, "暂无同一配置的历史记录"} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Index(doc, data.Ranking[0].IP) >= strings.Index(doc, data.Baseline) {
		t.Fatal("highest P10 lost to the highest mean")
	}
	data.Baseline = data.Ranking[0].IP
	data.Mode = "both"
	data.Ranking[0].Down.Rate = 24
	data.Ranking[0].Up.Rate = 16
	data.Source = "vps"
	data.History = []history.Entry{{IP: data.Baseline, Samples: 3, PeakSamples: 1, PeakMedian: 17.25, LastSeen: data.Started}}
	doc = render(t, data)
	for _, want := range []string{"推荐沿用原 IP", "推荐与备选速率对比", "双向调和平均", "VPS 本机测速服务", "24.00", "16.00", "17.25", "01-07 21:00"} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(doc, "VPS 到下载源") {
		t.Fatal("reported extra hop for VPS mode")
	}
}

func TestIncompleteData(t *testing.T) {
	d := fixture()
	d.Ranking = d.Ranking[:1]
	if !strings.Contains(render(t, d), "本轮未入榜") {
		t.Fatal("missing baseline was not identified")
	}
	d.Ranking = nil
	doc := render(t, d)
	if strings.Contains(doc, d.Best) || strings.Contains(doc, "navigator.clipboard") || !strings.Contains(doc, "没有通过完整复测") {
		t.Fatal("reported winner on empty ranking")
	}
}

func TestEscapeContent(t *testing.T) {
	d := fixture()
	const payload = "</code><script>alert(1)</script>"
	d.Best += payload
	d.Source += payload
	d.Candidates[0].Colo = payload
	doc := render(t, d)
	if strings.Contains(doc, payload) || strings.Count(doc, "<script>") != 1 {
		t.Fatal("unescaped interpolation")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write error") }

func TestWriteError(t *testing.T) {
	if err := Render(failWriter{}, fixture()); err == nil {
		t.Fatal("ignored write failure")
	}
}
