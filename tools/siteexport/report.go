package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

type pageReport struct {
	URL      string `json:"url"`
	FinalURL string `json:"final_url,omitempty"`
	Path     string `json:"path"`
	Depth    int    `json:"depth"`
	Status   int    `json:"status"`
}

type formReport struct {
	Page   string      `json:"page"`
	Path   string      `json:"path,omitempty"`
	Action string      `json:"action"`
	Method string      `json:"method"`
	Fields []formField `json:"fields,omitempty"`
}

type reportDocument struct {
	StartURL            string           `json:"start_url"`
	LimitReached        bool             `json:"limit_reached"`
	LimitReasons        []string         `json:"limit_reasons,omitempty"`
	RobotsIgnored       bool             `json:"robots_ignored"`
	Pages               []pageReport     `json:"pages"`
	Files               []fileReport     `json:"files"`
	Failures            []failure        `json:"failures,omitempty"`
	ExternalDomains     []externalDomain `json:"external_domains,omitempty"`
	Forms               []formReport     `json:"forms,omitempty"`
	Skipped             []skippedURL     `json:"skipped,omitempty"`
	DynamicEndpoints    []string         `json:"dynamic_endpoints,omitempty"`
	UnresolvedLinks     []string         `json:"unresolved_links,omitempty"`
	Addresses           []urlEntry       `json:"addresses"`
	DuplicatesCollapsed int              `json:"duplicates_collapsed"`
	Retries             []retryRecord    `json:"retries,omitempty"`
	CrawlDelayMs        int64            `json:"crawl_delay_ms,omitempty"`
	RobotsCrawlDelayMs  int64            `json:"robots_crawl_delay_ms,omitempty"`
	CrawlDelayCapped    bool             `json:"crawl_delay_capped,omitempty"`
	Interactions        int              `json:"interactions"`
	TotalFiles          int              `json:"total_files"`
	TotalBytes          int              `json:"total_bytes"`
}

func buildReport(opts Options, c *collector, fs *finalStore) reportDocument {
	c.mu.Lock()
	defer c.mu.Unlock()
	rep := reportDocument{
		StartURL:            opts.StartURL,
		RobotsIgnored:       opts.IgnoreRobots,
		DuplicatesCollapsed: fs.duplicateCnt,
		Addresses:           fs.urlList(),
		Retries:             append([]retryRecord(nil), c.retries...),
		CrawlDelayMs:        c.crawlDelay.Milliseconds(),
		RobotsCrawlDelayMs:  c.robotsCrawlDelay.Milliseconds(),
		CrawlDelayCapped:    c.crawlDelayCapped,
		Interactions:        c.interactions,
	}
	rep.LimitReasons = append(rep.LimitReasons, c.limitReasons...)
	rep.LimitReached = len(rep.LimitReasons) > 0

	// Pages and forms.
	seenForm := map[string]bool{}
	seenPage := map[string]bool{}
	for _, pg := range fs.reportPages {
		if seenPage[pg.RequestedURL] {
			continue
		}
		seenPage[pg.RequestedURL] = true
		path := pg.Path
		if path == "" {
			path, _ = c.resolveKeyPath(pg.FinalKey, fs.pathsByKey)
		}
		rep.Pages = append(rep.Pages, pageReport{
			URL: pg.RequestedURL, FinalURL: suffixIfDifferent(pg.RequestedURL, pg.FinalURL), Path: path, Depth: pg.Depth, Status: pg.Status,
		})
		for _, f := range c.formsByPage[pg.FinalKey] {
			sig := pg.RequestedURL + "\x00" + f.Action + "\x00" + f.Method + "\x00" + fmt.Sprint(f.Fields)
			if seenForm[sig] {
				continue
			}
			seenForm[sig] = true
			rep.Forms = append(rep.Forms, formReport{Page: pg.RequestedURL, Path: path, Action: f.Action, Method: f.Method, Fields: f.Fields})
		}
	}
	sort.Slice(rep.Pages, func(i, j int) bool { return rep.Pages[i].URL < rep.Pages[j].URL })
	sort.Slice(rep.Forms, func(i, j int) bool {
		if rep.Forms[i].Page != rep.Forms[j].Page {
			return rep.Forms[i].Page < rep.Forms[j].Page
		}
		return rep.Forms[i].Action < rep.Forms[j].Action
	})

	// Files.
	rep.Files = append(rep.Files, fs.reportFiles...)
	sort.Slice(rep.Files, func(i, j int) bool { return rep.Files[i].Path < rep.Files[j].Path })
	for _, f := range rep.Files {
		rep.TotalBytes += f.Bytes
	}
	rep.TotalFiles = len(rep.Files)

	// Failures.
	fkeys := sortedKeys(c.failures)
	for _, k := range fkeys {
		rep.Failures = append(rep.Failures, c.failures[k])
	}
	// External domains.
	for _, d := range sortedKeys(c.external) {
		rep.ExternalDomains = append(rep.ExternalDomains, *c.external[d])
	}
	// Skipped.
	rep.Skipped = append(rep.Skipped, c.skipped...)
	sort.Slice(rep.Skipped, func(i, j int) bool { return rep.Skipped[i].URL < rep.Skipped[j].URL })
	rep.DynamicEndpoints = sortedKeys(c.dynamic)
	// Unresolved links (skip links that are clearly a skipped page).
	for _, raw := range sortedKeys(c.unresolved) {
		if u, err := url.Parse(raw); err == nil && c.skippedKeys[canonicalKey(u)] {
			continue
		}
		rep.UnresolvedLinks = append(rep.UnresolvedLinks, raw)
	}
	sanitizeReport(&rep)
	return rep
}

func suffixIfDifferent(a, b string) string {
	if a == b {
		return ""
	}
	return b
}

func writeReportFiles(base string, rep reportDocument, redirects []redirectEntry) error {
	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	jsonBytes = append(jsonBytes, '\n')
	if err := os.WriteFile(base+".report.json", jsonBytes, 0o644); err != nil {
		return err
	}
	redBytes, err := json.MarshalIndent(redirects, "", "  ")
	if err != nil {
		return err
	}
	redBytes = append(redBytes, '\n')
	if err := os.WriteFile(base+".redirects.json", redBytes, 0o644); err != nil {
		return err
	}
	if err := writeSiteManifest(base+".site.json", rep.StartURL, redirects); err != nil {
		return err
	}
	if err := writeURLCSV(base+".urls.csv", rep.Addresses); err != nil {
		return err
	}
	return os.WriteFile(base+".report.md", []byte(markdownReport(rep)), 0o644)
}

// siteManifest is what ZeroStack's site import reads next to the ZIP: a suggested name and
// domain, and the redirects from the old addresses (with their ?id= queries) to the new files.
type siteManifest struct {
	Format    string             `json:"format"`
	Name      string             `json:"name"`
	Domain    string             `json:"domain"`
	Redirects []manifestRedirect `json:"redirects"`
}

type manifestRedirect struct {
	From string `json:"from"`
	To   string `json:"to"`
	Code int    `json:"code"`
}

const siteManifestFormat = "zerostack-site-1"

func writeSiteManifest(path, startURL string, redirects []redirectEntry) error {
	m := siteManifest{Format: siteManifestFormat, Redirects: []manifestRedirect{}}
	if u, err := url.Parse(startURL); err == nil {
		m.Domain = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
		m.Name = m.Domain
	}
	for _, r := range redirects {
		// Only rules ZeroStack takes: an old path (and query) to a file of the export.
		if !strings.HasPrefix(r.From, "/") || !strings.HasPrefix(r.To, "/") || strings.HasPrefix(r.To, "//") || strings.Contains(r.From, "#") {
			continue
		}
		m.Redirects = append(m.Redirects, manifestRedirect{From: r.From, To: r.To, Code: 301})
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func markdownReport(rep reportDocument) string {
	var b strings.Builder
	b.WriteString("# Site export report\n\n")
	if rep.LimitReached {
		b.WriteString("> [!WARNING]\n> The export stopped at a limit; some parts of the site were not crawled:\n")
		for _, reason := range rep.LimitReasons {
			b.WriteString("> - " + reason + "\n")
		}
		b.WriteString("\n")
	}
	if rep.RobotsIgnored {
		b.WriteString("> robots.txt was ignored for this export (`-ignore-robots`).\n\n")
	}
	fmt.Fprintf(&b, "- **Start URL:** %s\n", rep.StartURL)
	fmt.Fprintf(&b, "- **Pages saved:** %d\n", len(rep.Pages))
	fmt.Fprintf(&b, "- **Files in ZIP:** %d (%d bytes)\n", rep.TotalFiles, rep.TotalBytes)
	fmt.Fprintf(&b, "- **Duplicate files collapsed:** %d\n", rep.DuplicatesCollapsed)
	fmt.Fprintf(&b, "- **Failed downloads:** %d\n", len(rep.Failures))
	fmt.Fprintf(&b, "- **External domains:** %d\n", len(rep.ExternalDomains))
	fmt.Fprintf(&b, "- **Forms:** %d (never submitted)\n", len(rep.Forms))
	fmt.Fprintf(&b, "- **Interactions triggered:** %d\n", rep.Interactions)
	if len(rep.Retries) > 0 {
		fmt.Fprintf(&b, "- **Retries after 429/503:** %d\n", len(rep.Retries))
	}
	if rep.CrawlDelayMs > 0 {
		fmt.Fprintf(&b, "- **Crawl delay:** %s", time.Duration(rep.CrawlDelayMs)*time.Millisecond)
		if rep.RobotsCrawlDelayMs > 0 {
			fmt.Fprintf(&b, " (robots.txt asked for %s", time.Duration(rep.RobotsCrawlDelayMs)*time.Millisecond)
			if rep.CrawlDelayCapped {
				fmt.Fprintf(&b, "; capped at %s", maxCrawlDelay)
			}
			b.WriteString(")")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Pages\n\n")
	if len(rep.Pages) == 0 {
		b.WriteString("No pages.\n")
	} else {
		b.WriteString("| URL | File | Depth |\n| --- | --- | --- |\n")
		for _, p := range rep.Pages {
			fmt.Fprintf(&b, "| %s | %s | %d |\n", mdEscape(p.URL), mdEscape(p.Path), p.Depth)
		}
	}
	b.WriteString("\n## Addresses\n\n")
	if len(rep.Addresses) == 0 {
		b.WriteString("None.\n")
	} else {
		b.WriteString("Old address and the address the page has now. A changed one gets a 301 from the old. To choose another, edit `urls.csv` and export again with `-url-map`.\n\n")
		b.WriteString("| Old | New |\n| --- | --- |\n")
		for _, e := range rep.Addresses {
			fmt.Fprintf(&b, "| %s | %s |\n", mdEscape(e.Old), mdEscape(e.New))
		}
	}
	b.WriteString("\n## Failed downloads\n\n")
	if len(rep.Failures) == 0 {
		b.WriteString("None.\n")
	} else {
		b.WriteString("| URL | Kind | Status | Reason |\n| --- | --- | --- | --- |\n")
		for _, f := range rep.Failures {
			fmt.Fprintf(&b, "| %s | %s | %d | %s |\n", mdEscape(f.URL), mdEscape(f.Kind), f.Status, mdEscape(f.Reason))
		}
	}
	b.WriteString("\n## External domains\n\n")
	if len(rep.ExternalDomains) == 0 {
		b.WriteString("None.\n")
	} else {
		b.WriteString("| Domain | References | Examples |\n| --- | --- | --- |\n")
		for _, d := range rep.ExternalDomains {
			fmt.Fprintf(&b, "| %s | %d | %s |\n", mdEscape(d.Domain), d.Count, mdEscape(strings.Join(d.Examples, ", ")))
		}
	}
	b.WriteString("\n## Forms\n\n")
	if len(rep.Forms) == 0 {
		b.WriteString("None.\n")
	} else {
		b.WriteString("Forms are listed for manual follow-up and are never submitted by the exporter.\n\n")
		b.WriteString("| Page | Action | Method | Fields |\n| --- | --- | --- | --- |\n")
		for _, f := range rep.Forms {
			fields := make([]string, 0, len(f.Fields))
			for _, fld := range f.Fields {
				name := fld.Name
				if fld.Type != "" && fld.Type != "text" {
					name += " (" + fld.Type + ")"
				}
				fields = append(fields, name)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", mdEscape(f.Page), mdEscape(f.Action), mdEscape(f.Method), mdEscape(strings.Join(fields, ", ")))
		}
	}
	b.WriteString("\n## Dynamic and AJAX endpoints\n\n")
	if len(rep.DynamicEndpoints) == 0 {
		b.WriteString("None captured.\n")
	} else {
		for _, e := range rep.DynamicEndpoints {
			b.WriteString("- " + e + "\n")
		}
	}
	b.WriteString("\n## Skipped URLs\n\n")
	if len(rep.Skipped) == 0 {
		b.WriteString("None.\n")
	} else {
		for _, s := range rep.Skipped {
			fmt.Fprintf(&b, "- %s — %s\n", s.URL, s.Reason)
		}
	}
	b.WriteString("\n## Links not saved locally\n\n")
	if len(rep.UnresolvedLinks) == 0 {
		b.WriteString("None.\n")
	} else {
		for _, u := range rep.UnresolvedLinks {
			b.WriteString("- " + u + "\n")
		}
	}
	return b.String()
}

func mdEscape(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

// writeURLCSV writes the old -> new address table; edit it and pass it back with -url-map.
func writeURLCSV(file string, urls []urlEntry) error {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"old", "new"})
	for _, e := range urls {
		_ = w.Write([]string{e.Old, e.New})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(b.String()), 0o644)
}
