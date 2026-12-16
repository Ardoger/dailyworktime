// Command dailyworktime serves the API and runs the maintenance subcommands.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/Ardoger/dailyworktime/internal/config"
)

// command is one subcommand; args excludes its name.
type command struct {
	usage string
	// needsConfig loads .env and validates the configuration before run;
	// version does not need it.
	needsConfig bool
	run         func(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error
}

// commands is the dispatcher table.
var commands = map[string]command{
	"serve":       {"serve                   start the HTTP server", true, runServe},
	"migrate":     {"migrate up|status       apply or list the database migrations", true, runMigrate},
	"admin":       {"admin create|list|reset-password [--email X] | set-telegram EMAIL ID  manage admins (password from stdin)", true, runAdmin},
	"extract":     {"extract IMAGE           print the grid detected in a local image as JSON", false, runExtract},
	"healthcheck": {"healthcheck             exit 0 if GET /api/health of the local server (HTTP_ADDR) answers 200", true, runHealthcheck},
	"version":     {"version                 print the version", false, runVersion},
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(stderr)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}

	var cfg config.Config
	if cmd.needsConfig {
		// .env is optional and never overrides variables already set.
		if err := config.LoadDotEnv(".env"); err != nil {
			slog.Error("load .env", "error", err)
			return 1
		}
		var err error
		if cfg, err = config.Load(); err != nil {
			slog.Error("invalid configuration", "error", err)
			return 1
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := cmd.run(ctx, cfg, args[1:], stdout); err != nil {
		slog.Error("dailyworktime", "command", args[0], "error", err)
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: dailyworktime <command>")
	fmt.Fprintln(w)
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintln(w, "  "+commands[name].usage)
	}
}

func runVersion(_ context.Context, _ config.Config, _ []string, stdout io.Writer) error {
	_, err := fmt.Fprintln(stdout, "dailyworktime "+versionString())
	return err
}
