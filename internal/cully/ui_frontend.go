package cully

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func runUIFrontend(w io.Writer, args []string) error {
	flags := flag.NewFlagSet("ui frontend", flag.ContinueOnError)
	flags.SetOutput(w)
	addr := flags.String("addr", "127.0.0.1:7777", "frontend listen address")
	backend := flags.String("backend", "", "private Cully UI server URL")
	loopback := flags.Bool("loopback-host", false, "accept only a loopback Host behind a Docker port binding")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: cully ui frontend --backend URL [--addr HOST:PORT] [--loopback-host]")
	}
	target, err := url.Parse(*backend)
	if err != nil || target.Hostname() == "" || target.User != nil ||
		(target.Scheme != "http" && target.Scheme != "https") || target.RawQuery != "" ||
		target.Fragment != "" || (target.Path != "" && target.Path != "/") {
		return errors.New("--backend requires the HTTP or HTTPS origin of the private Cully UI server")
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           newUIFrontend(target, *loopback || uiLoopbackAddr(*addr)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(timeout) != nil {
			_ = srv.Close()
		}
	}()
	fmt.Fprintf(w, "Cully frontend listening on %s\n", ln.Addr())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func newUIFrontend(backend *url.URL, loopback bool) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(backend)
			r.Out.Host = r.In.Host
			r.SetXForwarded()
		},
		ModifyResponse: func(r *http.Response) error {
			// The browser sees either container changing on its next API poll.
			if build := r.Header.Get("X-Cully-Build"); build != "" {
				r.Header.Set("X-Cully-Build", uiBuildID+"."+build)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			uiPageHeaders(w.Header(), r.URL.Path)
			uiError(w, http.StatusBadGateway, "Cully server is unavailable")
		},
	}
	files, _ := fs.Sub(uiStaticFS, "ui_static")
	static := uiStaticCache(http.FileServerFS(files), uiBuildID)
	mux := http.NewServeMux()
	mux.Handle("/api/", proxy)
	mux.Handle("GET /mcpapp/{id}", proxy)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/" && r.URL.Query().Has("token") {
			proxy.ServeHTTP(w, r)
			return
		}
		uiPageHeaders(w.Header(), r.URL.Path)
		w.Header().Set("X-Cully-Build", uiBuildID)
		static.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loopback && !uiLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !uiRequestOriginOK(r, loopback) {
			uiError(w, http.StatusForbidden, "cross-site request refused")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
