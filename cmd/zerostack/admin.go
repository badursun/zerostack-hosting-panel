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

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const adminUsage = `Usage:
  zerostack admin create [--username NAME] [--password-stdin]  create the single administrator
  zerostack admin reset-password [--password-stdin]           set a new password, end all sessions
  zerostack admin gen-key                                      print a new ZEROSTACK_SECRET_KEY
  zerostack admin key-id                                       print the configured key's ID
`

func admin(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, adminUsage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "gen-key":
		fmt.Fprintln(stdout, secrets.GenerateKey())
		return 0
	case "key-id":
		cfg, err := config.Load(config.ModeControl, os.LookupEnv, "")
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		key, err := secrets.ParseKey(cfg.SecretKey.Reveal())
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, secrets.KeyID(key))
		return 0
	case "create", "reset-password":
	default:
		fmt.Fprint(stderr, adminUsage)
		return 2
	}

	fs := flag.NewFlagSet("admin "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "admin", "administrator username (create only)")
	fromStdin := fs.Bool("password-stdin", false, "read the password from the first line of stdin")
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	password, err := readPassword(stdin, stderr, *fromStdin)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(cfg.DataDir))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer d.Close()
	store := auth.NewStore(d.W, d.R, nil, cfg.SessionIdle, cfg.SessionMax)
	log := audit.New(d.W, d.R)
	switch cmd {
	case "create":
		err = store.CreateAdmin(ctx, *username, password)
		if err == nil {
			_ = log.Record(ctx, audit.Entry{Actor: "cli", Action: "auth.setup", Target: *username, Result: audit.OK})
			fmt.Fprintf(stdout, "administrator %q created\n", *username)
		}
	case "reset-password":
		err = store.SetPassword(ctx, password)
		if err == nil {
			_ = log.Record(ctx, audit.Entry{Actor: "cli", Action: "auth.password_reset", Result: audit.OK})
			fmt.Fprintln(stdout, "password changed; all sessions ended")
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func readPassword(stdin *os.File, stderr io.Writer, fromStdin bool) (string, error) {
	if fromStdin || !term.IsTerminal(int(stdin.Fd())) {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(stderr, "Password: ")
	a, err := term.ReadPassword(int(stdin.Fd()))
	fmt.Fprintln(stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(stderr, "Repeat password: ")
	b, err := term.ReadPassword(int(stdin.Fd()))
	fmt.Fprintln(stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("passwords do not match")
	}
	return string(a), nil
}
