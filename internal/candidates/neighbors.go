package candidates

import (
	"fmt"
	"math/rand"
	"net/netip"
)

// Neighbors 按获胜 IP 首次出现的 /20 顺序轮流抽样。每个 /24 最多
// 取一个新地址，只在 ranges 提供的 CIDR 内抽取，不扩展单个 IP。
func Neighbors(ranges []string, winners, exclude []string, limit int, seed int64) ([]string, error) {
	if limit <= 0 || len(winners) == 0 {
		return nil, nil
	}
	_, blocks, err := parse(ranges)
	if err != nil {
		return nil, err
	}

	seen := make(map[uint32]bool)
	buckets := make(map[uint32][]uint32)
	var order []uint32
	for i, list := range [][]string{winners, exclude} {
		for _, raw := range list {
			a, err := netip.ParseAddr(raw)
			if err != nil || !a.Is4() {
				return nil, fmt.Errorf("无效的候选 IPv4 %q", raw)
			}
			ip := ipv4(a)
			seen[ip>>8] = true
			key := ip >> 12
			if _, exists := buckets[key]; i == 0 && !exists {
				order = append(order, key)
				buckets[key] = nil
			}
		}
	}

	// parse 已把较大的 CIDR 拆为 /24，保留了更窄网段的真实边界。
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(blocks), func(i, j int) { blocks[i], blocks[j] = blocks[j], blocks[i] })
	for _, block := range blocks {
		first := ipv4(block.Addr())
		key := first >> 12
		if _, ok := buckets[key]; !ok || seen[first>>8] {
			continue
		}
		seen[first>>8] = true
		size := 1 << (32 - block.Bits())
		if size > 2 {
			first++
			size -= 2
		}
		buckets[key] = append(buckets[key], first+uint32(rng.Intn(size)))
	}

	var out []string
	for round := 0; ; round++ {
		before := len(out)
		for _, key := range order {
			if ips := buckets[key]; round < len(ips) {
				out = append(out, addr(ips[round]).String())
				if len(out) == limit {
					return out, nil
				}
			}
		}
		if len(out) == before {
			return out, nil
		}
	}
}
