package edge

import (
	"cmp"
	"net/netip"
	"slices"
)

func prefix(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	bits := 20
	if addr.Is6() {
		bits = 48
	}
	return netip.PrefixFrom(addr, bits).Masked().String()
}

// Select reserves the current route if it passed the handshake. With at least
// three slots, keep one nearby comparison too. The remaining slots rotate
// through colos, preferring distinct prefixes before faster repeats.
func Select(candidates []Candidate, baseline string, limit int, preferred ...string) []Candidate {
	if limit <= 0 || limit > len(candidates) {
		limit = len(candidates)
	}
	ordered := slices.Clone(candidates)
	slices.SortFunc(ordered, func(a, b Candidate) int {
		if d := cmp.Compare(a.Latency, b.Latency); d != 0 {
			return d
		}
		return cmp.Compare(a.IP, b.IP)
	})
	selected := make([]Candidate, 0, limit)
	seen := make(map[string]bool)
	prefixes := make(map[string]int)
	colos := make(map[string]int)
	reserve := func(c Candidate) {
		selected = append(selected, c)
		seen[c.IP] = true
		prefixes[prefix(c.IP)]++
		colos[c.Colo]++
	}
	for _, ip := range append([]string{baseline}, preferred...) {
		if ip == "" || seen[ip] || len(selected) >= limit {
			continue
		}
		if i := slices.IndexFunc(ordered, func(c Candidate) bool { return c.IP == ip }); i >= 0 {
			reserve(ordered[i])
		}
	}
	if seen[baseline] && len(selected) == 1 && limit >= 3 {
		group := prefix(baseline)
		for _, c := range ordered {
			if c.IP != baseline && prefix(c.IP) == group {
				reserve(c)
				break
			}
		}
	}

	// Stable ordering keeps latency as the last tie-breaker. Count reserved
	// routes in both passes to avoid crowding out other colos and prefixes.
	type entry struct {
		candidate Candidate
		round     int
	}
	var pool []entry
	for _, c := range ordered {
		if seen[c.IP] {
			continue
		}
		seen[c.IP] = true
		key := prefix(c.IP)
		pool = append(pool, entry{c, prefixes[key]})
		prefixes[key]++
	}
	byRound := func(a, b entry) int { return cmp.Compare(a.round, b.round) }
	slices.SortStableFunc(pool, byRound)
	for i := range pool {
		colo := pool[i].candidate.Colo
		pool[i].round = colos[colo]
		colos[colo]++
	}
	slices.SortStableFunc(pool, byRound)
	for _, e := range pool {
		if len(selected) == limit {
			break
		}
		selected = append(selected, e.candidate)
	}
	return selected
}
