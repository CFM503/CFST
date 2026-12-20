package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWebDefaults(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CFST_GOWAY_KEY", "test-web-only")
	settings := localSettings{Up: "ws://192.0.2.1:2052", FakeHost: "gateway.example", Binary: bin}
	plan := defaultPlan(settings)
	if plan.Max != 128 || plan.Pool != 24 || plan.Neighbors != 6 || plan.Top != 6 || plan.Mode != "down" {
		t.Fatalf("unexpected web defaults: %+v", plan)
	}

	settings.Origin = "127.0.0.1:18443"
	plan = defaultPlan(settings)
	plan.Max, plan.Pool, plan.Top, plan.Handshake = 32, 12, 3, 7
	o, err := plan.options(settings)
	if err != nil {
		t.Fatal(err)
	}
	if o.mode != "both" || o.count != 32 || o.pool != 12 || o.top != 3 || o.edge.Timeout != 7*time.Second || o.client.Key != "test-web-only" {
		t.Fatal("web settings did not reach the measurement engine")
	}
	plan.Warmup, plan.Duration = 10, 115
	if _, err := plan.options(settings); err == nil {
		t.Fatal("accepted a transfer longer than the engine limit")
	}
}

func TestWebAccess(t *testing.T) {
	const host = "127.0.0.1:9198"
	handler := (&webConsole{ctx: context.Background()}).handler(host)
	for _, tc := range []struct {
		method, path, host, origin, token, contentType string
		want                                           int
	}{
		{"GET", "/api/status", "localhost:9198", "", "", "", 200},
		{"GET", "/api/status", "other.example:9198", "", "", "", 403},
		{"POST", "/api/stop", host, "http://other.example", "1", "application/json", 403},
		{"POST", "/api/stop", host, "", "", "application/json", 403},
		{"POST", "/api/stop", host, "", "1", "text/plain", 403},
		{"GET", "/api/start", host, "", "", "", 405},
		{"GET", "/.cfst.key", host, "", "", "", 404},
	} {
		req := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, strings.NewReader("{}"))
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Content-Type", tc.contentType)
		req.Header.Set("X-CFST", tc.token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.want {
			t.Errorf("%s %s host=%s origin=%q: status %d, want %d", tc.method, tc.path, tc.host, tc.origin, res.Code, tc.want)
		}
	}
}

func TestWebRejectUnexpectedParameters(t *testing.T) {
	for _, body := range []string{
		`{"Binary":"user-command"}`, `{"Key":"private-value"}`,
		`{"Out":"elsewhere"}`, `{"Max":1} {}`, strings.Repeat(" ", 8192) + "{}",
	} {
		req := httptest.NewRequest("POST", "/api/start", strings.NewReader(body))
		res := httptest.NewRecorder()
		if readCommand(res, req, &webPlan{}) || res.Code != http.StatusBadRequest || strings.Contains(res.Body.String(), "private-value") {
			t.Errorf("unexpected response to %.32q: %d", body, res.Code)
		}
	}
}

func TestWebReservedPorts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, port := range []string{"9192", "9195"} {
		var networkError *net.OpError
		err := Run(ctx, []string{"-web", "-port", port})
		if err == nil || errors.As(err, &networkError) {
			t.Errorf("reserved port %s must be rejected before listening", port)
		}
	}
}

func TestWebTaskControl(t *testing.T) {
	// Hold the handshake on loopback until cancellation, before GoWay starts.
	connected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(connected)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := &webConsole{ctx: ctx}
	settings := localSettings{Up: "ws://" + server.Listener.Addr().String(), FakeHost: "gateway.example"}
	plan := defaultPlan(settings)
	plan.Max = 1
	o := defaultOptions(settings)
	o.count, o.out = 1, t.TempDir()
	if err := o.validate(plan.Up); err != nil {
		t.Fatal(err)
	}
	if !c.start(plan, o) {
		t.Fatal("first start rejected")
	}
	select {
	case <-connected:
	case <-ctx.Done():
		t.Fatal("handshake did not start")
	}
	if c.start(plan, o) {
		t.Fatal("overlapping run accepted")
	}
	state := c.snapshot()
	if state.Status != "running" || state.Live.Stage != "handshake" || state.Live.Total != 1 {
		t.Fatalf("unexpected progress: %+v", state)
	}
	handler := c.handler("127.0.0.1:9198")
	stop := func(id int64) int {
		req := httptest.NewRequest("POST", "http://127.0.0.1:9198/api/stop", strings.NewReader(fmt.Sprintf(`{"Started":%d}`, id)))
		req.Header.Set("Origin", "http://127.0.0.1:9198")
		req.Header.Set("X-CFST", "1")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}
	if stop(state.Started-1) != http.StatusConflict || stop(state.Started) != http.StatusOK {
		t.Fatal("stop must only affect the matching run")
	}
	select {
	case <-c.done:
	case <-ctx.Done():
		t.Fatal("cancelled job still running")
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest("GET", "http://127.0.0.1:9198/api/status", nil))
	var final webStatus
	if err := json.NewDecoder(res.Body).Decode(&final); err != nil || final.Status != "stopped" || final.Started != state.Started || final.Ended == 0 {
		t.Fatalf("unexpected final state: %+v, error %v", final, err)
	}
}
