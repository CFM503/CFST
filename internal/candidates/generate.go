// Package candidates 按 /20 交错抽取 Cloudflare 候选 IPv4。
package candidates

import (
	"encoding/binary"
	"fmt"
	"io"
	"math/rand"
	"net/netip"
	"os"
	"sort"
	"strings"
)

const (
	maxFileBytes = 1 << 20
	maxEntries   = 65536 // 展开后的单 IP 和 /24 或更小的子网总数
)

// Generate 始终先返回基准 IP。count 包含基准，0 表示返回所有样本。
// 指定文件后完全替换 ranges。显式 IP 按输入顺序保留，随后补充 CIDR 样本。
func Generate(ranges []string, baseline, file string, count int, seed int64) ([]string, error) {
	base, err := netip.ParseAddr(baseline)
	if err != nil || !base.Is4() {
		return nil, fmt.Errorf("无效的基准 IPv4 %q", baseline)
	}
	if count < 0 {
		return nil, fmt.Errorf("候选数量不能为负数")
	}
	if file != "" {
		ranges, err = readFile(file)
		if err != nil {
			return nil, err
		}
	}
	ips, blocks, err := parse(ranges)
	if err != nil {
		return nil, err
	}
	if file != "" && len(ips)+len(blocks) == 0 {
		return nil, fmt.Errorf("候选文件 %q 没有 IPv4 或 CIDR", file)
	}
	if count == 1 {
		return []string{baseline}, nil
	}

	baseIP := ipv4(base)
	selected := []uint32{baseIP}
	// 每个 /24 只需查询其已有地址。显式指定的多个同段 IP 全部保留。
	seen := map[uint32][]uint32{baseIP >> 8: {baseIP}}
	for _, ip := range ips {
		if !covered(seen[ip>>8], ip, 1) {
			seen[ip>>8] = append(seen[ip>>8], ip)
			selected = append(selected, ip)
		}
	}
	// 窄网段优先，已有样本覆盖外层网段时无需重复抽取。
	sort.SliceStable(blocks, func(i, j int) bool { return blocks[i].Bits() > blocks[j].Bits() })
	rng := rand.New(rand.NewSource(seed))
	var samples []uint32
	for _, block := range blocks {
		first := ipv4(block.Addr())
		size := uint32(1) << (32 - block.Bits())
		if covered(seen[first>>8], first, size) {
			continue
		}
		// /31 和 /32 中所有地址均可抽取。
		if size > 2 {
			first++
			size -= 2
		}
		ip := first + uint32(rng.Intn(int(size)))
		seen[ip>>8] = append(seen[ip>>8], ip)
		samples = append(samples, ip)
	}
	selected = append(selected, interleave(samples, baseIP, count, rng)...)
	if count > 0 && len(selected) > count {
		selected = selected[:count]
	}
	out := make([]string, len(selected))
	for i, ip := range selected {
		out[i] = addr(ip).String()
	}
	return out, nil
}

func readFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("候选文件 %q 必须是普通文件", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("候选文件 %q 超过 1 MiB", path)
	}
	return strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n"), nil
}

func parse(lines []string) ([]uint32, []netip.Prefix, error) {
	var ips []uint32
	var blocks []netip.Prefix
	for i, line := range lines {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		remaining := maxEntries - len(ips) - len(blocks)
		if ip, err := netip.ParseAddr(line); err == nil && ip.Is4() {
			if remaining < 1 {
				return nil, nil, fmt.Errorf("候选项超过 %d 条", maxEntries)
			}
			ips = append(ips, ipv4(ip))
			continue
		}
		p, err := netip.ParsePrefix(line)
		if err != nil || !p.Addr().Is4() {
			return nil, nil, fmt.Errorf("候选列表第 %d 行不是有效的 IPv4 或 IPv4 CIDR", i+1)
		}
		n := 1 << max(0, 24-p.Bits())
		if n > remaining {
			return nil, nil, fmt.Errorf("候选列表第 %d 行展开后超过 %d 条", i+1, maxEntries)
		}
		start := ipv4(p.Masked().Addr())
		for j := 0; j < n; j++ {
			ip := addr(start + uint32(j)*256)
			blocks = append(blocks, netip.PrefixFrom(ip, max(24, p.Bits())))
		}
	}
	return ips, blocks, nil
}

func ipv4(ip netip.Addr) uint32 {
	b := ip.As4()
	return binary.BigEndian.Uint32(b[:])
}

func addr(ip uint32) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], ip)
	return netip.AddrFrom4(b)
}

func covered(existing []uint32, first, size uint32) bool {
	for _, ip := range existing {
		if ip >= first && ip-first < size {
			return true
		}
	}
	return false
}

func interleave(ips []uint32, baseline uint32, count int, rng *rand.Rand) []uint32 {
	// 按首次出现的顺序记下 /20，避免 map 遍历顺序影响种子复现。
	buckets := make(map[uint32][]uint32)
	var keys []uint32
	home := baseline >> 12
	for _, ip := range ips {
		key := ip >> 12
		if len(buckets[key]) == 0 && key != home {
			keys = append(keys, key)
		}
		buckets[key] = append(buckets[key], ip)
	}
	// 网段和段内样本独立打乱，使稀疏 /20 也有相同的入选机会。
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	if len(buckets[home]) > 0 {
		keys = append(keys, home)
	}
	for _, key := range keys {
		ips := buckets[key]
		rng.Shuffle(len(ips), func(i, j int) { ips[i], ips[j] = ips[j], ips[i] })
	}
	// 基准 /20 只从输入网段中取对照。其余名额由各个 /20 轮流提供。
	reserve := 0
	if count == 0 || count >= 4 {
		reserve = 1
	}
	if count >= 16 {
		reserve = 2
	}
	reserve = min(reserve, len(buckets[home]))
	out := make([]uint32, 0, len(ips))
	out = append(out, buckets[home][:reserve]...)
	for round := 0; len(keys) > 0; round++ {
		active := keys[:0]
		for _, key := range keys {
			if key != home || round >= reserve {
				out = append(out, buckets[key][round])
			}
			if round+1 < len(buckets[key]) {
				active = append(active, key)
			}
		}
		keys = active
	}
	return out
}
