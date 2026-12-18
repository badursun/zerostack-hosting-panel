// Command zerostack is the single ZeroStack binary. See `zerostack help`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/logging"
	"github.com/badursun/zerostack-hosting-panel/internal/origin"
)

const usage = `ZeroStack Hosting Panel

Usage:
  zerostack control [--config FILE] [--print-config]   run the panel and API
  zerostack origin  [--config FILE] [--print-config]   run the static origin
  zerostack admin   create|reset-password|gen-key|key-id administrative commands
  zerostack restore ...                                disaster recovery from a backup
  zerostack healthcheck control|origin                 container health probe
  zerostack version                                    print version information

Configuration is read from ZEROSTACK_* environment variables and an optional env file.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, buildinfo.String())
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	case "control":
		return serve(config.ModeControl, rest, stdout, stderr)
	case "origin":
		return serve(config.ModeOrigin, rest, stdout, stderr)
	case "admin":
		return admin(rest, os.Stdin, stdout, stderr)
	case "restore":
		return restore(rest, stdout, stderr)
	case "healthcheck":
		return healthcheck(rest, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "zerostack: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

func serve(mode config.Mode, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(string(mode), flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	printConfig := fs.Bool("print-config", false, "print the effective configuration (secrets redacted) and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(mode, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "zerostack %s: invalid configuration:\n%v\n", mode, err)
		return 1
	}
	if *printConfig {
		cfg.Print(stdout)
		return 0
	}
	log := logging.New(stderr, cfg.LogFormat, cfg.LogLevel)
	decision := launcher.Select(launcher.Options{DataDir: cfg.DataDir, Running: buildinfo.Version, Control: mode == config.ModeControl,
		Launched: os.Getenv(launcher.LaunchedEnv)})
	log.Info("starting", "mode", mode, "version", buildinfo.Version, "launcher", decision.Reason)
	if decision.TakenBack != "" {
		log.Error("update taken back: the new version did not start properly", "version", decision.TakenBack)
	}
	if decision.Exec != "" {
		// Only comes back when the release cannot be started; then this binary serves.
		log.Error("installed release not started", "version", decision.Version, "error", decision.Run(os.Args, os.Environ()))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var runErr error
	switch mode {
	case config.ModeControl:
		srv, err := control.New(ctx, cfg, log)
		if err != nil {
			log.Error("control setup failed", "error", err)
			return 1
		}
		defer srv.Close()
		runErr = srv.Run(ctx)
	case config.ModeOrigin:
		srv, err := origin.New(cfg, log)
		if err != nil {
			log.Error("origin setup failed", "error", err)
			return 1
		}
		runErr = srv.Run(ctx)
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) && !errors.Is(runErr, http.ErrServerClosed) {
		log.Error("stopped", "mode", mode, "error", runErr)
		return 1
	}
	return 0
}
