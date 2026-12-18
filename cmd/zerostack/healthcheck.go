package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// healthcheck probes the local control or origin process for the container healthcheck.
// It reads only the listen addresses (and the panel host for control) from the environment,
// so it works in the distroless image without a shell or curl.
func healthcheck(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: zerostack healthcheck control|origin")
		return 2
	}
	mode := args[0]
	var envName, defAddr, path string
	switch mode {
	case "control":
		envName, defAddr, path = "ZEROSTACK_CONTROL_ADDR", "127.0.0.1:8080", "/api/health"
	case "origin":
		envName, defAddr, path = "ZEROSTACK_ORIGIN_ADMIN_ADDR", "127.0.0.1:8091", "/healthz"
	default:
		fmt.Fprintf(stderr, "zerostack healthcheck: unknown mode %q (want control or origin)\n", mode)
		return 2
	}
	addr := strings.TrimSpace(os.Getenv(envName))
	if addr == "" {
		addr = defAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		fmt.Fprintf(stderr, "zerostack healthcheck: invalid %s %q\n", envName, addr)
		return 1
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	target := "http://" + net.JoinHostPort(host, port) + path
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		fmt.Fprintf(stderr, "zerostack healthcheck: %v\n", err)
		return 1
	}
	if mode == "control" {
		// The control process only answers on the panel host; the probe connects locally.
		panelHost := strings.TrimSpace(os.Getenv("ZEROSTACK_PANEL_HOST"))
		if panelHost == "" {
			fmt.Fprintln(stderr, "zerostack healthcheck: ZEROSTACK_PANEL_HOST is not set")
			return 1
		}
		req.Host = panelHost
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(stderr, "zerostack healthcheck: %v\n", err)
		return 1
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "zerostack healthcheck: %s returned HTTP %d\n", target, res.StatusCode)
		return 1
	}
	return 0
}
