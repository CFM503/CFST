package app

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed web/*
var webFiles embed.FS

// The browser may adjust a run, but never supplies executable paths,
// credentials, arbitrary command line arguments or output directories.
type webPlan struct {
	Up, FakeHost, Compare, Mode     string
	Max, Pool, Neighbors, Top       int
	Quick, Duration, Warmup, Rounds int
	Concurrency, Handshake          int
	History                         bool
}

func defaultPlan(s localSettings) webPlan {
	o := defaultOptions(s)
	mode := "down"
	if s.Origin != "" {
		mode = "both"
	}
	return webPlan{
		Up: s.Up, FakeHost: s.FakeHost, Compare: s.Compare, Mode: mode,
		Max: o.count, Pool: o.pool, Neighbors: o.neighbors, Top: o.top,
		Quick: o.quick, Duration: o.duration, Warmup: o.warm, Rounds: o.rounds,
		Concurrency: o.edge.Concurrency, Handshake: int(o.edge.Timeout / time.Second), History: o.useHistory,
	}
}

func (p webPlan) options(s localSettings) (options, error) {
	if p.Handshake < 1 || p.Handshake > 60 {
		return options{}, errors.New("握手超时应为 1 至 60 秒")
	}
	o := defaultOptions(s)
	o.edge.FakeHost, o.compareIP, o.mode = p.FakeHost, p.Compare, p.Mode
	o.count, o.pool, o.neighbors, o.top = p.Max, p.Pool, p.Neighbors, p.Top
	o.quick, o.duration, o.warm, o.rounds = p.Quick, p.Duration, p.Warmup, p.Rounds
	o.edge.Concurrency, o.edge.Timeout = p.Concurrency, time.Duration(p.Handshake)*time.Second
	o.useHistory = p.History
	return o.prepare(p.Up, "", false)
}

type webStatus struct {
	Status, Error  string
	Started, Ended int64
	Plan           webPlan
	Live           liveSnapshot
}

type webConsole struct {
	ctx      context.Context
	mu       sync.Mutex
	state    webStatus
	progress *liveProgress
	cancel   context.CancelFunc
	done     chan struct{}
}

func (c *webConsole) snapshot() webStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.state
	if state.Status == "" {
		state.Status = "idle"
	}
	state.Live = c.progress.snapshot()
	return state
}

func (c *webConsole) start(p webPlan, o options) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil || c.ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithCancel(c.ctx)
	done := make(chan struct{})
	c.done, c.cancel = done, cancel
	started := max(time.Now().UnixMilli(), c.state.Started+1)
	c.state = webStatus{Status: "running", Started: started, Plan: p}
	c.progress = &liveProgress{}
	o.live = c.progress
	go func() {
		defer close(done)
		defer cancel()
		err := o.run(ctx)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.state.Ended = time.Now().UnixMilli()
		c.cancel = nil
		switch {
		case err == nil:
			c.state.Status = "done"
		case ctx.Err() != nil:
			c.state.Status = "stopped"
		default:
			c.state.Status, c.state.Error = "failed", err.Error()
		}
	}()
	return true
}

func (c *webConsole) stop(started int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel == nil || c.state.Started != started {
		return false
	}
	c.state.Status = "stopping"
	c.cancel()
	return true
}

func serveWeb(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("cfst web", flag.ContinueOnError)
	port := flags.Int("port", 9198, "控制台本机端口")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 || *port < 1 || *port > 65535 || *port == 9192 || *port == 9195 {
		return errors.New("请用 web -port 指定 1–65535 内的可用端口，避开 9192 和 9195")
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		return fmt.Errorf("控制台无法监听 %s，请用 web -port 更换端口：%w", addr, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	console := &webConsole{ctx: ctx}
	srv := &http.Server{
		Handler: console.handler(addr), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	fmt.Printf("CFST v%s · Web 控制台 http://%s/  按 Ctrl+C 退出\n", Version, addr)
	err = srv.Serve(listener)
	cancel()
	console.mu.Lock()
	done := console.done
	console.mu.Unlock()
	if done != nil {
		<-done
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func readCommand(w http.ResponseWriter, r *http.Request, v any) bool {
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	body.DisallowUnknownFields()
	if body.Decode(v) != nil || body.Decode(new(any)) != io.EOF {
		http.Error(w, "请求参数格式错误", http.StatusBadRequest)
		return false
	}
	return true
}

func (c *webConsole) handler(addr string) http.Handler {
	_, port, _ := net.SplitHostPort(addr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		origin := r.Header.Get("Origin")
		external := (origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site"
		if (r.Host != addr && r.Host != "localhost:"+port) || (external && r.URL.Path != "/") {
			http.Error(w, "仅允许本机同源访问", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/api/start" || r.URL.Path == "/api/stop" {
			if r.Method != http.MethodPost {
				http.Error(w, "需要 POST", http.StatusMethodNotAllowed)
				return
			}
			kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if kind != "application/json" || r.Header.Get("X-CFST") != "1" {
				http.Error(w, "请从本机控制台操作", http.StatusForbidden)
				return
			}
			c.action(w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "需要 GET", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/api/config":
			s, err := readLocalSettings()
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			respond(w, struct {
				Version   string
				Defaults  webPlan
				HasOrigin bool
			}{Version, defaultPlan(s), s.Origin != ""})
		case "/api/status":
			respond(w, c.snapshot())
		case "/api/history":
			rows, err := webHistory(resultsDir)
			if err != nil {
				http.Error(w, "读取本地测速历史失败", http.StatusInternalServerError)
				return
			}
			respond(w, rows)
		case "/", "/console.css", "/console.js", "/mark.svg":
			file := strings.TrimPrefix(r.URL.Path, "/")
			if file == "" {
				file = "index.html"
			}
			b, err := webFiles.ReadFile("web/" + file)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			contentType := map[string]string{"index.html": "text/html", "console.css": "text/css", "console.js": "text/javascript", "mark.svg": "image/svg+xml"}
			w.Header().Set("Content-Type", contentType[file]+"; charset=utf-8")
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	})
}

func (c *webConsole) action(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/stop" {
		var command struct{ Started int64 }
		if !readCommand(w, r, &command) {
			return
		}
		if !c.stop(command.Started) {
			http.Error(w, "该任务已结束", http.StatusConflict)
			return
		}
	} else {
		var p webPlan
		if !readCommand(w, r, &p) {
			return
		}
		s, err := readLocalSettings()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		o, err := p.options(s)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !c.start(p, o) {
			http.Error(w, "已有测速任务正在运行", http.StatusConflict)
			return
		}
	}
	respond(w, c.snapshot())
}
