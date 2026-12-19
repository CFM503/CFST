// Package edge checks WebSocket reachability before the GoWay throughput tests.
package edge

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Config struct {
	FakeHost, Path string
	Port           int
	TLS            bool
	Timeout        time.Duration
	Concurrency    int
}

type Candidate struct {
	IP, Colo string
	Latency  time.Duration
}

// Probe dials only ip. A successful upgrade does not establish GoWay auth.
func Probe(ctx context.Context, cfg Config, ip string) (Candidate, error) {
	return probe(ctx, cfg, ip, nil)
}

func probe(ctx context.Context, cfg Config, ip string, roots *x509.CertPool) (Candidate, error) {
	if _, err := netip.ParseAddr(ip); err != nil {
		return Candidate{}, errors.New("候选地址必须是 IP")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	u := url.URL{Scheme: "http", Host: cfg.FakeHost, Path: cfg.Path}
	if cfg.TLS {
		u.Scheme = "https"
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if u.Hostname() == "" || strings.ContainsAny(u.Host, " /?#@\t\r\n") || !strings.HasPrefix(u.Path, "/") {
		return Candidate{}, errors.New("无效的 WebSocket Host 或路径")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Candidate{}, errors.New("无法构造 WebSocket 握手请求")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Candidate{}, err
	}
	key := base64.StdEncoding.EncodeToString(nonce[:])
	// GoWay preserves the explicit fakehost port in Host only.
	req.Host = cfg.FakeHost
	req.Header.Set("Origin", u.Scheme+"://"+u.Hostname())
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", key)

	addr := net.JoinHostPort(ip, strconv.Itoa(cfg.Port))
	tr := &http.Transport{
		// Bound the dial to this probe even when the transport detaches it.
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", addr)
		},
		DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
			d := tls.Dialer{Config: &tls.Config{
				ServerName: u.Hostname(), MinVersion: tls.VersionTLS12, RootCAs: roots,
			}}
			return d.DialContext(ctx, "tcp", addr)
		},
		MaxResponseHeaderBytes: 16 << 10,
		DisableCompression:     true,
	}
	defer tr.CloseIdleConnections()
	start := time.Now()
	// RoundTrip never follows redirects or resolves a different edge.
	resp, err := tr.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return Candidate{}, ctx.Err()
		}
		var verify *tls.CertificateVerificationError
		if errors.As(err, &verify) {
			return Candidate{}, errors.New("WSS 证书校验失败")
		}
		return Candidate{}, errors.New("WebSocket 连接或握手响应异常")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return Candidate{}, fmt.Errorf("WebSocket 握手返回 HTTP %d", resp.StatusCode)
	}
	if !hasToken(resp.Header.Values("Upgrade"), "websocket") || !hasToken(resp.Header.Values("Connection"), "upgrade") {
		return Candidate{}, errors.New("WebSocket 升级响应头无效")
	}
	// RFC 6455 section 4.2.2.
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := resp.Header.Values("Sec-WebSocket-Accept")
	if len(accept) != 1 || accept[0] != base64.StdEncoding.EncodeToString(sum[:]) {
		return Candidate{}, errors.New("Sec-WebSocket-Accept 校验失败")
	}
	return Candidate{IP: ip, Colo: rayColo(resp.Header.Get("CF-Ray")), Latency: time.Since(start)}, nil
}

func hasToken(values []string, want string) bool {
	for _, s := range values {
		for _, token := range strings.Split(s, ",") {
			if strings.EqualFold(strings.TrimSpace(token), want) {
				return true
			}
		}
	}
	return false
}

func rayColo(ray string) string {
	_, colo, ok := strings.Cut(ray, "-")
	colo = strings.ToUpper(colo)
	if !ok || len(colo) != 3 {
		return ""
	}
	for _, r := range colo {
		if r < 'A' || r > 'Z' {
			return ""
		}
	}
	return colo
}

// Discover reports completed attempts serially. A cancelled discovery never
// returns a partial set that could accidentally feed a throughput comparison.
func Discover(ctx context.Context, cfg Config, ips []string, progress func(done, ok int)) ([]Candidate, error) {
	var (
		next     atomic.Int64
		wg       sync.WaitGroup
		mu       sync.Mutex
		found    []Candidate
		done     int
		firstErr error
	)
	workers := min(len(ips), max(1, cfg.Concurrency))
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				idx := int(next.Add(1)) - 1
				if idx >= len(ips) {
					return
				}
				candidate, err := Probe(ctx, cfg, ips[idx])
				mu.Lock()
				if err == nil {
					found = append(found, candidate)
				} else if firstErr == nil {
					firstErr = err
				}
				done++
				if progress != nil {
					progress(done, len(found))
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(found) == 0 {
		if firstErr != nil {
			return nil, fmt.Errorf("没有 IP 通过 WebSocket 握手，首个错误为 %w", firstErr)
		}
		return nil, errors.New("没有待检测的 IP")
	}
	return found, nil
}
