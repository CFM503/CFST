package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"cfst/internal/measure"
)

const Version = "4.1.0"

// Run selects a command before opening any files containing credentials.
func Run(ctx context.Context, args []string) error {
	command := "pick"
	// Double-click / absolute path invocations should use the private settings
	// beside the executable, even when launched from another working directory.
	if len(args) == 0 {
		if exe, err := os.Executable(); err == nil {
			dir := filepath.Dir(exe)
			if _, err := os.Stat(filepath.Join(dir, settingsFile)); err == nil {
				if err := os.Chdir(dir); err != nil {
					return err
				}
			}
		}
	}

	if len(args) > 0 {
		switch args[0] {
		case "-v", "-version", "--version", "version":
			fmt.Println("CFST v" + Version)
			return nil
		case "help", "-h", "--help":
			fmt.Printf("CFST v%s · GoWay 线路优选\n  pick    真实 GoWay 隧道测速（默认）\n  web     本机 Web 控制台（127.0.0.1:9198）\n  check   检查 WS / WSS 握手\n  report  从已有 run.json 生成本地 HTML 报告\n  serve   在 VPS 上提供双向测速\n各命令可加 -h 查看参数。\n", Version)
			return nil
		case "web", "-web", "--web":
			return serveWeb(ctx, args[1:])
		case "serve":
			return serveOrigin(ctx, args[1:])
		case "report":
			return renderExisting(args[1:])
		case "pick", "check":
			command, args = args[0], args[1:]
		case "legacy", "-daemon":
			return errors.New("旧版边缘测速与 daemon 由 v3.0.0 提供。v4 请用 web 打开控制台或 pick 测速")
		}
	}
	o, err := readOptions(command == "check", args)
	if err != nil {
		return err
	}
	return o.run(ctx)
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
