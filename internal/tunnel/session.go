// Package tunnel runs one isolated GoWay client per measured edge.
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Config struct {
	Binary, Key, Cipher, FakeHost, Path string
	TLS, NoMux, AllowLocal              bool
	MuxWindow                           int
	Timeout                             time.Duration
}

type Session struct {
	ctx              context.Context
	cancel           context.CancelCauseFunc
	done             chan struct{}
	proxy            string
	timeout          time.Duration
	upload, download atomic.Int64
}

const loopback = "127.0.0.1:0"

// GoWay attempts to dial alternate fakehost IPs on TCP or TLS failure only
// when -up contains an IP literal. Use localhost and fail closed if its
// resolution is incompatible with our IPv4 loopback listener.
func checkLocalhost(ctx context.Context) error {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", "localhost")
	if err != nil {
		return fmt.Errorf("resolve localhost for GoWay: %w", err)
	}
	hasIPv4 := false
	for _, ip := range ips {
		ip = ip.Unmap()
		switch ip.String() {
		case "127.0.0.1":
			hasIPv4 = true
		case "::1":
		default:
			return errors.New("unexpected localhost address for GoWay")
		}
	}
	if !hasIPv4 {
		return errors.New("GoWay requires localhost to resolve to 127.0.0.1")
	}
	return nil
}

func (cfg Config) args(proxy string, relayPort int) []string {
	scheme := "ws"
	if cfg.TLS {
		scheme = "wss"
	}
	up := url.URL{Scheme: scheme, Host: "localhost:" + strconv.Itoa(relayPort), Path: cfg.Path}
	args := []string{"-p", proxy, "-up", up.String(), "-fakehost", cfg.FakeHost,
		"-mux-sessions", "1", "-log", "ERROR"}
	if cfg.Key != "" {
		args = append(args, "-k", cfg.Key)
	}
	if cfg.Cipher != "" && cfg.Cipher != "xor" {
		args = append(args, "-cipher", cfg.Cipher)
	}
	if cfg.TLS {
		args = append(args, "-verify-ssl")
	}
	if cfg.NoMux {
		args = append(args, "-no-mux")
	}
	if cfg.MuxWindow > 0 {
		args = append(args, "-mux-window", strconv.Itoa(cfg.MuxWindow))
	}
	if cfg.AllowLocal {
		args = append(args, "-no-block-local")
	}
	return args
}

// Start pins every upstream TCP connection to the given numeric IP:port.
// The caller must keep ctx alive until the end of the transfer and call Close.
func Start(ctx context.Context, cfg Config, address string) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	edge, err := netip.ParseAddrPort(address)
	if err != nil || edge.Port() == 0 || edge.Addr().IsUnspecified() {
		return nil, errors.New("GoWay edge must be a numeric IP:port")
	}
	if cfg.Binary == "" || cfg.FakeHost == "" || strings.ContainsAny(cfg.FakeHost, "/ \r\n\t") {
		return nil, errors.New("GoWay binary and valid fakehost required")
	}
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if !strings.HasPrefix(cfg.Path, "/") || strings.ContainsAny(cfg.Path, " \r\n\t?#") {
		return nil, errors.New("GoWay requires an absolute path without query or fragment")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	startup, stop := context.WithTimeout(ctx, cfg.Timeout)
	defer stop()
	if err := checkLocalhost(startup); err != nil {
		return nil, err
	}
	relay, err := net.Listen("tcp4", loopback)
	if err != nil {
		return nil, err
	}
	// GoWay rejects port zero and cannot inherit a listener. Ask the OS
	// for a free port, then release it immediately before starting GoWay.
	temp, err := net.Listen("tcp4", loopback)
	if err != nil {
		relay.Close()
		return nil, err
	}
	clientCtx, cancel := context.WithCancelCause(ctx)
	s := &Session{ctx: clientCtx, cancel: cancel, done: make(chan struct{}),
		proxy: temp.Addr().String(), timeout: cfg.Timeout}
	args := cfg.args(s.proxy, relay.Addr().(*net.TCPAddr).Port)
	// GoWay accepts the key only as an argument. Do not log argv, capture
	// child output, or persist the client's configuration.
	cmd := exec.CommandContext(clientCtx, cfg.Binary, args...)
	hideWindow(cmd)
	temp.Close()
	if err := cmd.Start(); err != nil {
		cancel(err)
		relay.Close()
		return nil, fmt.Errorf("start GoWay: %w", err)
	}
	relayDone := make(chan struct{})
	go func() {
		s.serve(relay, edge.String())
		close(relayDone)
	}()
	go func() {
		err := cmd.Wait()
		if err == nil {
			err = errors.New("unexpected exit")
		}
		cancel(fmt.Errorf("GoWay stopped: %w", err))
		relay.Close()
		<-relayDone
		close(s.done)
	}()
	if err := s.waitReady(startup); err != nil {
		s.Close()
		return nil, fmt.Errorf("start GoWay SOCKS5: %w", err)
	}
	return s, nil
}

func (s *Session) waitReady(ctx context.Context) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		// Bound individual attempts: Windows may retry refused loopback
		// connections long after the client has begun listening.
		d := net.Dialer{Timeout: 100 * time.Millisecond}
		conn, err := d.DialContext(ctx, "tcp4", s.proxy)
		if err == nil {
			defer conn.Close()
			return socksHandshake(ctx, conn, nil)
		}
		select {
		case <-s.ctx.Done():
			return context.Cause(s.ctx)
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Bytes returns TCP payload bytes on the pinned edge, including tunnel
// framing, handshakes and any GoWay pre-warmed connections.
func (s *Session) Bytes() (upload, download int64) {
	return s.upload.Load(), s.download.Load()
}

// Close stops and reaps GoWay and waits for relay connections to close.
func (s *Session) Close() error {
	s.cancel(context.Canceled)
	<-s.done
	return nil
}
