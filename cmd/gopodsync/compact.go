package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/theryecatcher/gopodsync/internal/subs"
)

// compactAge is how old play actions must be before compaction touches them.
const compactAge = 30 * 24 * time.Hour

func runCompact(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("compact", flag.ContinueOnError)
	olderThan := fs.Duration("older-than", compactAge, "only compact play actions older than this")
	dryRun := fs.Bool("dry-run", false, "count without deleting")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, _, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	n, err := subs.NewStore(d, cfg.DeviceSyncDefault).Compact(ctx, time.Now().Add(-*olderThan), *dryRun)
	if err != nil {
		return err
	}
	if *dryRun {
		fmt.Printf("%d play actions would be removed\n", n)
	} else {
		fmt.Printf("removed %d play actions\n", n)
	}
	return nil
}

// compactLoop runs compaction every interval until ctx is done.
func compactLoop(ctx context.Context, store *subs.Store, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := store.Compact(ctx, time.Now().Add(-compactAge), false)
			if err != nil {
				log.Error("compact failed", "err", err)
			} else if n > 0 {
				log.Info("compacted play actions", "removed", n)
			}
		}
	}
}
