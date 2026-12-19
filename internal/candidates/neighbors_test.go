package candidates

import (
	"net/netip"
	"slices"
	"testing"
)

func TestNeighborsRoundRobin(t *testing.T) {
	ranges := []string{"198.18.0.0/16", "198.18.16.0/20"}
	winners := []string{"198.18.16.1", "198.18.17.1", "198.18.0.1", "198.18.16.1"}
	exclude := []string{"198.18.1.20", "198.18.18.20"}
	run := func(limit int, seed int64) []string {
		t.Helper()
		got, err := Neighbors(ranges, winners, exclude, limit, seed)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := run(100, 42)
	if len(got) != 27 || !slices.Equal(run(7, 42), got[:7]) || slices.Equal(got, run(100, 43)) {
		t.Fatalf("unexpected coverage or seed behavior: %v", got)
	}
	seen := map[byte]bool{0: true, 1: true, 16: true, 17: true, 18: true}
	for i, raw := range got {
		a := netip.MustParseAddr(raw).As4()
		group := byte(1 - i%2)
		if i == 26 {
			group = 0 // 第一个 /20 用完后，由第二个补足。
		}
		if a[0] != 198 || a[1] != 18 || a[2]>>4 != group || seen[a[2]] || a[3] == 0 || a[3] == 255 {
			t.Fatalf("unexpected sample at %d: %s", i, raw)
		}
		seen[a[2]] = true
	}
}

func TestNeighborsStaysWithinCIDRs(t *testing.T) {
	winners := []string{"198.18.0.1"}
	ranges := []string{"198.18.0.0/24", "198.18.1.252/30", "198.18.2.8/31", "198.18.3.77/32", "198.18.4.1", "198.18.16.0/20"}
	for seed := int64(0); seed < 20; seed++ {
		got, err := Neighbors(ranges, winners, nil, 16, seed)
		if err != nil || len(got) != 3 {
			t.Fatalf("got %v, err %v", got, err)
		}
		slices.Sort(got)
		if (got[0] != "198.18.1.253" && got[0] != "198.18.1.254") ||
			(got[1] != "198.18.2.8" && got[1] != "198.18.2.9") || got[2] != "198.18.3.77" {
			t.Fatalf("out of bounds: %v", got)
		}
	}
}

func TestNeighborsEmptyAndInvalid(t *testing.T) {
	ranges := []string{"198.18.0.0/23"}
	winners := []string{"198.18.0.1"}
	for _, tt := range []struct {
		winners, exclude []string
		limit            int
	}{
		{winners, nil, -1}, {winners, nil, 0}, {nil, nil, 2},
		{winners, []string{"198.18.1.2"}, 2},
		{[]string{"203.0.113.5"}, nil, 2},
	} {
		if got, err := Neighbors(ranges, tt.winners, tt.exclude, tt.limit, 0); err != nil || len(got) != 0 {
			t.Fatalf("expected no samples, got %v, err %v", got, err)
		}
	}
	for _, tt := range []struct{ ranges, winners, exclude []string }{
		{[]string{"::/0"}, winners, nil},
		{ranges, []string{"invalid"}, nil},
		{ranges, winners, []string{"::1"}},
	} {
		if got, err := Neighbors(tt.ranges, tt.winners, tt.exclude, 2, 0); err == nil || len(got) > 0 {
			t.Errorf("accepted malformed input: %v", tt)
		}
	}
}
