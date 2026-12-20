package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cfst/internal/edge"
	"cfst/internal/measure"
	"cfst/internal/tunnel"
)

const settingsFile = ".cfst.local.json"
const externalDownload = "https://proof.ovh.net/files/1Gb.dat"
const resultsDir = "cfst-results"

type localSettings struct {
	Up       string `json:"up"`
	FakeHost string `json:"fakehost"`
	Binary   string `json:"binary"`
	Cipher   string `json:"cipher"`
	Origin   string `json:"origin"`
	Compare  string `json:"compare"`
}
type options struct {
	live                                            *liveProgress
	useHistory                                      bool
	neighbors                                       int
	preferred                                       []string
	compareIP                                       string
	baseline                                        string
	edge                                            edge.Config
	client                                          tunnel.Config
	target                                          measure.Target
	check                                           bool
	file, out, mode                                 string
	count, pool, top, rounds, quick, duration, warm int
	seed                                            int64
}

func readLocalSettings() (localSettings, error) {
	var settings localSettings
	if b, err := os.ReadFile(settingsFile); err == nil {
		if json.Unmarshal(b, &settings) != nil {
			return localSettings{}, fmt.Errorf("%s 格式错误", settingsFile)
		}
	} else if !os.IsNotExist(err) {
		return localSettings{}, err
	}
	return settings, nil
}

func readOptions(check bool, args []string) (options, error) {
	settings, err := readLocalSettings()
	if err != nil {
		return options{}, err
	}
	return parseOptions(check, args, settings)
}

func defaultOptions(settings localSettings) options {
	return options{
		count: 128, pool: 24, neighbors: 6, top: 6, rounds: 3,
		quick: 3, duration: 10, warm: 2, useHistory: true,
		edge:   edge.Config{Concurrency: 6, Timeout: 5 * time.Second, FakeHost: settings.FakeHost},
		client: tunnel.Config{Binary: settings.Binary, Cipher: settings.Cipher},
		target: measure.Target{Origin: settings.Origin, Timeout: 12 * time.Second},
		out:    resultsDir, seed: time.Now().UnixNano(), compareIP: settings.Compare,
	}
}

func parseOptions(check bool, args []string, settings localSettings) (options, error) {
	o := defaultOptions(settings)
	o.check = check
	f := flag.NewFlagSet("cfst pick", flag.ContinueOnError)
	if check {
		f.Init("cfst check", flag.ContinueOnError)
	}
	var up string
	f.StringVar(&up, "up", settings.Up, "当前 ws://IPv4:端口[/路径] 或 wss://IPv4:端口[/路径]")
	f.StringVar(&up, "goway", settings.Up, "与 -up 相同")
	f.StringVar(&o.edge.FakeHost, "fakehost", settings.FakeHost, "当前 GoWay -fakehost 域名")
	f.DurationVar(&o.edge.Timeout, "handshake", o.edge.Timeout, "单次握手超时")
	f.IntVar(&o.edge.Concurrency, "sc", o.edge.Concurrency, "同时握手数")
	f.IntVar(&o.count, "max", o.count, "含基准 IP 的握手数量，1 仅测基准，0 覆盖全部 /24")
	f.StringVar(&o.file, "f", "", "仅从文件读取候选 IPv4 或 CIDR，额外保留基准 IP")
	f.StringVar(&o.compareIP, "compare", settings.Compare, "额外优先复测的 IPv4，指定 -f 时忽略")
	f.Int64Var(&o.seed, "seed", o.seed, "候选抽样种子")
	var keyFile string
	var open bool
	if !check {
		f.BoolVar(&o.useHistory, "history", o.useHistory, "优先复测近 7 天相同线路的高速 IP")
		f.IntVar(&o.neighbors, "neighbors", o.neighbors, "快测预算中用于高速 /20 网段的名额，0 关闭")
		f.StringVar(&o.client.Binary, "bin", settings.Binary, "GoWay 客户端可执行文件")
		f.StringVar(&keyFile, "key-file", "", "GoWay 密钥文件，默认读取 CFST_GOWAY_KEY 或 .cfst.key")
		f.BoolVar(&open, "open", false, "仅用于服务端明确允许无密钥的情况")
		f.StringVar(&o.client.Cipher, "cipher", settings.Cipher, "GoWay 加密方式，留空为默认，或 aead")
		f.BoolVar(&o.client.NoMux, "no-mux", false, "与 GoWay -no-mux 一致")
		f.IntVar(&o.client.MuxWindow, "mux-window", 0, "与 GoWay -mux-window 一致，单位 KiB")
		f.StringVar(&o.target.Origin, "origin", settings.Origin, "VPS 上 cfst serve 直达 IP:端口")
		f.StringVar(&o.target.URL, "url", "", "隧道出口后的 HTTPS 下载源（默认 OVH），与 -origin 互斥")
		f.StringVar(&o.mode, "mode", "", "up / down / both，VPS 服务默认 both，外部下载源只测 down")
		f.DurationVar(&o.target.Timeout, "timeout", o.target.Timeout, "隧道建立与响应超时")
		f.IntVar(&o.pool, "pool", o.pool, "进入串行快测的 IP 数，0 全选")
		f.IntVar(&o.top, "top", o.top, "含基准 IP 的深测名额")
		f.IntVar(&o.quick, "qd", o.quick, "每个方向快测秒数")
		f.IntVar(&o.duration, "dt", o.duration, "每个方向每轮深测秒数")
		f.IntVar(&o.warm, "warmup", o.warm, "每次传输不计入统计的预热秒数")
		f.IntVar(&o.rounds, "rounds", o.rounds, "交错深测轮数")
		f.StringVar(&o.out, "out", o.out, "按批次保存结果的目录")
	}
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if f.NArg() != 0 {
		return o, errors.New("参数格式错误，运行 cfst pick -h 查看用法")
	}
	// A saved comparison belongs to the original endpoint. Do not silently
	// include it when the user specifies a different deployment.
	if up != settings.Up || o.edge.FakeHost != settings.FakeHost {
		explicit := false
		f.Visit(func(f *flag.Flag) {
			if f.Name == "compare" {
				explicit = true
			}
		})
		if !explicit {
			o.compareIP = ""
		}
	}
	return o.prepare(up, keyFile, open)
}

func (o options) prepare(up, keyFile string, open bool) (options, error) {
	if err := o.validate(up); err != nil {
		return o, err
	}
	if o.check {
		return o, nil
	}
	if o.client.Binary == "" {
		o.client.Binary = "goway"
	}
	bin, err := exec.LookPath(o.client.Binary)
	if err != nil {
		return o, fmt.Errorf("找不到 GoWay 客户端，请指定 -bin: %w", err)
	}
	o.client.Binary, err = filepath.Abs(bin)
	if err != nil {
		return o, err
	}
	if open {
		if keyFile != "" || o.client.Cipher == "aead" {
			return o, errors.New("-open 不可搭配密钥文件或 aead")
		}
		return o, nil
	}
	if keyFile == "" {
		o.client.Key = os.Getenv("CFST_GOWAY_KEY")
	}
	if o.client.Key == "" {
		if keyFile == "" {
			keyFile = ".cfst.key"
		}
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return o, fmt.Errorf("无法读取 GoWay 密钥文件，请设置 -key-file 或 CFST_GOWAY_KEY: %w", err)
		}
		o.client.Key = strings.TrimRight(strings.TrimPrefix(string(b), "\ufeff"), "\r\n")
	}
	if strings.TrimSpace(o.client.Key) == "" || strings.ContainsAny(o.client.Key, "\r\n\x00") {
		return o, errors.New("GoWay 密钥文件需为 UTF-8 单行文本")
	}
	return o, nil
}

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?$`)
var pathPattern = regexp.MustCompile(`^/[A-Za-z0-9/_.~-]*$`)

func (o *options) validate(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !(u.Scheme == "ws" || u.Scheme == "wss") || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return errors.New("需要 -up ws://IPv4:端口[/路径] 及 -fakehost 域名，不支持查询参数或片段")
	}
	addr, err := netip.ParseAddrPort(u.Host)
	if err != nil || !addr.Addr().Is4() || addr.Port() == 0 || addr.Addr().IsUnspecified() || addr.Addr().IsMulticast() {
		return errors.New("-up 必须包含基准 IPv4 地址和端口")
	}
	o.baseline = addr.Addr().String()
	if o.file != "" || o.count == 1 || o.compareIP == o.baseline {
		o.compareIP = ""
	} else if o.compareIP != "" {
		ip, err := netip.ParseAddr(o.compareIP)
		if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() {
			return errors.New("-compare 需要有效的对照 IPv4")
		}
	}
	if !hostPattern.MatchString(o.edge.FakeHost) {
		return errors.New("请设置有效的 -fakehost，例如 gw.example.com")
	}
	if _, p, ok := strings.Cut(o.edge.FakeHost, ":"); ok {
		if n, _ := strconv.Atoi(p); n < 1 || n > 65535 {
			return errors.New("fakehost 端口错误")
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if !pathPattern.MatchString(u.Path) {
		return errors.New("GoWay 路径仅支持 / 和字母、数字、_ . ~ -")
	}
	o.edge.Port, o.edge.TLS, o.edge.Path = int(addr.Port()), u.Scheme == "wss", u.Path
	if o.count < 0 || o.edge.Concurrency < 1 || o.edge.Concurrency > 64 || o.edge.Timeout <= 0 || o.edge.Timeout > time.Minute {
		return errors.New("握手参数无效，要求 max ≥ 0，sc 为 1–64，超时不超过 1 分钟")
	}
	if o.check {
		return nil
	}
	if o.neighbors < 0 || o.neighbors > 64 {
		return errors.New("-neighbors 范围为 0–64")
	}
	if o.warm < 0 || o.warm > 30 || o.quick < 1 || o.duration < 1 || o.duration > measure.MaxSeconds-o.warm || o.quick > measure.MaxSeconds-o.warm || o.pool < 0 || o.top < 1 || o.rounds < 1 || o.rounds > 30 || o.out == "" || o.target.Timeout <= 0 || o.target.Timeout > time.Minute {
		return errors.New("请检查测试规模和时长，轮数 1–30，单次含预热最长 120 秒，超时不超过 1 分钟")
	}
	if o.client.Cipher != "" && o.client.Cipher != "aead" && o.client.Cipher != "xor" {
		return errors.New("仅支持默认加密或 -cipher aead")
	}
	if m := o.client.MuxWindow; m != 0 && (m < 64 || m > 1048576) {
		return errors.New("mux-window 需为 0 或 64–1048576")
	}
	o.client.TLS, o.client.FakeHost, o.client.Path, o.client.Timeout = o.edge.TLS, o.edge.FakeHost, u.Path, o.target.Timeout
	if o.target.Origin != "" {
		a, e := netip.ParseAddrPort(o.target.Origin)
		if e != nil || a.Port() == 0 || a.Addr().IsUnspecified() || a.Addr().IsMulticast() || o.target.URL != "" {
			return errors.New("-origin 需要 VPS 上的 IP:端口，不可同时指定 -url")
		}
		o.client.AllowLocal = a.Addr().IsLoopback() || a.Addr().IsPrivate()
		if o.mode == "" {
			o.mode = "both"
		}
	} else {
		if o.mode == "" {
			o.mode = "down"
		}
		if o.mode != "down" {
			return errors.New("上传或双向测试需要 -origin 指向 VPS 上的 cfst serve")
		}
		if o.target.URL == "" {
			o.target.URL = externalDownload
		}
		src, e := url.Parse(o.target.URL)
		if e != nil || src.Scheme != "https" || src.Hostname() == "" || src.User != nil || src.Fragment != "" {
			return errors.New("-url 需要 HTTPS 下载地址")
		}
	}
	if o.mode != "down" && o.mode != "up" && o.mode != "both" {
		return errors.New("-mode 支持 down、up 或 both")
	}
	return nil
}

func (o options) up(ip string) string {
	scheme := "ws"
	if o.edge.TLS {
		scheme = "wss"
	}
	return fmt.Sprintf("%s://%s:%d%s", scheme, ip, o.edge.Port, o.edge.Path)
}
