package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

func runSetPassword(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("set-password", flag.ContinueOnError)
	fromStdin := fs.Bool("password-stdin", false, "read the password from stdin")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: gopodsync set-password [--password-stdin] NAME")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("NAME is required")
	}

	_, _, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	users := auth.NewUsers(d)
	u, err := users.ByName(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	pw, err := readPassword(*fromStdin)
	if err != nil {
		return err
	}
	if err := users.SetPassword(ctx, u.ID, pw); err != nil {
		return err
	}
	fmt.Printf("changed the password of %s and logged it out everywhere; app passwords still work\n", u.Name)
	return nil
}

func runDeleteUser(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("delete-user", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: gopodsync delete-user [--yes] NAME")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("NAME is required")
	}

	_, _, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	users := auth.NewUsers(d)
	u, err := users.ByName(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("refusing to delete without --yes when not run in a terminal")
		}
		fmt.Fprintf(os.Stderr, "This deletes %s with all devices, subscriptions and listening history.\nType the username to confirm: ", u.Name)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != u.Name {
			return errors.New("not confirmed, nothing deleted")
		}
	}
	if err := users.Delete(ctx, u.ID); err != nil {
		return err
	}
	fmt.Printf("deleted user %s\n", u.Name)
	return nil
}
