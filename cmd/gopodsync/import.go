package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/export"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

func runImport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	user := fs.String("user", "", "user to import into")
	format := fs.String("format", "opml", "opml or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *user == "" || fs.NArg() != 1 {
		return errors.New("usage: gopodsync import --user NAME [--format opml|json] FILE")
	}
	var load func(context.Context, *subs.Store, int64, io.Reader, func(int64)) (export.Result, error)
	switch *format {
	case "opml":
		load = export.ImportOPML
	case "json":
		load = export.ImportJSON
	default:
		return fmt.Errorf("unknown format %q", *format)
	}

	cfg, _, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	u, err := auth.NewUsers(d).ByName(ctx, *user)
	if err != nil {
		return err
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()

	// Feeds are fetched by the next update run.
	res, err := load(ctx, subs.NewStore(d, cfg.DeviceSyncDefault), u.ID, f, func(int64) {})
	if err != nil {
		return err
	}
	fmt.Printf("imported %d subscriptions, %d devices, %d actions, skipped %d\n", res.Subscriptions, res.Devices, res.Actions, res.Skipped)
	return nil
}
