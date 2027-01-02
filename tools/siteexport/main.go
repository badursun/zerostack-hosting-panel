// Command siteexport exports a public site as a ZIP of static files by driving a real
// Chromium through the DevTools protocol. It is a separate tool; it is not part of the
// ZeroStack server binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	opts := defaultOptions()
	var delay string
	var timeout string
	flag.StringVar(&opts.StartURL, "url", "", "start URL of the site to export (http or https)")
	flag.StringVar(&opts.Out, "out", "", "output ZIP file, e.g. site.zip")
	flag.IntVar(&opts.MaxPages, "max-pages", opts.MaxPages, "maximum number of pages to crawl")
	flag.IntVar(&opts.MaxDepth, "max-depth", opts.MaxDepth, "maximum link depth from the start URL")
	flag.IntVar(&opts.Concurrency, "concurrency", opts.Concurrency, "number of browser tabs crawling at once")
	flag.StringVar(&delay, "delay", opts.Delay.String(), "minimum wait between page loads (e.g. 200ms)")
	flag.StringVar(&timeout, "timeout", opts.Timeout.String(), "timeout for a single browser action")
	flag.Int64Var(&opts.MaxFileSize, "max-file-size", opts.MaxFileSize, "largest saved file in bytes")
	flag.Int64Var(&opts.MaxTotalSize, "max-total-size", opts.MaxTotalSize, "largest total size of all saved files in bytes")
	flag.StringVar(&opts.Chrome, "chrome", "", "path to Chrome or Chromium (default: found by chromedp)")
	flag.StringVar(&opts.UserAgent, "user-agent", opts.UserAgent, "User-Agent sent by the browser and robots.txt client")
	flag.BoolVar(&opts.IgnoreRobots, "ignore-robots", false, "ignore robots.txt (report says so)")
	flag.BoolVar(&opts.KeepDynamic, "keep-dynamic", false, "keep x-id-1.html names for dynamic pages instead of clean addresses")
	flag.StringVar(&opts.URLMap, "url-map", "", "CSV of old,new addresses that override the chosen ones (the report's urls.csv format)")
	flag.Parse()

	if opts.StartURL == "" || opts.Out == "" {
		flag.Usage()
		fmt.Fprintln(os.Stderr, "siteexport: -url and -out are required")
		os.Exit(2)
	}
	var err error
	if opts.Delay, err = time.ParseDuration(delay); err != nil || opts.Delay < 0 {
		fmt.Fprintf(os.Stderr, "siteexport: invalid -delay %q\n", delay)
		os.Exit(2)
	}
	if opts.Timeout, err = time.ParseDuration(timeout); err != nil || opts.Timeout <= 0 {
		fmt.Fprintf(os.Stderr, "siteexport: invalid -timeout %q\n", timeout)
		os.Exit(2)
	}
	if opts.MaxPages < 1 || opts.MaxDepth < 0 || opts.Concurrency < 1 || opts.MaxFileSize < 1 || opts.MaxTotalSize < 1 {
		fmt.Fprintln(os.Stderr, "siteexport: limits must be positive")
		os.Exit(2)
	}

	policy := urlPolicy{keepDynamic: opts.KeepDynamic}
	if opts.URLMap != "" {
		if policy.overrides, err = readURLMap(opts.URLMap); err != nil {
			fmt.Fprintln(os.Stderr, "siteexport: -url-map:", err)
			os.Exit(2)
		}
	}

	ctx := context.Background()
	col, _, err := runCrawl(ctx, opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "siteexport:", err)
		os.Exit(1)
	}
	defer col.cleanup()
	col.urls = policy
	fs := col.finalize()
	base := strings.TrimSuffix(opts.Out, filepath.Ext(opts.Out))
	if base == "" {
		base = opts.Out
	}
	if dir := filepath.Dir(opts.Out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "siteexport:", err)
			os.Exit(1)
		}
	}
	zipFile, err := os.Create(opts.Out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "siteexport:", err)
		os.Exit(1)
	}
	if err := writeZip(zipFile, fs.files); err != nil {
		_ = zipFile.Close()
		fmt.Fprintln(os.Stderr, "siteexport:", err)
		os.Exit(1)
	}
	if err := zipFile.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "siteexport:", err)
		os.Exit(1)
	}
	rep := buildReport(opts, col, fs)
	if err := writeReportFiles(base, rep, fs.redirectList()); err != nil {
		fmt.Fprintln(os.Stderr, "siteexport:", err)
		os.Exit(1)
	}
	fmt.Printf("saved %s (%s)\n", opts.Out, zipSummary(fs.files))
	fmt.Printf("report %s.report.md / %s.report.json, addresses %s.urls.csv, redirects %s.redirects.json, for the import %s.site.json\n", base, base, base, base, base)
	if rep.LimitReached {
		fmt.Fprintln(os.Stderr, "siteexport: warning: export stopped at a limit; see the report")
	}
}
