package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"routehelm"
	"routehelm/internal/app"
	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
)

func main() {
	if handled, code := proxy.MaybeRunSysProxyGuardCLI(os.Args[1:]); handled {
		os.Exit(code)
	}
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		log.Fatalf("%v", err)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	defaultAddr := envOr("ROUTEHELM_LISTEN", envOr("ROUTEHELM_HTTP_ADDR", "127.0.0.1:18490"))
	fs := flag.NewFlagSet("routehelm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		headless       = fs.Bool("headless", os.Getenv("ROUTEHELM_HEADLESS") == "1", "run headless HTTP/JSON-RPC + SSE server")
		httpAddr       = fs.String("http-addr", defaultAddr, "headless HTTP listen address")
		listen         = fs.String("listen", "", "alias for --http-addr")
		homeDir        = fs.String("home-dir", "", "alias for --data-dir")
		dataDir        = fs.String("data-dir", "", "override visible runtime data directory (defaults to ROUTEHELM_DATA_DIR / ROUTEHELM_HOME / bootstrap.json)")
		smokeExit      = fs.Bool("smoke-exit", false, "initialize runtime dependencies cleanly and exit 0")
		probeHub       = fs.Bool("probe-hub", false, "run standalone loopback-only Probe Hub receiver daemon")
		probeHubListen = fs.String("probe-hub-listen", envOr("PROBE_HUB_LISTEN", "127.0.0.1:19080"), "Probe Hub loopback listen address (127.0.0.1:<port>)")
		probeHubDB     = fs.String("probe-hub-db", envOr("PROBE_HUB_DB", ""), "Probe Hub SQLite persistence path")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *probeHub {
		// Security redline: secrets are NEVER passed via CLI flags (visible in ps); read strictly from env!
		writeSecret := strings.TrimSpace(os.Getenv("PROBE_WRITE_MASTER_SECRET"))
		readToken := strings.TrimSpace(os.Getenv("PROBE_READ_TOKEN"))
		if writeSecret == "" || readToken == "" {
			return fmt.Errorf("probe-hub requires PROBE_WRITE_MASTER_SECRET and PROBE_READ_TOKEN environment variables")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := probe.RunStandaloneProbeHub(ctx, *probeHubListen, *probeHubDB, writeSecret, readToken); err != nil {
			return fmt.Errorf("probe-hub failed: %w", err)
		}
		return nil
	}

	resolvedHome := strings.TrimSpace(*dataDir)
	if resolvedHome == "" {
		resolvedHome = strings.TrimSpace(*homeDir)
	}
	paths, err := config.ResolveHomePathsWithOverride(resolvedHome)
	if err != nil {
		return fmt.Errorf("resolve runtime data paths: %w", err)
	}
	_, _ = proxy.RecoverStaleSystemProxy(paths.CacheDir)
	_ = proxy.CleanupStaleSidecarPID(paths.CacheDir)

	deps, err := app.NewDeps(paths)
	if err != nil {
		return fmt.Errorf("initialize dependencies: %w", err)
	}
	defer deps.Close()

	if *smokeExit {
		_, _ = fmt.Fprintf(stdout, "RouteHelm smoke-exit OK (home=%s)\n", paths.HomeDir)
		log.Printf("RouteHelm smoke-exit OK (home=%s)", paths.HomeDir)
		return nil
	}

	if *headless {
		addr := *httpAddr
		if strings.TrimSpace(*listen) != "" {
			addr = strings.TrimSpace(*listen)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := app.ServeHeadless(ctx, deps, routehelm.FrontendAssets, addr); err != nil {
			return fmt.Errorf("headless server failed: %w", err)
		}
		return nil
	}

	if err := app.RunWails(deps, routehelm.FrontendAssets, routehelm.TrayIcon); err != nil {
		return fmt.Errorf("wails run failed: %w", err)
	}
	return nil
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}
