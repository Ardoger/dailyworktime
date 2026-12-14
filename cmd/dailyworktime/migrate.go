package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/Ardoger/dailyworktime/internal/config"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// runMigrate connects with MIGRATE_DATABASE_URL (the schema owner) when set,
// else with DATABASE_URL.
func runMigrate(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	if len(args) != 1 || (args[0] != "up" && args[0] != "status") {
		return errors.New("usage: dailyworktime migrate up|status")
	}
	url := cfg.MigrateURL()
	if url == "" {
		return errors.New("MIGRATE_DATABASE_URL or DATABASE_URL is required")
	}
	pool, err := store.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	if args[0] == "up" {
		if err := store.Migrate(ctx, pool); err != nil {
			return err
		}
	}
	list, err := store.Status(ctx, pool)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "VERSION\tSTATE\tSOURCE")
	for _, s := range list {
		state := "pending"
		if s.Applied {
			state = "applied"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\n", s.Version, state, s.Source)
	}
	return tw.Flush()
}
