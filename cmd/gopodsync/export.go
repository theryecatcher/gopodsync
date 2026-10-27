package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/export"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

func runExport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	user := fs.String("user", "", "user to export")
	out := fs.String("o", "", "output file (default stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *user == "" {
		return errors.New("--user is required")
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

	store := subs.NewStore(d, cfg.DeviceSyncDefault)
	if *out == "" {
		return export.WriteJSON(ctx, os.Stdout, store, u.ID, u.Name, time.Now())
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := export.WriteJSON(ctx, f, store, u.ID, u.Name, time.Now()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
