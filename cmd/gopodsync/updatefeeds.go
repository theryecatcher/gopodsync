package main

import (
	"context"
	"fmt"
)

func runUpdateFeeds(ctx context.Context, _ []string) error {
	cfg, log, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()

	failed, err := newUpdater(cfg, d, log).RunAll(ctx)
	if err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d feeds failed to update", failed)
	}
	return nil
}
