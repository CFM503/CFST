package edge

import (
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func localServer(t *testing.T, handler http.HandlerFunc, secure bool) (Config, string, *httptest.Server) {
	t.Helper()
	s := httptest.NewUnstartedServer(handler)
	if secure {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	addr := s.Listener.Addr().(*net.TCPAddr)
	return Config{FakeHost: "example.com", Port: addr.Port, TLS: secure, Timeout: 3 * time.Second}, addr.IP.String(), s
}

func upgrade(h http.Header, key string) {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	h.Set("Sec-WebSocket-Accept", base64.StdEncoding.EncodeToString(sum[:]))
	h.Set("Upgrade", "WebSocket")
	h.Set("Connection", "keep-alive, Upgrade")
	h.Set("CF-Ray", "12345-Sin")
}

func TestProbeWS(t *testing.T) {
	cfg, ip, _ := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Sec-WebSocket-Key")
		raw, err := base64.StdEncoding.DecodeString(key)
		if r.Method != "GET" || r.RequestURI != "/" || r.Host != "example.com" ||
			r.Header.Get("Origin") != "http://example.com" || r.Header.Get("Connection") != "Upgrade" ||
			r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Sec-WebSocket-Version") != "13" ||
			len(raw) != 16 || err != nil {
			t.Errorf("unexpected handshake %v", r)
		}
		upgrade(w.Header(), key)
		w.WriteHeader(101)
	}, false)
	c, err := Probe(context.Background(), cfg, ip)
	if err != nil || c.IP != ip || c.Colo != "SIN" || c.Latency <= 0 {
		t.Fatalf("candidate %+v, error %v", c, err)
	}
}

func TestProbeWSS(t *testing.T) {
	cfg, ip, s := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "example.com" || r.RequestURI != "/path" || r.Host != "example.com:8443" ||
			r.Header.Get("Origin") != "https://example.com" {
			t.Errorf("unexpected TLS handshake %v", r)
		}
		upgrade(w.Header(), r.Header.Get("Sec-WebSocket-Key"))
		w.WriteHeader(101)
	}, true)
	cfg.Path, cfg.FakeHost = "/path", "example.com:8443"
	roots := x509.NewCertPool()
	if _, err := probe(context.Background(), cfg, ip, roots); err == nil {
		t.Fatal("untrusted certificate was accepted")
	}
	roots.AddCert(s.Certificate())
	if _, err := probe(context.Background(), cfg, ip, roots); err != nil {
		t.Fatalf("trusted certificate rejected: %v", err)
	}
	cfg.FakeHost = "mismatch.invalid"
	if _, err := probe(context.Background(), cfg, ip, roots); err == nil {
		t.Fatal("hostname mismatch was accepted")
	}
}

func TestRejectInvalidHandshake(t *testing.T) {
	cfg, ip, _ := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		upgrade(h, r.Header.Get("Sec-WebSocket-Key"))
		switch r.URL.Path {
		case "/redirect":
			h.Set("Location", "/success")
			w.WriteHeader(302)
			return
		case "/connection":
			h.Set("Connection", "upgrades")
		case "/upgrade":
			h.Del("Upgrade")
		case "/accept":
			h.Set("Sec-WebSocket-Accept", "invalid")
		case "/duplicate":
			h.Add("Sec-WebSocket-Accept", "invalid")
		case "/oversized":
			h.Set("Padding", strings.Repeat("a", 24<<10))
		}
		w.WriteHeader(101)
	}, false)
	for _, path := range []string{"/redirect", "/connection", "/upgrade", "/accept", "/duplicate", "/oversized"} {
		cfg.Path = path
		if _, err := Probe(context.Background(), cfg, ip); err == nil {
			t.Errorf("%s: malformed handshake accepted", path)
		}
	}
	if _, err := Probe(context.Background(), cfg, "localhost"); err == nil {
		t.Error("accepted a hostname instead of a fixed IP")
	}
}

func TestDiscoverProgress(t *testing.T) {
	var active atomic.Int32
	cfg, ip, _ := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		if active.Add(1) > 2 {
			t.Error("exceeded configured concurrency")
		}
		defer active.Add(-1)
		time.Sleep(5 * time.Millisecond)
		upgrade(w.Header(), r.Header.Get("Sec-WebSocket-Key"))
		w.WriteHeader(101)
	}, false)
	cfg.Concurrency = 2
	done, ok := 0, 0
	found, err := Discover(context.Background(), cfg, []string{ip, ip, "invalid", ip, ip}, func(n, passed int) {
		if n != done+1 || passed < ok || passed > n {
			t.Errorf("unexpected progress %d, %d after %d, %d", n, passed, done, ok)
		}
		done, ok = n, passed
	})
	if err != nil || done != 5 || ok != 4 || len(found) != 4 {
		t.Fatalf("done %d, passed %d, found %d, error %v", done, ok, len(found), err)
	}
	for _, ips := range [][]string{nil, {"invalid"}} {
		if _, err := Discover(context.Background(), cfg, ips, nil); err == nil {
			t.Error("missing error for no available edges")
		}
	}
}

func TestDiscoverCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg, ip, _ := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			cancel()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
			t.Error("probe left a request open")
		}
	}, false)
	if _, err := Discover(ctx, cfg, []string{ip, ip}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled discovery returned %v", err)
	}
	cfg.Path, cfg.Timeout = "/timeout", 50*time.Millisecond
	if _, err := Probe(context.Background(), cfg, ip); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed out probe returned %v", err)
	}
}
