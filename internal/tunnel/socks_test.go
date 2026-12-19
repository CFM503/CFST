package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSocksRequest(t *testing.T) {
	for address, want := range map[string][]byte{
		"example.test:2052": append([]byte{5, 1, 0, 3, 12}, "example.test\x08\x04"...),
		"127.0.0.1:80":      {5, 1, 0, 1, 127, 0, 0, 1, 0, 80},
		"[::1]:443":         {5, 1, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 187},
	} {
		got, err := socksRequest(address)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: got %x, err=%v", address, got, err)
		}
	}
	for _, address := range []string{"example.test", ":80", "x:0", "x:65536", strings.Repeat("a", 256) + ":80"} {
		if _, err := socksRequest(address); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
}

func TestSOCKSDoesNotConsumeApplicationData(t *testing.T) {
	c, p := net.Pipe()
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	req, err := socksRequest("origin.test:443")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer p.Close()
		if _, err := io.CopyN(io.Discard, p, 3); err != nil {
			return
		}
		p.Write([]byte{5, 0})
		if _, err := io.CopyN(io.Discard, p, int64(len(req))); err != nil {
			return
		}
		p.Write([]byte{5, 0, 0, 3, 1, 'x', 0, 80, 'O', 'K'})
	}()
	if err := socksHandshake(context.Background(), c, req); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(c)
	if err != nil || string(body) != "OK" {
		t.Errorf("remaining payload %q, err=%v", body, err)
	}
}

func TestSOCKSCancellation(t *testing.T) {
	c, p := net.Pipe()
	defer p.Close()
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c.SetDeadline(time.Now().Add(2 * time.Second))
	go func() {
		io.CopyN(io.Discard, p, 3)
		cancel()
	}()
	if err := socksHandshake(ctx, c, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("want cancellation while waiting for SOCKS greeting, got %v", err)
	}
}
