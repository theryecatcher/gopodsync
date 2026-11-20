// Command gopodsync is a gpodder.net compatible podcast synchronization server.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // distroless ships no zoneinfo

	"github.com/theryecatcher/gopodsync/internal/buildinfo"
)

type command struct {
	name  string
	usage string
	run   func(ctx context.Context, args []string) error
}

func commands() []command {
	return []command{
		{"serve", "run the HTTP server", runServe},
		{"update-feeds", "fetch all feeds that need an update", runUpdateFeeds},
		{"export", "export a user as JSON", runExport},
		{"import", "import OPML or JSON into a user", runImport},
		{"create-user", "create a user", runCreateUser},
		{"set-password", "change a user's password", runSetPassword},
		{"delete-user", "delete a user and all its data", runDeleteUser},
		{"compact", "remove superseded play actions", runCompact},
		{"healthcheck", "probe the local server", runHealthcheck},
		{"version", "print version", runVersion},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gopodsync:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	name := "serve"
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	for _, c := range commands() {
		if c.name == name {
			return c.run(ctx, args)
		}
	}
	usage(stderr)
	return fmt.Errorf("unknown command %q", name)
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: gopodsync <command> [flags]")
	fmt.Fprintln(w)
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-15s %s\n", c.name, c.usage)
	}
}

func runVersion(context.Context, []string) error {
	fmt.Printf("gopodsync %s", buildinfo.Version)
	if c := buildinfo.ShortCommit(); c != "" {
		fmt.Printf(" (%s)", c)
	}
	fmt.Println()
	return nil
}
