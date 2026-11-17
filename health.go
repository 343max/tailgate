package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

// healthState tracks the two conditions for readiness: the tsnet backend is
// Running and a certificate is present.
type healthState struct {
	running atomic.Bool
	cert    atomic.Bool
}

func newHealthHandler(st *healthState) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if st.running.Load() && st.cert.Load() {
			w.WriteHeader(http.StatusOK)
			fmt.Fprintln(w, "ok")
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, "not ready")
	})
	return mux
}

// startHealthServer listens on the loopback addr and serves the health handler.
func startHealthServer(addr string, st *healthState) (*http.Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("health: cannot listen on %s: %v", addr, err)
	}
	srv := &http.Server{
		Handler:           newHealthHandler(st),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "tailgate: health: %v\n", err)
		}
	}()
	return srv, nil
}

// runHealthcheck implements the healthcheck subcommand: a 3s GET to /readyz.
func runHealthcheck(addr string) int {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/readyz")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: healthcheck: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusOK {
		fmt.Println("ok")
		return 0
	}
	fmt.Fprintf(os.Stderr, "tailgate: healthcheck: not ready (HTTP %d)\n", resp.StatusCode)
	return 1
}
