package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"routehelm"
	"routehelm/internal/app"
	"routehelm/internal/config"
)

func main() {
	defaultAddr := envOr("ROUTEHELM_LISTEN", envOr("ROUTEHELM_HTTP_ADDR", "127.0.0.1:18490"))
	var (
		headless  = flag.Bool("headless", os.Getenv("ROUTEHELM_HEADLESS") == "1", "run headless HTTP/JSON-RPC + SSE server")
		httpAddr  = flag.String("http-addr", defaultAddr, "headless HTTP listen address")
		listen    = flag.String("listen", "", "alias for --http-addr")
		homeDir   = flag.String("home-dir", "", "override runtime home dir (defaults to ROUTEHELM_HOME or ~/.routehelm)")
		dataDir   = flag.String("data-dir", "", "alias for --home-dir")
		smokeExit = flag.Bool("smoke-exit", false, "initialize runtime dependencies cleanly and exit 0")
	)
	flag.Parse()

	resolvedHome := strings.TrimSpace(*homeDir)
	if resolvedHome == "" {
		resolvedHome = strings.TrimSpace(*dataDir)
	}
	var (
		paths config.HomePaths
		err   error
	)
	if resolvedHome != "" {
		paths, err = config.ResolveHomePathsAt(resolvedHome)
	} else {
		paths, err = config.ResolveHomePaths()
	}
	if err != nil {
		log.Fatalf("resolve home paths: %v", err)
	}

	deps, err := app.NewDeps(paths)
	if err != nil {
		log.Fatalf("initialize dependencies: %v", err)
	}
	defer deps.Close()

	if *smokeExit {
		log.Printf("RouteHelm smoke-exit OK (home=%s)", paths.HomeDir)
		return
	}

	if *headless {
		addr := *httpAddr
		if strings.TrimSpace(*listen) != "" {
			addr = strings.TrimSpace(*listen)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := app.ServeHeadless(ctx, deps, routehelm.FrontendAssets, addr); err != nil {
			log.Fatalf("headless server failed: %v", err)
		}
		return
	}

	if err := app.RunWails(deps, routehelm.FrontendAssets, routehelm.TrayIcon); err != nil {
		log.Fatalf("wails run failed: %v", err)
	}
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}
