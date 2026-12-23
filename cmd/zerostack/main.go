// Command zerostack is the single ZeroStack binary. See `zerostack help`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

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
  zerostack admin   create|reset-password|gen-key|key-id|rollback|remove-routes administrative commands
  zerostack restore ...                                disaster recovery from a backup
  zerostack selfcheck --data-dir DIR --db-copy         check a new version before installing it
  zerostack healthcheck control|origin                 container health probe
  zerostack mcp --url URL --token-file FILE            stdio bridge to the panel's MCP endpoint
  zerostack version                                    print version information

Configuration is read from ZEROSTACK_* environment variables and an optional env file.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// execInstalled replaces the current process with the installed release selected for an
// administrative or recovery command; tests replace it to observe the decision.
var execInstalled = func(d launcher.Decision, args, env []string) error { return d.Run(args, env) }

// withImageVersionEnv keeps the original image/base binary version when an installed release
// takes over, so the panel can report when the image is older than the running release.
func withImageVersionEnv(env []string) []string {
	image := ""
	clean := make([]string, 0, len(env)+1)
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, launcher.ImageVersionEnv+"="); ok {
			image = v
			continue
		}
		clean = append(clean, e)
	}
	if image == "" {
		image = buildinfo.Version
	}
	return append(clean, launcher.ImageVersionEnv+"="+image)
}

// useInstalledRelease execs the active installed release for admin and restore commands when
// it is newer than this (usually older image-embedded) binary. The launcher selection verifies
// the target against the signed install record. It returns handled=true when this process was
// replaced or must stop; the caller must not continue with its own code then.
func useInstalledRelease(cfg *config.Config, cliArgs []string, stderr io.Writer) (code int, handled bool) {
	if cfg == nil || cfg.DataDir == "" {
		return 0, false
	}
	d := launcher.SelectAdmin(cfg.DataDir, buildinfo.Version, os.Getenv(launcher.LaunchedEnv))
	if d.Exec == "" {
		return 0, false
	}
	fmt.Fprintf(stderr, "zerostack: using installed release %s\n", d.Version)
	args := append([]string{os.Args[0]}, cliArgs...)
	if err := execInstalled(d, args, withImageVersionEnv(os.Environ())); err != nil {
		fmt.Fprintf(stderr, "zerostack: cannot start installed release %s: %v\n", d.Version, err)
		return 1, true
	}
	return 0, true
}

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
	case "selfcheck":
		return selfcheck(rest, stdout, stderr)
	case "healthcheck":
		return healthcheck(rest, stdout, stderr)
	case "mcp":
		return mcpBridge(rest, os.Stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "zerostack: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

// takeovers lets origin follow the releases control found healthy, each after its self-test.
func takeovers(ctx context.Context, o launcher.Options, log *slog.Logger) <-chan origin.Takeover {
	if o.DataDir == "" {
		return nil
	}
	// This process runs what it was launched as; from here on a newer one may take its place.
	o.Launched = ""
	out := make(chan origin.Takeover)
	go func() {
		for d := range launcher.Follow(ctx, o, 2*time.Second) {
			if err := d.SelfTest(ctx, os.Args, os.Environ()); err != nil {
				log.Error("new version cannot serve the sites; this one goes on", "version", d.Version, "error", err)
				continue
			}
			select {
			case out <- func(env []string) error { return d.Run(os.Args, env) }:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func serve(mode config.Mode, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(string(mode), flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	printConfig := fs.Bool("print-config", false, "print the effective configuration (secrets redacted) and exit")
	selfTest := false
	if mode == config.ModeOrigin {
		fs.BoolVar(&selfTest, strings.TrimLeft(launcher.SelfTestFlag, "-"), false, "check that the published sites can be served and exit")
	}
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
	if selfTest {
		srv, err := origin.New(cfg, log)
		if err == nil {
			err = srv.SelfTest()
		}
		if err != nil {
			fmt.Fprintf(stderr, "zerostack origin: self-test failed: %v\n", err)
			return 1
		}
		return 0
	}
	options := launcher.Options{DataDir: cfg.DataDir, Running: buildinfo.Version, Control: mode == config.ModeControl,
		Launched: os.Getenv(launcher.LaunchedEnv)}
	decision := launcher.Select(options)
	log.Info("starting", "mode", mode, "version", buildinfo.Version, "launcher", decision.Reason)
	if decision.TakenBack != "" {
		log.Error("update taken back: the new version did not start properly", "version", decision.TakenBack)
	}
	if decision.Exec != "" {
		// Only comes back when the release cannot be started; then this binary serves.
		env := withImageVersionEnv(os.Environ())
		err := error(nil)
		if mode == config.ModeOrigin {
			err = decision.SelfTest(context.Background(), os.Args, env)
		}
		if err == nil {
			err = decision.Run(os.Args, env)
		}
		log.Error("installed release not started", "version", decision.Version, "error", err)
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
		srv.Takeovers = takeovers(ctx, options, log)
		runErr = srv.Run(ctx)
	}
	if errors.Is(runErr, control.ErrRestartForUpdate) {
		log.Info("restarting for update", "mode", mode, "version", buildinfo.Version)
	}
	if code := serveExitCode(runErr); code != 0 {
		if code != restartExitCode {
			log.Error("stopped", "mode", mode, "error", runErr)
		}
		return code
	}
	return 0
}

// restartExitCode asks the container/systemd restart policy to start the launcher again;
// RestartForceExitStatus=75 in the unit. The launcher then starts the release on trial.
const restartExitCode = 75

func serveExitCode(err error) int {
	switch {
	case errors.Is(err, control.ErrRestartForUpdate):
		return restartExitCode
	case err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, http.ErrServerClosed):
		return 1
	default:
		return 0
	}
}
