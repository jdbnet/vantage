package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jdbnet/vantage/internal/appcore"
)

func main() {
	var (
		dataDir = flag.String("data-dir", defaultDataDir(), "data directory")
		listen  = flag.String("listen", "", "listen address (overrides settings)")
		tlsCert = flag.String("tls-cert", "", "optional TLS certificate")
		tlsKey  = flag.String("tls-key", "", "optional TLS key")
		health  = flag.Bool("healthcheck", false, "probe the running server's /api/health and exit 0 (healthy) or 1 (unhealthy); --listen selects the address, default :7687")
	)
	flag.Parse()

	if *health {
		os.Exit(probeHealth(*listen))
	}

	secure := *tlsCert != "" && *tlsKey != ""
	core, err := appcore.Open(*dataDir, "daemon", *listen, secure)
	if err != nil {
		log.Fatal(err)
	}
	defer core.Close()

	tls := "off"
	if secure {
		tls = "on"
	}
	log.Printf("vantaged %s listening on %s (data %s tls=%s)", appcore.Version, core.Listen, *dataDir, tls)
	srv := &http.Server{
		Addr:              core.Listen,
		Handler:           core.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          log.Default(),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		log.Printf("vantaged shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("vantaged shutdown: %v", err)
		}
	}()

	var serveErr error
	if secure {
		serveErr = srv.ListenAndServeTLS(*tlsCert, *tlsKey)
	} else {
		serveErr = srv.ListenAndServe()
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Fatal(serveErr)
	}
	log.Printf("vantaged stopped")
}

// probeHealth performs a one-shot liveness check against /api/health and
// returns the process exit code. Container images are distroless (no shell,
// curl, or wget), so HEALTHCHECK runs the binary itself in this mode.
func probeHealth(listen string) int {
	addr := listen
	if addr == "" {
		addr = ":7687" // daemon default
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		log.Printf("healthcheck: invalid listen address %q: %v", addr, err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(host, port) + "/api/health"
	resp, err := (&http.Client{Timeout: 4 * time.Second}).Get(url)
	if err != nil {
		log.Printf("healthcheck: %v", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("healthcheck: %s returned %s", url, resp.Status)
		return 1
	}
	log.Printf("healthcheck: ok (%s)", url)
	return 0
}

func defaultDataDir() string {
	if d := os.Getenv("VANTAGE_DATA_DIR"); d != "" {
		return d
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "vantaged")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "./data"
	}
	return filepath.Join(home, ".local", "share", "vantaged")
}
