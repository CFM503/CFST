package measure

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReceiverWindows(t *testing.T) {
	r := receiver{warm: 1, receipt: receipt{Bins: make([]int64, 6)}}
	start := time.Unix(1000, 0)
	// 前两次属于预热。最后一次仅计入均速，不参加整秒 P10。
	for _, event := range []struct{ ms, size int }{
		{0, 5}, {999, 5}, {1000, 2}, {1750, 3},
		{3100, 2}, {4200, 4}, {5190, 1}, {6240, 10},
	} {
		r.add(start.Add(time.Duration(event.ms)*time.Millisecond), event.size*mib)
	}
	r.Seconds = 5.25
	want := []int64{5 * mib, 0, 2 * mib, 4 * mib, mib, 10 * mib}
	if r.Bytes != 32*mib || r.Measured != 22*mib || !slices.Equal(r.Bins, want) {
		t.Fatalf("wrong receiver counts: %+v", r.receipt)
	}
	s, err := r.sample(5)
	if err != nil || s.Rate != 22/5.25 || math.Abs(s.P10-0.4) > 1e-10 || s.Stalls != 1 {
		t.Fatalf("sample %+v, err %v", s, err)
	}

	// 末尾没有任何 Read 回调的两秒也占用测量时间。
	r = receiver{receipt: receipt{Bins: make([]int64, 3), Seconds: 3}}
	r.add(start, 3*mib)
	s, err = r.sample(3)
	if err != nil || s.Rate != 1 || s.P10 != 0 || s.Stalls != 2 {
		t.Fatalf("missed idle tail: %+v, err %v", s, err)
	}
}

func TestRateLimit(t *testing.T) {
	target, dial := localTarget(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "42")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	_, _, err := target.Run(context.Background(), dial, false, 0, 1)
	var limit *RateLimit
	if !errors.As(err, &limit) || limit.Wait != 42*time.Second {
		t.Fatalf("rate limit not propagated: %v", err)
	}
	now := time.Unix(100, 0).UTC()
	if retryDelay(now.Add(time.Minute).Format(http.TimeFormat), now) != time.Minute || retryDelay("", now) <= 0 {
		t.Fatal("missing or date-form retry-after")
	}
}

func TestRejectInvalidReceipt(t *testing.T) {
	for _, ack := range []receipt{
		{Bytes: 1, Measured: 1, Seconds: 0.9, Bins: []int64{1}},
		{Bytes: 1, Measured: 1, Seconds: math.NaN(), Bins: []int64{1}},
		{Bytes: 1, Measured: 2, Seconds: 1, Bins: []int64{1}},
		{Bytes: 1, Measured: 1, Seconds: 2, Bins: []int64{1}},
		{Bytes: 1, Measured: 1, Seconds: 1, Bins: []int64{-1}},
		{Bytes: 1, Measured: 1, Seconds: 1, Bins: []int64{0}},
		{Bytes: 3, Measured: 3, Seconds: 2, Bins: []int64{2, 2}},
	} {
		if _, err := ack.sample(1); err == nil {
			t.Errorf("accepted invalid receipt %+v", ack)
		}
	}
}

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestOriginRestrictions(t *testing.T) {
	h := testHandler(t)
	const up = "/cfst/v1/up?warm=0&seconds=2&id=00112233445566778899aabbccddeeff"
	const local = "127.0.0.1:40000"
	for _, tt := range []struct {
		peer, method, path string
		status             int
	}{
		{"192.0.2.1:40000", "POST", up, 403},
		{"invalid", "POST", up, 403},
		{local, "GET", up, 404},
		{local, "POST", up, 400}, // 空上传
		{"[::1]:40000", "POST", up, 400},
		{local, "POST", up[:len(up)-1], 400},
		{local, "POST", strings.Replace(up, "warm=0", "warm=-1", 1), 400},
		{local, "POST", strings.Replace(up, "warm=0", "warm=119", 1), 400},
		{local, "POST", strings.Replace(up, "seconds=2", "seconds=0", 1), 400},
	} {
		r := httptest.NewRequest(tt.method, tt.path, nil)
		r.RemoteAddr = tt.peer
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Errorf("%s %s from %s: got %d, want %d", tt.method, tt.path, tt.peer, w.Code, tt.status)
		}
	}
}

// Keep the logical target separate from the actual loopback listener. No
// lookup or connection is made to the target host.
func localTarget(t *testing.T, h http.Handler) (Target, DialFunc) {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	target := Target{Origin: "source.invalid:8080", Timeout: 3 * time.Second}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != target.Origin {
			return nil, errors.New("unexpected destination")
		}
		return new(net.Dialer).DialContext(ctx, "tcp", s.Listener.Addr().String())
	}
	return target, dial
}

func TestRejectBadDownloads(t *testing.T) {
	for _, tt := range []struct {
		name, content, encoding string
		status                  int
	}{
		{"redirect", "", "", 302},
		{"forbidden", "", "", 403},
		{"html", "text/html; charset=utf-8", "", 200},
		{"json", "application/problem+json", "", 200},
		{"compressed", "application/octet-stream", "gzip", 200},
		{"wrong-nonce", "application/octet-stream", "", 200},
		{"short", "application/octet-stream", "", 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			target, dial := localTarget(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				id := r.URL.Query().Get("id")
				if tt.name == "wrong-nonce" {
					id = "wrong"
				}
				w.Header().Set(nonceHeader, id)
				w.Header().Set("Content-Type", tt.content)
				w.Header().Set("Content-Encoding", tt.encoding)
				w.Header().Set("Location", "/other")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte("body"))
			}))
			s, n, err := target.Run(context.Background(), dial, false, 0, 1)
			var want int64
			if tt.name == "short" {
				want = 4
			}
			if err == nil || s.Rate != 0 || n != want || calls.Load() != 1 {
				t.Fatalf("sample %+v, bytes %d, calls %d, err %v", s, n, calls.Load(), err)
			}
		})
	}
}

func TestCancelDownload(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target, dial := localTarget(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set(nonceHeader, r.URL.Query().Get("id"))
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			t.Error("cancelled request left a connection open")
		}
	}))
	s, _, err := target.Run(ctx, dial, false, 0, 5)
	if !errors.Is(err, context.Canceled) || s.Rate != 0 {
		t.Fatalf("cancelled download %+v, err %v", s, err)
	}
}

// Limit the loopback transfer to one chunk every 10ms. Rate assertions
// compare receiver counts instead of relying on the host's throughput.
type pacedConn struct{ net.Conn }

func (c pacedConn) Write(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return c.Conn.Write(p)
}

func (c pacedConn) Read(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return c.Conn.Read(p)
}

func paced(dial DialFunc) DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return pacedConn{c}, nil
	}
}

func TestVPSRoundTrip(t *testing.T) {
	h := testHandler(t)
	var received atomic.Int64
	target, dial := localTarget(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "source.invalid:8080" || r.Header.Get("Accept-Encoding") != "identity" ||
			!strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
			t.Errorf("unexpected request to %q, headers %v", r.Host, r.Header)
		}
		if r.Method == "POST" {
			r.Body = countingBody{r.Body, &received}
		}
		h.ServeHTTP(w, r)
	}))
	down, n, err := target.Run(context.Background(), paced(dial), false, 0, 1)
	if err != nil || n < 1 || down.Rate != float64(n)/mib || down.P10 != down.Rate || down.Stalls != 0 {
		t.Fatalf("download sample %+v, bytes %d, err %v", down, n, err)
	}
	up, n, err := target.Run(context.Background(), paced(dial), true, 0, 2)
	if err != nil || n < 1 || n != received.Load() || up.Rate <= 0 || up.P10 <= 0 {
		t.Fatalf("upload sample %+v, receipt %d, received %d, err %v", up, n, received.Load(), err)
	}
}

type countingBody struct {
	io.ReadCloser
	total *atomic.Int64
}

func (r countingBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.total.Add(int64(n))
	return n, err
}

func TestRejectUnconfirmedUpload(t *testing.T) {
	target, dial := localTarget(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil || n == 0 {
			t.Errorf("upload read %d bytes: %v", n, err)
		}
		w.Header().Set(nonceHeader, r.URL.Query().Get("id"))
		// The sample looks valid, but its byte count disagrees with the sender.
		ack := receipt{Bytes: n + 1, Measured: n, Seconds: 1, Bins: []int64{n}}
		_ = json.NewEncoder(w).Encode(ack)
	}))
	s, _, err := target.Run(context.Background(), paced(dial), true, 0, 1)
	if err == nil || s.Rate != 0 {
		t.Fatalf("accepted mismatched upload receipt %+v, err %v", s, err)
	}
}
