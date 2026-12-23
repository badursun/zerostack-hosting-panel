package control

import (
	"bytes"
	"context"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"


	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
)

// The writing tools of M3 (ADR-0027). content: files, whole-site replace, Git deploy, redirects
// and the holding page; publish: roll back, cache purge, analysis and optimization; lifecycle:
// suspend, resume and maintenance. Every change goes through the panel's handler, so it is a
// normal release with one-click rollback, named after the token in the release list.

const mcpZipMax = 20 << 20

type mcpWriteFileIn struct {
	Site    string `json:"site" jsonschema:"site id"`
	Path    string `json:"path" jsonschema:"file path, like /contact.html"`
	Content string `json:"content" jsonschema:"the whole new text of the file"`
	ETag    string `json:"etag,omitempty" jsonschema:"etag of the file as read_file or list_files gave it; empty to create a new file"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"only say what would change, publish nothing"`
}

type mcpPathIn struct {
	Site string `json:"site" jsonschema:"site id"`
	Path string `json:"path" jsonschema:"file or folder path in the site"`
}

type mcpRenameIn struct {
	Site string `json:"site" jsonschema:"site id"`
	From string `json:"from" jsonschema:"current path"`
	To   string `json:"to" jsonschema:"new path"`
}

type mcpZipIn struct {
	Site      string `json:"site" jsonschema:"site id"`
	ZipBase64 string `json:"zip_base64" jsonschema:"the new site as a ZIP archive, base64, at most 20 MB"`
	FileName  string `json:"file_name,omitempty" jsonschema:"name of the archive, shown in the release list"`
}

type mcpURLIn struct {
	Site string `json:"site" jsonschema:"site id"`
	URL  string `json:"url" jsonschema:"https address of a ZIP archive with the new site"`
}

type mcpRedirectsIn struct {
	Site      string             `json:"site" jsonschema:"site id"`
	Redirects []content.Redirect `json:"redirects" jsonschema:"every rule of the site (from, to, code 301 or 302); the list replaces the current one"`
	Version   string             `json:"version" jsonschema:"version from redirects_get, so a newer change is never overwritten"`
}

type mcpHoldingIn struct {
	Site       string        `json:"site" jsonschema:"site id"`
	UseDefault bool          `json:"use_default,omitempty" jsonschema:"use the panel's default holding page"`
	Page       *holding.Page `json:"page,omitempty" jsonschema:"the site's own holding page (template, title, text)"`
	Version    string        `json:"version" jsonschema:"version from holding_get"`
}

type mcpRollbackIn struct {
	Site    string `json:"site" jsonschema:"site id"`
	Release int64  `json:"release" jsonschema:"release number from list_releases"`
}

type mcpStateIn struct {
	Site             string `json:"site" jsonschema:"site id"`
	State            string `json:"state" jsonschema:"active, suspended or maintenance"`
	MaintenanceUntil string `json:"maintenance_until,omitempty" jsonschema:"end of maintenance, RFC 3339; empty for no end"`
}

func (in mcpWriteFileIn) siteID() string { return in.Site }
func (in mcpPathIn) siteID() string      { return in.Site }
func (in mcpRenameIn) siteID() string    { return in.Site }
func (in mcpZipIn) siteID() string       { return in.Site }
func (in mcpURLIn) siteID() string       { return in.Site }
func (in mcpRedirectsIn) siteID() string { return in.Site }
func (in mcpHoldingIn) siteID() string   { return in.Site }
func (in mcpRollbackIn) siteID() string  { return in.Site }
func (in mcpStateIn) siteID() string     { return in.Site }

const replaceAll = "replace-all"

func (s *Server) addMCPWriteTools(server mcpToolset) {
	s.addMCPConfirmationTool(server)
	files := func(id string) string { return "/api/sites/" + id + "/files" }

	// Reading what the writing tools need: versions of redirects and holding page.
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "redirects_get", scope: scopeRead, site: siteOf[mcpSiteIn],
		description: "The site's redirect rules and their version (needed by redirects_set).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.getRedirects, http.MethodGet, "/api/sites/"+in.Site+"/redirects", site(in.Site), nil)
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "holding_get", scope: scopeRead, site: siteOf[mcpSiteIn],
		description: "The site's holding page (shown while it is suspended or in maintenance) and its version (needed by holding_set).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.getSiteHolding, http.MethodGet, "/api/sites/"+in.Site+"/holding", site(in.Site), nil)
		},
	})

	addMCPTool(s, server, mcpTool[mcpWriteFileIn]{
		name: "write_file", scope: scopeContent, site: siteOf[mcpWriteFileIn], publishes: true,
		description: "Create or replace one text file and publish the site with it as a new release. Give the etag of the file you read; with dry_run nothing is published.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpWriteFileIn) (any, error) {
			if in.DryRun {
				return s.mcpWriteDryRun(ctx, in)
			}
			return s.mcpCallJSON(ctx, s.writeText, http.MethodPut, files(in.Site)+"/text", site(in.Site), url.Values{"path": {in.Path}},
				map[string]string{"content": in.Content, "etag": in.ETag})
		},
	})
	addMCPTool(s, server, mcpTool[mcpPathIn]{
		name: "delete_file", scope: scopeContent, site: siteOf[mcpPathIn], publishes: true,
		description: "Delete a file or a folder with everything in it; the site is published without it as a new release.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpPathIn) (any, error) {
			return s.mcpCall(ctx, s.removeFile, http.MethodDelete, files(in.Site), site(in.Site), url.Values{"path": {in.Path}})
		},
	})
	addMCPTool(s, server, mcpTool[mcpRenameIn]{
		name: "rename_file", scope: scopeContent, site: siteOf[mcpRenameIn], publishes: true,
		description: "Rename or move a file or folder; published as a new release.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpRenameIn) (any, error) {
			return s.mcpCallJSON(ctx, s.renameFile, http.MethodPost, files(in.Site)+"/rename", site(in.Site), nil, map[string]string{"from": in.From, "to": in.To})
		},
	})
	addMCPTool(s, server, mcpTool[mcpPathIn]{
		name: "make_dir", scope: scopeContent, site: siteOf[mcpPathIn], publishes: true,
		description: "Create an empty folder; published as a new release.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpPathIn) (any, error) {
			return s.mcpCallJSON(ctx, s.makeDir, http.MethodPost, files(in.Site)+"/mkdir", site(in.Site), nil, map[string]string{"path": in.Path})
		},
	})
	addMCPTool(s, server, mcpTool[mcpZipIn]{
		name: "replace_site_zip", scope: scopeContent, site: siteOf[mcpZipIn], publishes: true,
		description: "Replace the whole site with a ZIP archive and publish it as a new release (blocked file types are left out and reported).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpZipIn) (any, error) {
			if base64.StdEncoding.DecodedLen(len(in.ZipBase64)) > mcpZipMax+3 {
				return nil, refuseMCP("mcp.zip_too_large", map[string]any{"max": mcpZipMax})
			}
			zip, err := base64.StdEncoding.DecodeString(in.ZipBase64)
			if err != nil {
				return nil, refuseMCP("mcp.zip_invalid", nil)
			}
			if len(zip) > mcpZipMax {
				return nil, refuseMCP("mcp.zip_too_large", map[string]any{"max": mcpZipMax})
			}
			name := in.FileName
			if name == "" {
				name = "site.zip"
			}
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			_ = mw.WriteField("confirm", replaceAll)
			part, _ := mw.CreateFormFile("file", name)
			_, _ = part.Write(zip)
			_ = mw.Close()
			return s.mcpCallBody(ctx, s.replaceContent, http.MethodPost, "/api/sites/"+in.Site+"/content", site(in.Site), nil, &body, mw.FormDataContentType())
		},
	})
	addMCPTool(s, server, mcpTool[mcpURLIn]{
		name: "replace_site_url", scope: scopeContent, site: siteOf[mcpURLIn], publishes: true,
		description: "Download a ZIP archive from an https address and publish it as the whole site, as a new release.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpURLIn) (any, error) {
			return s.mcpCallJSON(ctx, s.replaceFromURL, http.MethodPost, "/api/sites/"+in.Site+"/content/url", site(in.Site), nil, map[string]string{"url": in.URL, "confirm": replaceAll})
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "deploy_git", scope: scopeContent, site: siteOf[mcpSiteIn], publishes: true,
		description: "Publish the site from its connected Git repository and branch now, as a new release.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCallJSON(ctx, s.deployNow, http.MethodPost, "/api/sites/"+in.Site+"/source/deploy", site(in.Site), nil, map[string]string{"confirm": replaceAll})
		},
	})
	addMCPTool(s, server, mcpTool[mcpRedirectsIn]{
		name: "redirects_set", scope: scopeContent, site: siteOf[mcpRedirectsIn], publishes: true,
		description: "Replace the site's redirect rules (published as a new release). Give the version from redirects_get.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpRedirectsIn) (any, error) {
			rules := in.Redirects
			if rules == nil {
				rules = []content.Redirect{}
			}
			return s.mcpCallJSON(ctx, s.putRedirects, http.MethodPut, "/api/sites/"+in.Site+"/redirects", site(in.Site), nil, map[string]any{"redirects": rules, "version": in.Version})
		},
	})
	addMCPTool(s, server, mcpTool[mcpHoldingIn]{
		name: "holding_set", scope: scopeContent, site: siteOf[mcpHoldingIn], publishes: true,
		description: "Set the site's holding page, or go back to the panel's default. Give the version from holding_get.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpHoldingIn) (any, error) {
			body := map[string]any{"use_default": in.UseDefault, "version": in.Version}
			if in.Page != nil {
				page := *in.Page
				page.Logo = nil // the logo is chosen in the panel
				body["page"] = page
			}
			return s.mcpCallJSON(ctx, s.putSiteHolding, http.MethodPut, "/api/sites/"+in.Site+"/holding", site(in.Site), nil, body)
		},
	})

	addMCPTool(s, server, mcpTool[mcpRollbackIn]{
		name: "rollback", scope: scopePublish, site: siteOf[mcpRollbackIn], publishes: true,
		description: "Publish an earlier release again (as a new release; it can be rolled back the same way).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpRollbackIn) (any, error) {
			gen := strconv.FormatInt(in.Release, 10)
			return s.mcpCall(ctx, s.rollback, http.MethodPost, "/api/sites/"+in.Site+"/releases/"+gen+"/rollback",
				map[string]string{"id": in.Site, "gen": gen}, nil)
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "purge_cache", scope: scopePublish, site: siteOf[mcpSiteIn],
		description: "Ask Cloudflare to purge the cache of the site's host names (when a Cloudflare account is connected).",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.purgeSiteCloudflare, http.MethodPost, "/api/sites/"+in.Site+"/cloudflare/purge", site(in.Site), nil)
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "analyze", scope: scopePublish, site: siteOf[mcpSiteIn],
		description: "Start an analysis of the live release; follow it with job_status, read it with site_report.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.analyzeSite, http.MethodPost, "/api/sites/"+in.Site+"/analyze", site(in.Site), nil)
		},
	})
	addMCPTool(s, server, mcpTool[mcpSiteIn]{
		name: "optimize", scope: scopePublish, site: siteOf[mcpSiteIn], publishes: true,
		description: "Start an optimization (compressed copies, cache names); it publishes a new release when done. Follow it with job_status.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpSiteIn) (any, error) {
			return s.mcpCall(ctx, s.optimizeSite, http.MethodPost, "/api/sites/"+in.Site+"/optimize", site(in.Site), nil)
		},
	})

	addMCPTool(s, server, mcpTool[mcpStateIn]{
		name: "set_site_state", scope: scopeLifecycle, site: siteOf[mcpStateIn],
		description: "Suspend the site (visitors see its holding page), resume it, or start maintenance with an optional end.",
		run: func(ctx context.Context, p *mcpPrincipal, in mcpStateIn) (any, error) {
			return s.mcpCallJSON(ctx, s.setSiteState, http.MethodPost, "/api/sites/"+in.Site+"/state", site(in.Site), nil,
				map[string]string{"state": in.State, "maintenance_until": in.MaintenanceUntil})
		},
	})
}

// mcpWriteDryRun says what write_file would do: create or replace, the sizes, and a conflict if
// the etag is not the file's current one.
func (s *Server) mcpWriteDryRun(ctx context.Context, in mcpWriteFileIn) (any, error) {
	listing, err := s.mcpCall(ctx, s.listFiles, http.MethodGet, "/api/sites/"+in.Site+"/files", site(in.Site), nil)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"dry_run": true, "path": in.Path, "bytes": len(in.Content), "action": "create"}
	files, _ := listing["files"].([]any)
	for _, f := range files {
		m, _ := f.(map[string]any)
		if m["path"] != in.Path {
			continue
		}
		switch etag, _ := m["etag"].(string); {
		case in.ETag == "":
			return nil, refuseMCP("files.exists", nil)
		case in.ETag != etag:
			return nil, refuseMCP("files.conflict", map[string]any{"etag": etag})
		}
		out["action"], out["current_bytes"] = "replace", m["size"]
		return out, nil
	}
	if in.ETag != "" {
		return nil, refuseMCP("files.conflict", nil)
	}
	return out, nil
}
