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
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		log.Fatalf("%v", err)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	defaultAddr := envOr("ROUTEHELM_LISTEN", envOr("ROUTEHELM_HTTP_ADDR", "127.0.0.1:18490"))
	fs := flag.NewFlagSet("routehelm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		headless  = fs.Bool("headless", os.Getenv("ROUTEHELM_HEADLESS") == "1", "run headless HTTP/JSON-RPC + SSE server")
		httpAddr  = fs.String("http-addr", defaultAddr, "headless HTTP listen address")
		listen    = fs.String("listen", "", "alias for --http-addr")
		homeDir   = fs.String("home-dir", "", "override runtime home dir (defaults to ROUTEHELM_HOME or ~/.routehelm)")
		dataDir   = fs.String("data-dir", "", "alias for --home-dir")
		smokeExit = fs.Bool("smoke-exit", false, "initialize runtime dependencies cleanly and exit 0")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}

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
		return fmt.Errorf("resolve home paths: %w", err)
	}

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
