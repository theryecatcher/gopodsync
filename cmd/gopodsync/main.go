// Command gopodsync is a gpodder.net compatible podcast synchronization server.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	_ "time/tzdata" // distroless ships no zoneinfo

	"github.com/theryecatcher/gopodsync/internal/buildinfo"
)

var configPath string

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
	var err error
	configPath, args, err = extractConfigFlag(args)
	if err != nil {
		return err
	}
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

// extractConfigFlag strips --config/-c from anywhere in args before "--" so
// both "gopodsync --config f serve" and "gopodsync serve --config f" work.
func extractConfigFlag(args []string) (string, []string, error) {
	var path string
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		switch {
		case a == "--config" || a == "-c":
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("%s requires a file path", a)
			}
			path = args[i+1]
			i++
		case strings.HasPrefix(a, "--config="):
			path = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-c="):
			path = strings.TrimPrefix(a, "-c=")
		default:
			rest = append(rest, a)
		}
	}
	return path, rest, nil
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: gopodsync [--config FILE] <command> [flags]")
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
