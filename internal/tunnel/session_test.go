package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func listenLoopback(t *testing.T) *net.TCPListener {
	t.Helper()
	l, err := net.Listen("tcp4", loopback)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l.(*net.TCPListener)
}

func TestGoWayArgs(t *testing.T) {
	cfg := Config{FakeHost: "test.example", Path: "/edge"}
	got := cfg.args("127.0.0.1:9000", 9999)
	want := []string{"-p", "127.0.0.1:9000", "-up", "ws://localhost:9999/edge",
		"-fakehost", "test.example", "-mux-sessions", "1", "-log", "ERROR"}
	if !slices.Equal(got, want) {
		t.Errorf("wrong GoWay defaults: %v", got)
	}
	cfg.TLS, cfg.NoMux, cfg.AllowLocal = true, true, true
	cfg.Cipher = "aead"
	cfg.MuxWindow = 256
	got = cfg.args("127.0.0.1:9000", 9999)
	want[3] = "wss://localhost:9999/edge"
	want = append(want, "-cipher", "aead", "-verify-ssl", "-no-mux", "-mux-window", "256", "-no-block-local")
	if !slices.Equal(got, want) {
		t.Errorf("wrong GoWay WSS arguments: %v", got)
	}
}

func TestRelaySkipsEmptyProbeAndCountsBothDirections(t *testing.T) {
	edge := listenLoopback(t)
	relay := listenLoopback(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	s := &Session{ctx: ctx, cancel: cancel, timeout: time.Second, done: make(chan struct{})}
	go func() {
		s.serve(relay, edge.Addr().String())
		close(s.done)
	}()
	t.Cleanup(func() {
		relay.Close()
		s.Close()
	})
	dial := func() net.Conn {
		c, err := net.DialTimeout("tcp", relay.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		t.Cleanup(func() { c.Close() })
		return c
	}
	probe := dial()
	probe.(*net.TCPConn).CloseWrite()
	if _, err := probe.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected empty probe to close, got %v", err)
	}
	client := dial()
	if _, err := client.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	edge.SetDeadline(time.Now().Add(3 * time.Second))
	peer, err := edge.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	var buf [7]byte
	if _, err := io.ReadFull(peer, buf[:]); err != nil || string(buf[:]) != "request" {
		t.Fatalf("unexpected first connection at edge: %q %v", buf[:], err)
	}
	if _, err := peer.Write([]byte("reply")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(client, buf[:5]); err != nil || string(buf[:5]) != "reply" {
		t.Fatalf("unexpected reply: %q %v", buf[:5], err)
	}
	cancel(context.Canceled)
	if _, err := peer.Read(buf[:]); err == nil {
		t.Error("edge stayed open after cancel")
	}
	relay.Close()
	s.Close()
	if up, down := s.Bytes(); up != 7 || down != 5 {
		t.Fatalf("got %d upload, %d download", up, down)
	}
}

func TestGoWayStartErrors(t *testing.T) {
	cfg := Config{Binary: "missing-goway-binary-for-tests", Key: "test-credential", FakeHost: "localhost"}
	for _, addr := range []string{"localhost:2052", "127.0.0.1:0", "127.0.0.1:2052"} {
		s, err := Start(context.Background(), cfg, addr)
		if err == nil {
			s.Close()
			t.Fatal("expected invalid config or missing binary error")
		}
		if strings.Contains(err.Error(), cfg.Key) {
			t.Fatal("credential included in start error")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Start(ctx, cfg, "127.0.0.1:2052"); !errors.Is(err, context.Canceled) {
		t.Fatalf("want canceled start, got %v", err)
	}
}

// Opt-in integration test. Both GoWay processes and the origin use loopback.
func TestGoWayLoopback(t *testing.T) {
	binary := os.Getenv("CFST_TEST_GOWAY")
	if binary == "" {
		t.Skip("set CFST_TEST_GOWAY to a local GoWay executable")
	}
	cfg := Config{Binary: binary, Key: "loopback-test-only", FakeHost: "localhost",
		Cipher: "aead", AllowLocal: true, Timeout: 4 * time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	l := listenLoopback(t)
	address := l.Addr().String()
	l.Close()
	server := exec.CommandContext(ctx, binary, "-p", address, "-k", cfg.Key, "-cipher", cfg.Cipher,
		"-no-server-block-local", "-log", "ERROR")
	hideWindow(server)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		server.Wait()
	}()
	start := time.Now()
	for {
		conn, err := net.DialTimeout("tcp4", address, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if time.Since(start) > cfg.Timeout {
			t.Fatalf("GoWay server failed to start: %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}

	payload := bytes.Repeat([]byte("test"), 64*1024)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, payload) {
			t.Errorf("bad upload: received %d bytes, err=%v", len(body), err)
		}
		w.Write(body)
	}))
	defer origin.Close()
	for _, mode := range []string{"mux", "no-mux"} {
		t.Run(mode, func(t *testing.T) {
			cfg.NoMux = mode == "no-mux"
			s, err := Start(ctx, cfg, address)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			client := http.Client{Transport: &http.Transport{DialContext: s.DialContext}, Timeout: 5 * time.Second}
			defer client.CloseIdleConnections()
			r, err := client.Post(origin.URL, "application/octet-stream", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Body.Close()
			reply, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(reply, payload) {
				t.Fatalf("bad download: received %d bytes, err=%v", len(reply), err)
			}
			if up, down := s.Bytes(); up <= int64(len(payload)) || down <= int64(len(payload)) {
				t.Errorf("missing tunnel traffic: %d upload, %d download", up, down)
			}
			s.Close()
			if _, err := s.DialContext(ctx, "tcp", origin.Listener.Addr().String()); err == nil {
				t.Fatal("closed session still allowed dialing")
			}
		})
	}
	t.Run("failed-upgrade-never-dials-origin-directly", func(t *testing.T) {
		var upgrades, direct atomic.Int32
		reject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "localhost" || r.URL.Path != "/custom-ws" || r.Header.Get("Upgrade") != "websocket" {
				t.Errorf("unexpected upgrade: host=%q path=%q", r.Host, r.URL.Path)
			}
			upgrades.Add(1)
			w.WriteHeader(http.StatusForbidden)
		}))
		defer reject.Close()
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			direct.Add(1)
		}))
		defer target.Close()
		cfg.Path, cfg.NoMux, cfg.AllowLocal = "/custom-ws", true, true
		s, err := Start(ctx, cfg, reject.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		client := http.Client{Transport: &http.Transport{DialContext: s.DialContext}, Timeout: 3 * time.Second}
		defer client.CloseIdleConnections()
		if r, err := client.Get(target.URL); err == nil {
			r.Body.Close()
			t.Error("failed upgrade was accepted")
		}
		if upgrades.Load() == 0 || direct.Load() > 0 {
			t.Errorf("upgrade attempts=%d, direct requests=%d", upgrades.Load(), direct.Load())
		}
	})
}
