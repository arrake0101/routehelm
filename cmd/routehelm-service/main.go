package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"routehelm/internal/proxyservice"
)

func main() {
	if proxyservice.IsRunningAsWindowsService() {
		if err := proxyservice.RunServiceDaemon(context.Background(), proxyservice.ServerConfig{}); err != nil {
			fmt.Fprintf(os.Stderr, "routehelm-service: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "usage: routehelm-service <run|install|uninstall|restart|status|version>\n")
		os.Exit(2)
	}

	sub := strings.ToLower(strings.TrimSpace(os.Args[1]))
	args := os.Args[2:]

	switch sub {
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		ipcAddr := fs.String("ipc", "", "override IPC pipe or Unix socket path")
		tokenPath := fs.String("token", "", "override authentication token file path")
		_ = fs.Parse(args)

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err := proxyservice.RunServiceDaemon(ctx, proxyservice.ServerConfig{
			IPCAddr:   *ipcAddr,
			TokenPath: *tokenPath,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "routehelm-service run: %v\n", err)
			os.Exit(1)
		}

	case "install":
		fs := flag.NewFlagSet("install", flag.ExitOnError)
		source := fs.String("source", "", "path to routehelm-service binary to install")
		_ = fs.Parse(args)

		if err := proxyservice.InstallSelf(*source); err != nil {
			fmt.Fprintf(os.Stderr, "routehelm-service install: %v\n", err)
			os.Exit(1)
		}

	case "uninstall":
		if err := proxyservice.UninstallSelf(); err != nil {
			fmt.Fprintf(os.Stderr, "routehelm-service uninstall: %v\n", err)
			os.Exit(1)
		}

	case "restart":
		if err := proxyservice.RestartSelf(); err != nil {
			fmt.Fprintf(os.Stderr, "routehelm-service restart: %v\n", err)
			os.Exit(1)
		}

	case "status":
		st := proxyservice.NewClient("").Status(context.Background())
		raw, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(raw))

	case "version", "-v", "--version":
		fmt.Printf("routehelm-service %s\n", proxyservice.ServiceVersion)

	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q (expected run|install|uninstall|restart|status|version)\n", sub)
		os.Exit(2)
	}
}
