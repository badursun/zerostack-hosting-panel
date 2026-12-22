package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

const repositoryURL = "https://github.com/badursun/zerostack-hosting-panel"

var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+(?:-rc\.\d+)?$`)

// docRef follows the same rule as panel guide links: a release tag keeps its tag,
// development builds use develop.
func docRef(version string) string {
	if releaseTag.MatchString(version) {
		return version
	}
	return "develop"
}

func docURL(version, path string) string {
	return repositoryURL + "/blob/" + docRef(version) + "/" + path
}

func providerDisplay(name string) string {
	switch name {
	case "traefik":
		return "Traefik"
	case "caddy":
		return "Caddy"
	default:
		return name
	}
}

// adminRemoveRoutes removes the routes ZeroStack wrote into an existing Traefik or Caddy,
// using the provider's own ownership rules. It never touches the database: restarting
// control recreates the site, preview and certificate routes from it. The panel route was
// written once by deploy/install.sh, so control does not recreate it; the command warns
// about that before removing it, and the removal guide says how to put it back.
func adminRemoveRoutes(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("admin remove-routes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	yes := fs.Bool("yes", false, "remove without asking for confirmation")
	verbose := fs.Bool("verbose", false, "show technical details when control cannot be checked")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "zerostack admin remove-routes takes no arguments")
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	if code, done := useInstalledRelease(cfg, append([]string{"admin", "remove-routes"}, args...), stderr); done {
		return code
	}
	switch cfg.Proxy {
	case "", "none":
		fmt.Fprintln(stdout, "ZeroStack does not manage routes in a reverse proxy (ZEROSTACK_PROXY=none); nothing to remove.")
		return 0
	case "caddy":
		if standaloneCompose(cfg) {
			fmt.Fprintln(stdout, "Standalone installation: ZeroStack's own Caddy runs in the same Compose project.")
			fmt.Fprintln(stdout, "`docker compose down` stops it together with the panel and the sites; no routes are left in another proxy.")
			fmt.Fprintln(stdout, "Nothing was removed.")
			return 0
		}
	case "traefik":
	}

	ctx := context.Background()
	answered, where, checkErr := controlAnswers(ctx, cfg)
	if answered {
		fmt.Fprintf(stderr, "control is running (health answered at %s). Stop it first so it does not write the routes back: docker compose stop control\n", where)
		return 1
	}
	fmt.Fprintln(stdout, "Note: could not check whether control is stopped; stop it first (`docker compose stop control`) so it does not write the routes back.")
	if *verbose && checkErr != nil {
		if where != "" {
			fmt.Fprintf(stderr, "control health check failed (%s): %v\n", where, checkErr)
		} else {
			fmt.Fprintf(stderr, "control health check failed: %v\n", checkErr)
		}
	}

	prov, err := control.ProxyProvider(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "zerostack admin remove-routes: %v\n", err)
		return 1
	}
	provName := providerDisplay(prov.Name())
	cleaner, ok := prov.(proxy.Cleaner)
	if !ok {
		fmt.Fprintf(stderr, "zerostack admin remove-routes: the %s provider cannot list its routes\n", provName)
		return 1
	}
	items, err := cleaner.PlanCleanup(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "zerostack admin remove-routes: %v\n", err)
		return 1
	}
	if len(items) == 0 {
		fmt.Fprintln(stdout, "No ZeroStack routes to remove.")
		return 0
	}
	fmt.Fprintf(stdout, "ZeroStack routes in %s:\n", provName)
	removable := make([]proxy.CleanupItem, 0, len(items))
	panelID := ""
	for _, item := range items {
		if item.Removable {
			fmt.Fprintf(stdout, "  remove  %-16s %s\n", item.Kind, item.ID)
			removable = append(removable, item)
			if item.Panel {
				panelID = item.ID
			}
		} else {
			fmt.Fprintf(stdout, "  skip    %-16s %s: %s\n", item.Kind, item.ID, item.Reason)
		}
	}
	if len(removable) == 0 {
		fmt.Fprintln(stdout, "Nothing to remove.")
		return 0
	}
	if panelID != "" {
		fmt.Fprintln(stdout, "")
		fmt.Fprintf(stdout, "Note: the panel route (%s) was written once by deploy/install.sh, not by control.\n", panelID)
		fmt.Fprintln(stdout, "Restarting control brings back the site and preview routes from the database, but not the panel route.")
		switch cfg.Proxy {
		case "traefik":
			fmt.Fprintf(stdout, "To restore it, write zero-panel.yml again as shown in %s (see \"Removing ZeroStack\" in %s).\n",
				docURL(buildinfo.Version, "deploy/compose/traefik/README.md"), docURL(buildinfo.Version, "deploy/OPERATIONS.md#removing-zerostack"))
		case "caddy":
			fmt.Fprintf(stdout, "To restore it, add the panel block from %s to the Caddyfile (or the Admin API) again (see \"Removing ZeroStack\" in %s).\n",
				docURL(buildinfo.Version, "deploy/compose/caddy/README.md"), docURL(buildinfo.Version, "deploy/OPERATIONS.md#removing-zerostack"))
		}
	}
	if !*yes {
		if stdin == nil || !term.IsTerminal(int(stdin.Fd())) {
			fmt.Fprintln(stderr, "no terminal to ask for confirmation; pass --yes to remove these entries")
			return 1
		}
		fmt.Fprintf(stdout, "Remove %d ZeroStack entries? [y/N] ", len(removable))
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(stdout, "Nothing was removed.")
			return 1
		}
	}
	removed, err := cleaner.RemoveCleanup(ctx, removable)
	for _, id := range removed {
		fmt.Fprintf(stdout, "Removed %s\n", id)
	}
	if err != nil {
		fmt.Fprintf(stderr, "zerostack admin remove-routes: %v\n", err)
		return 1
	}
	if len(removed) == 0 {
		fmt.Fprintln(stdout, "Nothing was removed (already gone).")
		return 0
	}
	fmt.Fprintf(stdout, "Removed %d of %d ZeroStack entries.\n", len(removed), len(removable))
	return 0
}

// standaloneCompose recognises the environment of deploy/compose/standalone/compose.yml:
// ZeroStack's own Caddy is part of the same Compose project, so down removes it too.
func standaloneCompose(cfg *config.Config) bool {
	return cfg.Proxy == "caddy" &&
		cfg.OriginUpstream == "http://origin:8081" &&
		cfg.CaddyAdmin == "http://caddy:2019" &&
		cfg.FormsUpstream == "http://control:8082"
}

// controlAnswers probes the configured control health listener. A running control would
// write the routes back after they are removed, so the command refuses to continue when
// it answers. A dial error does not prove control is stopped (the command may run in a
// one-off container while control is in another); the caller prints that it could not tell.
func controlAnswers(ctx context.Context, cfg *config.Config) (bool, string, error) {
	addr := strings.TrimSpace(cfg.ControlAddr)
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return false, "", fmt.Errorf("invalid ZEROSTACK_CONTROL_ADDR %q", addr)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::", "[::]":
		host = "::1"
	}
	target := "http://" + net.JoinHostPort(host, port) + "/api/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false, target, err
	}
	if cfg.PanelHost != "" {
		req.Host = cfg.PanelHost
	}
	client := &http.Client{
		Timeout:   900 * time.Millisecond,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	res, err := client.Do(req)
	if err != nil {
		return false, target, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	return true, target, nil
}
