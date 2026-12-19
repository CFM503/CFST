package candidates

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func candidateFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ips.txt")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGenerateLimitsAndCoverage(t *testing.T) {
	ranges := []string{"198.18.0.0/17", "198.18.0.0/20"}
	const baseline = "198.18.1.2"
	for _, count := range []int{0, 1, 2, 4, 8, 16, 200} {
		ips, err := Generate(ranges, baseline, "", count, 42)
		if err != nil {
			t.Fatal(err)
		}
		want := count
		if want == 0 || want > 128 {
			want = 128
		}
		if len(ips) != want || ips[0] != baseline {
			t.Fatalf("count=%d got %v", count, ips)
		}
		seen := make(map[netip.Prefix]bool)
		buckets := make(map[netip.Prefix]int)
		for _, ip := range ips {
			a := netip.MustParseAddr(ip)
			if !netip.MustParsePrefix(ranges[0]).Contains(a) {
				t.Fatalf("out of bounds %s", ip)
			}
			p, _ := a.Prefix(24)
			if seen[p] {
				t.Fatalf("duplicate /24 %s", p)
			}
			seen[p] = true
			b, _ := a.Prefix(20)
			buckets[b]++
		}
		if count == 2 && len(buckets) != 2 {
			t.Errorf("expected one sample outside the baseline /20, got %v", buckets)
		}
		if count == 8 && (len(buckets) != 7 || buckets[netip.MustParsePrefix(ranges[1])] != 2) {
			t.Errorf("poor distribution: %v", buckets)
		}
		if count == 16 && len(buckets) != 8 {
			t.Errorf("missed a /20: %v", buckets)
		}
	}
}

func TestGenerateSeedAndExternalBaseline(t *testing.T) {
	const baseline = "192.0.2.5"
	ranges := []string{"198.18.0.0/16"}
	run := func(seed int64) []string {
		t.Helper()
		out, err := Generate(ranges, baseline, "", 25, seed)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	a := run(1337)
	if !reflect.DeepEqual(a, run(1337)) || reflect.DeepEqual(a, run(1338)) {
		t.Fatal("seed did not reproduce or vary the selection")
	}
	for _, ip := range a[1:] {
		if !netip.MustParsePrefix(ranges[0]).Contains(netip.MustParseAddr(ip)) {
			t.Errorf("unexpected address %s", ip)
		}
	}
}

func TestFileOnlyAndExplicitOrder(t *testing.T) {
	path := candidateFile(t, "\uFEFF# test\r\n 127.0.0.3 # candidate 3\r\n127.0.0.1\n127.0.0.3\n127.0.0.2\n\n127.0.0.0/24\n")
	want := []string{"127.0.0.1", "127.0.0.3", "127.0.0.2"}
	got, err := Generate([]string{"198.18.0.0/15"}, want[0], path, 0, 99)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v (%v), want %v", got, err, want)
	}
	got, err = Generate(nil, want[0], path, 2, 99)
	if err != nil || !reflect.DeepEqual(got, want[:2]) {
		t.Fatalf("got %v (%v), want %v", got, err, want[:2])
	}
}

func TestNarrowSubnets(t *testing.T) {
	path := candidateFile(t, "192.0.2.0/24\n192.0.2.0/30\n192.0.2.4/31\n192.0.2.14/32\n203.0.113.254/31\n198.18.42.127/23\n")
	want := []string{"192.0.2.0/30", "192.0.2.4/31", "192.0.2.14/32", "203.0.113.254/31", "198.18.42.0/24", "198.18.43.0/24"}
	got, err := Generate(nil, "127.0.0.1", path, 0, 123)
	if err != nil || len(got) != len(want)+1 {
		t.Fatalf("got %v, err=%v", got, err)
	}
	for _, cidr := range want {
		prefix := netip.MustParsePrefix(cidr)
		var hits int
		for _, ip := range got[1:] {
			if prefix.Contains(netip.MustParseAddr(ip)) {
				hits++
			}
		}
		if hits != 1 {
			t.Errorf("%d addresses in %s", hits, cidr)
		}
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	const baseline = "127.0.0.1"
	ranges := []string{"198.18.0.0/15"}
	for _, content := range []string{
		"", "# comment only", "127.0.0.1\nbad", "127.0.0.1/33", "::1", "::/0",
		"0.0.0.0/0", strings.Repeat("127.0.0.1\n", maxEntries+1), strings.Repeat("#", maxFileBytes+1),
	} {
		got, err := Generate(ranges, baseline, candidateFile(t, content), 1, 1)
		if err == nil || got != nil {
			t.Errorf("accepted invalid file (%d bytes)", len(content))
		}
	}
	for _, path := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		if got, err := Generate(ranges, baseline, path, 0, 1); err == nil || got != nil {
			t.Errorf("unexpected fallback for path %s", path)
		}
	}
	if _, err := Generate(ranges, "::1", "", 1, 1); err == nil {
		t.Error("accepted IPv6 baseline")
	}
	if _, err := Generate(ranges, baseline, "", -1, 1); err == nil {
		t.Error("accepted negative count")
	}
}
