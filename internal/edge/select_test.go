package edge

import (
	"slices"
	"testing"
)

func TestSelectBaselineAndDiversity(t *testing.T) {
	base := Candidate{"172.64.147.210", "SIN", 90}
	peer := Candidate{"172.64.159.1", "SIN", 5}
	other := Candidate{"192.0.2.1", "NRT", 40}
	far := Candidate{"203.0.113.1", "XYZ", 100}
	in := []Candidate{other, base, {"172.64.145.1", "SIN", 10}, peer, {"172.64.160.1", "SIN", 2}, far, peer}
	before := slices.Clone(in)
	for _, tt := range []struct {
		limit int
		want  []Candidate
	}{
		{1, []Candidate{base}},
		{2, []Candidate{base, other}},
		{4, []Candidate{base, peer, other, far}},
		{0, []Candidate{base, peer, other, far, in[4], in[2]}},
	} {
		if got := Select(in, base.IP, tt.limit); !slices.Equal(got, tt.want) {
			t.Errorf("limit %d got %v, want %v", tt.limit, got, tt.want)
		}
	}
	if !slices.Equal(in, before) {
		t.Error("selection modified the input")
	}
}

func TestSelectMissingBaselineAndUnknownColo(t *testing.T) {
	in := []Candidate{{"192.0.2.1", "", 2}, {"192.0.2.2", "", 1}, {"192.0.16.1", "", 50}, {"192.0.32.1", "", 50}}
	want := []Candidate{in[1], in[2], in[3], in[0]}
	slices.Reverse(in)
	if got := Select(in, "192.0.2.3", 9); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := Select(nil, "192.0.2.3", 0); len(got) != 0 {
		t.Errorf("empty input returned %v", got)
	}
}

func TestSelectRequestedComparison(t *testing.T) {
	nodes := []Candidate{{"192.0.2.1", "XYZ", 100}, {"192.0.2.2", "XYZ", 990}, {"203.0.113.3", "ABC", 1}}
	got := Select(nodes, nodes[0].IP, 2, nodes[1].IP)
	if !slices.Equal(got, nodes[:2]) {
		t.Fatalf("comparison omitted: %v", got)
	}
}
