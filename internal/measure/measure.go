// Package measure records single-stream application data at the receiving end.
// The transport is supplied by the caller. There is no direct-dial fallback.
package measure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"cfst/internal/ranking"
)

const (
	MaxSeconds  = 120
	mib         = 1024 * 1024
	prefix      = "/cfst/v1/"
	nonceHeader = "X-CFST-Nonce"
)

type DialFunc func(context.Context, string, string) (net.Conn, error)
type Target struct {
	Origin  string // VPS host:port for cfst serve
	URL     string // optional HTTPS download further upstream
	Timeout time.Duration
}

// A source-side rate limit says nothing about the edge under test.
type RateLimit struct{ Wait time.Duration }

func (e *RateLimit) Error() string { return "测速源 HTTP 429" }

func retryDelay(header string, now time.Time) time.Duration {
	if when, err := http.ParseTime(header); err == nil && when.After(now) {
		return when.Sub(now)
	}
	if seconds, err := strconv.ParseUint(header, 10, 32); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return 20 * time.Second
}

type receipt struct {
	Bytes    int64
	Measured int64
	Seconds  float64
	Bins     []int64
}

// The first byte starts the clock. Count wall time even if the peer goes idle.
// Only full one-second buckets are used for P10. A tail still counts in the mean.
type receiver struct {
	first time.Time
	warm  int
	receipt
}

func (r *receiver) add(now time.Time, n int) {
	if r.first.IsZero() {
		r.first = now
	}
	r.Bytes += int64(n)
	bin := int(now.Sub(r.first)/time.Second) - r.warm
	if bin < 0 {
		return
	}
	if bin < len(r.Bins) {
		r.Bins[bin] += int64(n)
	}
	r.Measured += int64(n)
}

func (r receipt) sample(minSecs float64) (ranking.Sample, error) {
	if r.Seconds < minSecs || r.Seconds <= 0 || math.IsNaN(r.Seconds) || math.IsInf(r.Seconds, 0) ||
		r.Seconds > MaxSeconds+60 || r.Measured <= 0 || r.Measured > r.Bytes {
		return ranking.Sample{}, fmt.Errorf("有效采样不足 (%.2fs, %d 字节)", r.Seconds, r.Measured)
	}
	n := int(r.Seconds)
	if n < 1 || n > len(r.Bins) {
		return ranking.Sample{}, errors.New("缺少完整的秒级采样")
	}
	values := make([]float64, n)
	sample := ranking.Sample{Rate: float64(r.Measured) / mib / r.Seconds}
	var total int64
	for i, b := range r.Bins[:n] {
		if b < 0 || b > r.Measured-total {
			return ranking.Sample{}, errors.New("接收端计数不一致")
		}
		total += b
		if b == 0 {
			sample.Stalls++
		}
		values[i] = float64(b) / mib
	}
	if total == 0 {
		return ranking.Sample{}, errors.New("整秒窗口内未收到数据")
	}
	sort.Float64s(values)
	k := float64(n-1) * 0.10
	a := int(k)
	sample.P10 = values[a] + (values[min(a+1, n-1)]-values[a])*(k-float64(a))
	return sample, nil
}

func (t Target) Run(ctx context.Context, dial DialFunc, upload bool, warm, seconds int) (ranking.Sample, int64, error) {
	var empty ranking.Sample
	if dial == nil || seconds < 1 || warm < 0 || warm > MaxSeconds || seconds > MaxSeconds-warm || t.Timeout <= 0 ||
		(t.Origin == "") == (t.URL == "") || (upload && t.Origin == "") {
		return empty, 0, errors.New("测速配置无效，上传需要 VPS 测速服务")
	}
	// One HTTP request, no redirects, retries, environment proxies or compression.
	tr := &http.Transport{DialContext: dial, DisableCompression: true, DisableKeepAlives: true,
		TLSHandshakeTimeout: t.Timeout, MaxResponseHeaderBytes: 32 << 10}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(warm+seconds)*time.Second+2*t.Timeout)
	defer cancel()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return empty, 0, err
	}
	token := hex.EncodeToString(nonce[:])
	method, u := http.MethodGet, t.URL
	var body *source
	var reqBody io.Reader
	if t.Origin != "" {
		action := "down"
		if upload {
			method, action = http.MethodPost, "up"
			body = &source{duration: time.Duration(warm+seconds) * time.Second, done: make(chan struct{})}
			reqBody = body
		}
		u = fmt.Sprintf("http://%s%s%s?warm=%d&seconds=%d&id=%s", t.Origin, prefix, action, warm, seconds, token)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reqBody)
	if err != nil {
		return empty, 0, err
	}
	req.Header.Set("Cache-Control", "no-cache, no-store")
	req.Header.Set("Accept-Encoding", "identity")
	if upload {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Expect", "100-continue")
		tr.ExpectContinueTimeout = t.Timeout
	} else {
		tr.ResponseHeaderTimeout = t.Timeout
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return empty, 0, fmt.Errorf("隧道内请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return empty, 0, &RateLimit{Wait: retryDelay(resp.Header.Get("Retry-After"), time.Now())}
	}
	if resp.StatusCode != http.StatusOK {
		return empty, 0, fmt.Errorf("测速源 HTTP %d", resp.StatusCode)
	}
	if t.Origin != "" && resp.Header.Get(nonceHeader) != token {
		return empty, 0, errors.New("VPS 回执标识错误，请检查 cfst serve 地址和版本")
	}
	if upload {
		var ack receipt
		if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&ack); err != nil {
			return empty, 0, fmt.Errorf("读取 VPS 回执: %w", err)
		}
		select {
		case <-body.done:
		default:
			return empty, 0, errors.New("VPS 过早返回上传回执")
		}
		if ack.Bytes != body.sent {
			return empty, 0, fmt.Errorf("VPS 确认 %d 字节，本机发送 %d", ack.Bytes, body.sent)
		}
		// A large local send buffer cannot increase the receiver-reported rate.
		// A partial last second can arise from different arrival times at the VPS.
		// The sender kept sending for the full window. Avoid overstating
		// throughput when the receiver's first packet arrived in a burst.
		if ack.Seconds >= float64(seconds)-0.5 && ack.Seconds < float64(seconds) {
			ack.Seconds = float64(seconds)
		}
		sample, err := ack.sample(float64(seconds))
		return sample, ack.Bytes, err
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	enc := strings.ToLower(resp.Header.Get("Content-Encoding"))
	if strings.HasPrefix(contentType, "text/") || strings.Contains(contentType, "json") || strings.Contains(contentType, "xml") || (enc != "" && enc != "identity") {
		return empty, 0, errors.New("测速源返回文本、错误页或压缩数据")
	}
	r := receiver{warm: warm, receipt: receipt{Bins: make([]int64, seconds)}}
	buf := make([]byte, 64<<10)
	timer := time.AfterFunc(t.Timeout, cancel)
	defer func() { timer.Stop() }()
	var end time.Time
	for {
		n, readErr := resp.Body.Read(buf)
		now := time.Now()
		if n > 0 && end.IsZero() {
			if !timer.Stop() {
				return empty, 0, errors.New("等待下载首字节超时")
			}
			d := time.Duration(warm+seconds) * time.Second
			end = now.Add(d)
			timer = time.AfterFunc(d, cancel)
		}
		if !end.IsZero() && !now.Before(end) {
			break
		}
		if n > 0 {
			r.add(now, n)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return empty, r.Bytes, errors.New("下载提前结束，请使用更大的文件或缩短测试时间")
			}
			return empty, r.Bytes, fmt.Errorf("下载中断: %w", readErr)
		}
	}
	r.Seconds = float64(seconds)
	sample, err := r.sample(float64(seconds))
	return sample, r.Bytes, err
}

// Incompressible test payload, generated once and shared read-only.
var payload = func() []byte {
	b := make([]byte, 256<<10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}()

type source struct {
	duration time.Duration
	end      time.Time
	sent     int64
	done     chan struct{}
}

func (s *source) Read(p []byte) (int, error) {
	if s.end.IsZero() {
		s.end = time.Now().Add(s.duration)
	}
	if !time.Now().Before(s.end) {
		select {
		case <-s.done:
		default:
			close(s.done)
		}
		return 0, io.EOF
	}
	n := copy(p, payload)
	s.sent += int64(n)
	return n, nil
}

// Handler allows only connections originating from this host. This also works
// via the VPS's own public interface IP without unlocking LAN targets in GoWay.
func Handler() (http.Handler, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, a := range addrs {
		if ip, _, e := net.ParseCIDR(a.String()); e == nil {
			own[ip.String()] = true
		}
	}
	slots := make(chan struct{}, 2)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, _, _ := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(peer)
		if ip == nil || !(ip.IsLoopback() || own[ip.String()]) {
			http.Error(w, "local peers only", http.StatusForbidden)
			return
		}
		q := r.URL.Query()
		warm, e1 := strconv.Atoi(q.Get("warm"))
		seconds, e2 := strconv.Atoi(q.Get("seconds"))
		id := q.Get("id")
		raw, e3 := hex.DecodeString(id)
		if e1 != nil || e2 != nil || e3 != nil || len(raw) != 16 || warm < 0 || warm > MaxSeconds || seconds < 1 || seconds > MaxSeconds-warm {
			http.Error(w, "invalid measurement", 400)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 429)
			return
		}
		w.Header().Set("Cache-Control", "no-store, no-transform")
		w.Header().Set(nonceHeader, id)
		switch {
		case r.Method == "GET" && r.URL.Path == prefix+"down":
			w.Header().Set("Content-Type", "application/octet-stream")
			end := time.Now().Add(time.Duration(warm+seconds+10) * time.Second)
			for time.Now().Before(end) {
				if _, err := w.Write(payload); err != nil {
					return
				}
			}
		case r.Method == "POST" && r.URL.Path == prefix+"up":
			rx := receiver{warm: warm, receipt: receipt{Bins: make([]int64, seconds+60)}}
			// Go's HTTP server returns 100 Continue on the first body read.
			buf := make([]byte, 64<<10)
			for {
				n, err := r.Body.Read(buf)
				if n > 0 {
					rx.add(time.Now(), n)
				}
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, "incomplete body", 400)
					return
				}
			}
			if rx.first.IsZero() {
				http.Error(w, "empty body", 400)
				return
			}
			rx.Seconds = time.Since(rx.first).Seconds() - float64(warm)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rx.receipt)
		default:
			http.NotFound(w, r)
		}
	}), nil
}
