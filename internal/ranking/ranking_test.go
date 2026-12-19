package ranking

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestRankMediansAndDirections(t *testing.T) {
	r := Result{
		IP: "192.0.2.1", Latency: 2 * time.Second,
		Down: []Sample{{90, 50, 0}, {30, 10, 1}, {20, 15, 0}},
		Up:   []Sample{{10, 5, 0}, {12, 2, 0}, {1, 1, 2}},
	}
	for _, tc := range []struct {
		mode      string
		rate, p10 float64
		stalls    int
	}{
		{"down", 30, 15, 1},
		{"up", 10, 2, 2},
		{"both", 15, 60.0 / 17, 3},
	} {
		rows := Rank([]Result{r}, tc.mode, 3)
		if len(rows) != 1 {
			t.Fatalf("%s: got %v", tc.mode, rows)
		}
		row := rows[0]
		if row.IP != r.IP || row.Latency != r.Latency || row.Completed != 3 || row.Failures != 0 ||
			row.Rate != tc.rate || math.Abs(row.P10-tc.p10) > 1e-12 || row.Stalls != tc.stalls {
			t.Errorf("%s: unexpected summary %+v", tc.mode, row)
		}
		if tc.mode != "up" && row.Down != (Sample{30, 15, 1}) {
			t.Errorf("%s: incorrect download %+v", tc.mode, row.Down)
		}
		if tc.mode != "down" && row.Up != (Sample{10, 2, 2}) {
			t.Errorf("%s: incorrect upload %+v", tc.mode, row.Up)
		}
	}
	if r.Down[0].Rate != 90 || r.Up[2].Rate != 1 {
		t.Error("Rank modified the caller's samples")
	}
}

func TestRankFiltersInvalidRounds(t *testing.T) {
	valid := Sample{10, 5, 0}
	stalled := Sample{10, 0, 1}
	for _, tc := range []struct {
		name     string
		mode     string
		rounds   int
		down, up []Sample
		failures int
		want     int
	}{
		{"no mode", "", 1, []Sample{valid}, nil, 0, 0},
		{"no rounds", "down", 0, nil, nil, 0, 0},
		{"missing down", "down", 2, []Sample{valid}, nil, 0, 0},
		{"missing up", "both", 1, []Sample{valid}, nil, 0, 0},
		{"unpaired", "both", 2, []Sample{valid, valid}, []Sample{valid}, 0, 0},
		{"too many", "up", 1, nil, []Sample{valid, valid}, 0, 0},
		{"failed request", "up", 1, nil, []Sample{valid}, 1, 0},
		{"one second", "down", 1, []Sample{stalled}, nil, 0, 1},
		{"two seconds", "down", 1, []Sample{{10, 0, 2}}, nil, 0, 0},
		{"all stalled", "up", 2, nil, []Sample{stalled, stalled}, 0, 0},
		{"only up stalled", "both", 2, []Sample{valid, valid}, []Sample{stalled, stalled}, 0, 0},
		{"one good round", "down", 2, []Sample{valid, stalled}, nil, 0, 1},
		{"single direction", "up", 1, nil, []Sample{valid}, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Result{IP: "192.0.2.1", Down: tc.down, Up: tc.up, Failures: tc.failures}
			if rows := Rank([]Result{r}, tc.mode, tc.rounds); len(rows) != tc.want {
				t.Errorf("got %v, want %d row(s)", rows, tc.want)
			}
		})
	}
}

func TestRankInvalidMeasurements(t *testing.T) {
	for _, bad := range []Sample{
		{0, 0, 0}, {-1, 0, 0}, {math.NaN(), 0, 0}, {math.Inf(1), 0, 0},
		{1, -1, 0}, {1, math.NaN(), 0}, {1, math.Inf(1), 0}, {1, 0, -1},
	} {
		r := Result{IP: "192.0.2.1", Down: []Sample{{10, 5, 0}, bad, {10, 5, 0}}}
		if rows := Rank([]Result{r}, "down", 3); len(rows) != 0 {
			t.Errorf("accepted invalid measurement %+v", bad)
		}
	}
}

func TestRankEvenMedianAndZeroP10(t *testing.T) {
	r := Result{
		IP:   "192.0.2.1",
		Down: []Sample{{math.MaxFloat64, 0, 0}, {math.MaxFloat64, 0, 0}},
		Up:   []Sample{{math.MaxFloat64, 1, 0}, {math.MaxFloat64, 4, 0}},
	}
	rows := Rank([]Result{r}, "both", 2)
	if len(rows) != 1 || rows[0].Up.P10 != 2.5 || rows[0].Rate != math.MaxFloat64 || rows[0].P10 != 0 {
		t.Errorf("unexpected summaries %v", rows)
	}
}

func TestRankFixedGroupsAndTieBreaks(t *testing.T) {
	makeResult := func(ip string, rate, p10 float64, stalls int, latency time.Duration) Result {
		return Result{IP: ip, Latency: latency, Down: []Sample{{rate, p10, stalls}}}
	}
	in := []Result{
		makeResult("192.0.2.1", 100, 40, 0, 1),
		makeResult("192.0.2.2", 95, 45, 0, 2),
		makeResult("192.0.2.3", 94, 90, 0, 3),
		makeResult("192.0.2.4", 90, 80, 0, 4),
		makeResult("192.0.2.5", 99, 45, 1, 1),
		makeResult("192.0.2.6", 98, 45, 0, 5),
		makeResult("192.0.2.7", 98, 45, 0, 1),
		makeResult("192.0.2.8", 98, 45, 0, 1),
	}
	// 94 lies within 5% of 95 but outside the first group's [95,100].
	want := []string{"192.0.2.7", "192.0.2.8", "192.0.2.6", "192.0.2.2", "192.0.2.5", "192.0.2.1", "192.0.2.3", "192.0.2.4"}
	for i := range in {
		var got []string
		for _, row := range Rank(in, "down", 1) {
			got = append(got, row.IP)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rotation %d: got %v, want %v", i, got, want)
		}
		in = append(in[1:], in[0])
	}
}
