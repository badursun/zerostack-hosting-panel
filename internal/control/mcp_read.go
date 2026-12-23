package control

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The read tools of M1. Each answers with the JSON of the panel handler it calls.

type mcpSiteIn struct {
	Site string `json:"site" jsonschema:"site id, as list_sites gives it"`
}

type mcpPageIn struct {
	Offset int `json:"offset,omitempty" jsonschema:"entries to skip"`
	Limit  int `json:"limit,omitempty" jsonschema:"entries to return, at most 500"`
}

type mcpFilesIn struct {
	Site string `json:"site" jsonschema:"site id"`
	Dir  string `json:"dir,omitempty" jsonschema:"only files under this folder, like /blog; empty for every file"`
	mcpPageIn
}

type mcpFileIn struct {
	Site string `json:"site" jsonschema:"site id"`
	Path string `json:"path" jsonschema:"file path in the site, like /index.html"`
}

type mcpSearchIn struct {
	Site  string `json:"site" jsonschema:"site id"`
	Query string `json:"query" jsonschema:"text to find, case-insensitive"`
	Limit int    `json:"limit,omitempty" jsonschema:"lines to return, at most 200"`
}

const mcpSearchMax = 200

func siteOf[T interface{ siteID() string }](in T) string { return in.siteID() }

func (in mcpSiteIn) siteID() string   { return in.Site }
func (in mcpFilesIn) siteID() string  { return in.Site }
func (in mcpFileIn) siteID() string   { return in.Site }
func (in mcpSearchIn) siteID() string { return in.Site }

func site(id string) map[string]string { return map[string]string{"id": id} }

func (s *Server) addMCPReadTools(server *mcp.Server) {
	addMCPTool(s, server, mcpTool[mcpPageIn]{
		name: "list_sites", scope: scopeRead,
		description: "The sites this token may see: id, name, domains, state, dates and current release.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpPageIn) (any, error) {
			out, err := s.mcpCall(ctx, s.listSites, http.MethodGet, "/api/sites", nil, nil)
			if err != nil {
				return nil, err
			}
			list, _ := out["sites"].([]any)
			list, more := page(filterSites(p, list, "id"), in.Offset, in.Limit)
			return map[string]any{"sites": list, "more": more}, nil
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "site_status", scope: scopeRead, site: siteOf[mcpSiteIn],
		description: "One site: its details, domains with DNS and certificate state, and its health sign with the reason.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			out, err := s.mcpCall(ctx, s.getSite, http.MethodGet, "/api/sites/"+in.Site, site(in.Site), nil)
			if err != nil {
				return nil, err
			}
			health, err := s.mcpCall(ctx, s.listSiteHealth, http.MethodGet, "/api/health/sites", nil, nil)
			if err != nil {
				return nil, err
			}
			list, _ := health["sites"].([]any)
			for _, h := range list {
				if m, ok := h.(map[string]any); ok && m["site_id"] == in.Site {
					out["health"] = m
				}
			}
			return out, nil
		},
	})
	addMCPTool(s, server, mcpTool[mcpFilesIn]{
		name: "list_files", scope: scopeRead, site: siteOf[mcpFilesIn],
		description: "Files of the site's live release (path, size, type, whether it is text), and its folders.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpFilesIn) (any, error) {
			out, err := s.mcpCall(ctx, s.listFiles, http.MethodGet, "/api/sites/"+in.Site+"/files", site(in.Site), nil)
			if err != nil {
				return nil, err
			}
			files, _ := out["files"].([]any)
			if in.Dir != "" {
				prefix := "/" + trimSlashes(in.Dir) + "/"
				kept := files[:0]
				for _, f := range files {
					if m, ok := f.(map[string]any); ok {
						if path, _ := m["path"].(string); len(path) > len(prefix) && path[:len(prefix)] == prefix {
							kept = append(kept, f)
						}
					}
				}
				files = kept
			}
			files, more := page(files, in.Offset, in.Limit)
			return map[string]any{"files": files, "dirs": out["dirs"], "more": more}, nil
		},
	})
	addMCPTool(s, server, mcpTool[mcpFileIn]{
		name: "read_file", scope: scopeRead, site: siteOf[mcpFileIn],
		description: "The text of one file of the live release (HTML, CSS, JavaScript, text; at most 2 MB).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpFileIn) (any, error) {
			return s.mcpCall(ctx, s.readText, http.MethodGet, "/api/sites/"+in.Site+"/files/text", site(in.Site), url.Values{"path": {in.Path}})
		},
	})
	addMCPTool(s, server, mcpTool[mcpSearchIn]{
		name: "search", scope: scopeRead, site: siteOf[mcpSearchIn],
		description: "Lines of the site's text files that contain the query (path, line number, text).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSearchIn) (any, error) {
			limit := in.Limit
			if limit <= 0 || limit > mcpSearchMax {
				limit = mcpSearchMax
			}
			// Through a handler like the other tools, so errors come as the same codes.
			search := func(w http.ResponseWriter, r *http.Request) {
				hits, truncated, err := s.pub.SearchText(r.Context(), r.PathValue("id"), r.URL.Query().Get("q"), limit)
				if err != nil {
					s.writeDomainError(w, r, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"hits": hits, "truncated": truncated})
			}
			return s.mcpCall(ctx, search, http.MethodGet, "/api/sites/"+in.Site+"/search", site(in.Site), url.Values{"q": {in.Query}})
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "list_releases", scope: scopeRead, site: siteOf[mcpSiteIn],
		description: "The site's releases, newest first: number, time, source, files and size; the live one is marked.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.listReleases, http.MethodGet, "/api/sites/"+in.Site+"/releases", site(in.Site), nil)
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "job_status", scope: scopeRead, site: siteOf[mcpSiteIn],
		description: "The site's jobs (analysis, optimization, load test, images, minify): running, failed or held after crashes, with the progress of images and minify.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			perf, err := s.mcpCall(ctx, s.getSitePerformance, http.MethodGet, "/api/sites/"+in.Site+"/performance", site(in.Site), nil)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"pending": perf["pending"], "failed": perf["failed"], "quarantined": perf["quarantined"]}
			for name, h := range map[string]http.HandlerFunc{"images": s.siteImagesProgress, "minify": s.siteMinifyProgress} {
				progress, err := s.mcpCall(ctx, h, http.MethodGet, "/api/sites/"+in.Site+"/"+name+"/progress", site(in.Site), url.Values{"after": {strconv.Itoa(0)}})
				if err != nil {
					return nil, err
				}
				out[name] = progress
			}
			return out, nil
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "site_report", scope: scopeRead, site: siteOf[mcpSiteIn],
		description: "The site's last analysis (file map, heavy pages, broken references, advice), optimization, image and minify results and load test.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.getSitePerformance, http.MethodGet, "/api/sites/"+in.Site+"/performance", site(in.Site), nil)
		},
	})
}

func trimSlashes(s string) string {
	for len(s) > 0 && s[0] == '/' {
		s = s[1:]
	}
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
