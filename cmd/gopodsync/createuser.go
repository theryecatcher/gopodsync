package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

func runCreateUser(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("create-user", flag.ContinueOnError)
	fromStdin := fs.Bool("password-stdin", false, "read the password from stdin")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: gopodsync create-user [--password-stdin] NAME")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("NAME is required")
	}

	pw, err := readPassword(*fromStdin)
	if err != nil {
		return err
	}

	_, _, d, err := setup(ctx)
	if err != nil {
		return err
	}
	defer d.Close()

	u, err := auth.NewUsers(d).Create(ctx, fs.Arg(0), pw)
	if err != nil {
		return err
	}
	fmt.Printf("created user %s (id %d)\n", u.Name, u.ID)
	return nil
}

func readPassword(fromStdin bool) (string, error) {
	if fromStdin || !term.IsTerminal(int(os.Stdin.Fd())) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}

	fmt.Fprint(os.Stderr, "Password: ")
	a, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat password: ")
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("passwords do not match")
	}
	return string(a), nil
}
