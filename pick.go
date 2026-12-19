package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cfst/internal/candidates"
	"cfst/internal/edge"
	"cfst/internal/measure"
	"cfst/internal/tunnel"
)

const settingsFile = ".cfst.local.json"
const externalDownload = "https://proof.ovh.net/files/1Gb.dat"

type localSettings struct {
	Up       string `json:"up"`
	FakeHost string `json:"fakehost"`
	Binary   string `json:"binary"`
	Cipher   string `json:"cipher"`
	Origin   string `json:"origin"`
	Compare  string `json:"compare"`
}
type options struct {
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

func dispatch(args []string) (bool, int) {
	command := "pick"
	// Double-click / absolute path invocations should use the private settings
	// beside the executable, even when launched from another working directory.
	if len(args) == 0 {
		if exe, err := os.Executable(); err == nil {
			dir := filepath.Dir(exe)
			if _, err := os.Stat(filepath.Join(dir, settingsFile)); err == nil {
				if err := os.Chdir(dir); err != nil {
					fmt.Fprintln(os.Stderr, err)
					return true, 1
				}
			}
		}
	}
	if len(args) > 0 {
		switch args[0] {
		case "pick", "check", "serve":
			command, args = args[0], args[1:]
		case "legacy":
			os.Args = append([]string{os.Args[0]}, args[1:]...)
			return false, 0
		case "help", "-h", "--help":
			fmt.Printf("CFST %s · GoWay 线路优选\n  pick    通过 GoWay 实测候选 IP（默认）\n  check   仅验证 WS / WSS 升级\n  serve   在 VPS 上运行双向测速服务\n  legacy  旧版边缘测速、Web 和 daemon\n各命令可加 -h 查看参数。\n", AppVersion)
			return true, 0
		default:
			if legacyFlags(args) {
				return false, 0
			}
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var err error
	if command == "serve" {
		err = serveOrigin(ctx, args)
	} else {
		var o options
		o, err = readOptions(command == "check", args)
		if err == nil {
			err = o.run(ctx)
		}
	}
	if errors.Is(err, flag.ErrHelp) {
		return true, 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "CFST:", err)
		return true, 1
	}
	return true, 0
}

// Legacy mode has a separate scoring model. In particular, never send a
// GoWay WS target or a new pick option to the historical edge download test.
func legacyFlags(args []string) bool {
	legacy := false
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, val, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !inline && i+1 < len(args) {
			val = args[i+1]
		}
		switch name {
		case "fakehost", "up", "key-file", "bin", "origin", "pool", "top", "rounds", "warmup", "cipher", "open", "no-mux", "mux-window":
			return false
		case "goway":
			if strings.HasPrefix(val, "ws://") || strings.HasPrefix(val, "wss://") {
				return false
			}
			legacy = true
		case "profile", "sni", "p", "wsshost", "wsspath", "preset", "daemon", "web", "version", "v", "y", "all", "filter", "dn", "topn", "dlc", "st", "u", "o":
			legacy = true
		case "mode":
			legacy = legacy || val == "normal" || val == "peak"
		}
	}
	return legacy
}

func serveOrigin(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("cfst serve", flag.ContinueOnError)
	listen := f.String("listen", "127.0.0.1:18443", "监听 VPS 本机地址，仅接受来源为本机的连接")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("serve 只接受 -listen IP:端口")
	}
	handler, err := measure.Handler()
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	defer l.Close()
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 180 * time.Second, WriteTimeout: 180 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	fmt.Printf("CFST VPS 双向测速服务 %s，仅接受本机来源。按 Ctrl+C 停止。\n", l.Addr())
	if err = srv.Serve(l); errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func readOptions(check bool, args []string) (options, error) {
	var o options
	var settings localSettings
	if b, err := os.ReadFile(settingsFile); err == nil {
		if json.Unmarshal(b, &settings) != nil {
			return o, fmt.Errorf("%s 格式错误", settingsFile)
		}
	} else if !os.IsNotExist(err) {
		return o, err
	}
	return parseOptions(check, args, settings)
}

func parseOptions(check bool, args []string, settings localSettings) (options, error) {
	o := options{check: check}
	f := flag.NewFlagSet("cfst pick", flag.ContinueOnError)
	if check {
		f.Init("cfst check", flag.ContinueOnError)
	}
	var up string
	f.StringVar(&up, "up", settings.Up, "当前 ws://IPv4:端口[/路径] 或 wss://IPv4:端口[/路径]")
	f.StringVar(&up, "goway", settings.Up, "与 -up 相同")
	f.StringVar(&o.edge.FakeHost, "fakehost", settings.FakeHost, "当前 GoWay -fakehost 域名")
	f.DurationVar(&o.edge.Timeout, "handshake", 5*time.Second, "单次握手超时")
	f.IntVar(&o.edge.Concurrency, "sc", 6, "同时握手数")
	f.IntVar(&o.count, "max", 96, "含基准 IP 的握手数量，1 仅测基准，0 覆盖全部 /24")
	f.StringVar(&o.file, "f", "", "仅从文件读取候选 IPv4 或 CIDR，额外保留基准 IP")
	f.StringVar(&o.compareIP, "compare", settings.Compare, "额外优先复测的 IPv4，指定 -f 时忽略")
	f.Int64Var(&o.seed, "seed", time.Now().UnixNano(), "候选抽样种子")
	var keyFile string
	var open bool
	if !check {
		f.StringVar(&o.client.Binary, "bin", settings.Binary, "GoWay 客户端可执行文件")
		f.StringVar(&keyFile, "key-file", "", "GoWay 密钥文件，默认读取 CFST_GOWAY_KEY 或 .cfst.key")
		f.BoolVar(&open, "open", false, "仅用于服务端明确允许无密钥的情况")
		f.StringVar(&o.client.Cipher, "cipher", settings.Cipher, "GoWay 加密方式，留空为默认，或 aead")
		f.BoolVar(&o.client.NoMux, "no-mux", false, "与 GoWay -no-mux 一致")
		f.IntVar(&o.client.MuxWindow, "mux-window", 0, "与 GoWay -mux-window 一致，单位 KiB")
		f.StringVar(&o.target.Origin, "origin", settings.Origin, "VPS 上 cfst serve 直达 IP:端口")
		f.StringVar(&o.target.URL, "url", "", "隧道出口后的 HTTPS 下载源（默认 OVH），与 -origin 互斥")
		f.StringVar(&o.mode, "mode", "", "up / down / both，VPS 服务默认 both，外部下载源只测 down")
		f.DurationVar(&o.target.Timeout, "timeout", 12*time.Second, "隧道建立与响应超时")
		f.IntVar(&o.pool, "pool", 12, "进入串行快测的 IP 数，0 全选")
		f.IntVar(&o.top, "top", 4, "含基准 IP 的深测名额")
		f.IntVar(&o.quick, "qd", 3, "每个方向快测秒数")
		f.IntVar(&o.duration, "dt", 10, "每个方向每轮深测秒数")
		f.IntVar(&o.warm, "warmup", 2, "每次传输不计入统计的预热秒数")
		f.IntVar(&o.rounds, "rounds", 3, "交错深测轮数")
		f.StringVar(&o.out, "out", "cfst-results", "按批次保存结果的目录")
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
	if err := o.validate(up); err != nil {
		return o, err
	}
	if check {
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

func (o options) run(ctx context.Context) error {
	ranges := CloudflareIPv4Ranges
	if o.compareIP != "" {
		ranges = append([]string{o.compareIP}, ranges...)
	}
	ips, err := candidates.Generate(ranges, o.baseline, o.file, o.count, o.seed)
	if err != nil {
		return err
	}
	fmt.Printf("CFST %s  |  %s  |  %d 个候选  |  seed %d\n", AppVersion, o.up(o.baseline), len(ips), o.seed)
	if !o.check {
		pool := len(ips)
		if o.pool > 0 {
			pool = min(pool, o.pool)
		}
		top := min(pool, o.top)
		seconds := top * o.rounds * (o.duration + o.warm)
		if pool > top {
			seconds += pool * (o.quick + o.warm)
		}
		if o.mode == "both" {
			seconds *= 2
		}
		fmt.Printf("并发握手 %d，串行测速最多 %d 个，深测 %d 个 × %d 轮 × %ds，预热 %ds。\n", o.edge.Concurrency, pool, top, o.rounds, o.duration, o.warm)
		fmt.Printf("满额传输 %d 秒（另计连接和重试），若均速 30 MiB/s 则约 %.1f GiB。按 Ctrl+C 停止。\n", seconds, float64(seconds)*30/1024)
	}
	nodes, err := edge.Discover(ctx, o.edge, ips, func(n, ok int) {
		if n%16 == 0 || n == len(ips) {
			fmt.Printf("握手 %d/%d，通过 %d\n", n, len(ips), ok)
		}
	})
	if err != nil {
		return err
	}
	if o.check {
		for _, n := range edge.Select(nodes, o.baseline, 0) {
			fmt.Printf("%-15s  %-4s  %6d ms\n", n.IP, n.Colo, n.Latency.Milliseconds())
		}
		fmt.Println("仅 WebSocket 握手通过，未验证 GoWay 认证或吞吐。")
		return nil
	}
	return o.compare(ctx, nodes)
}

func (o options) up(ip string) string {
	scheme := "ws"
	if o.edge.TLS {
		scheme = "wss"
	}
	return fmt.Sprintf("%s://%s:%d%s", scheme, ip, o.edge.Port, o.edge.Path)
}
