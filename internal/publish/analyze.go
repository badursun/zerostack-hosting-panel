package publish

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/textenc"
)

// Analysis is the measured report of the current generation of a site (P8). Everything is
// read from the index, stored derivative sizes and (for references, dimensions and obvious
// problems) the object headers; nothing is modified.
type Analysis struct {
	Generation            int64                 `json:"generation"`
	Files                 int                   `json:"files"`
	SourceBytes           int64                 `json:"source_bytes"`
	TransferBytes         int64                 `json:"transfer_bytes"`
	SavingsBytes          int64                 `json:"savings_bytes"`
	ImmutableFiles        int                   `json:"immutable_files"`
	RevalidateFiles       int                   `json:"revalidate_files"`
	CompressibleNoDerivs  []CompressibleIssue   `json:"compressible_without_derivatives"`
	UnfingerprintedAssets []AssetRef            `json:"unfingerprinted_assets"`
	LargeFiles            []AssetRef            `json:"large_files"`
	LargeImages           []AssetRef            `json:"large_images"`
	OversizedImages       []ImageAsset          `json:"oversized_images"`
	MissingReferences     []ReferenceProblem    `json:"missing_references"`
	FormsDisabled         []ReferenceProblem    `json:"forms_disabled"`
	CaseLinks             []CaseProblem         `json:"case_links"`
	MissingCharset        []string              `json:"missing_charset"`
	DoublePages           []DoublePage          `json:"double_pages"`
	Encodings             []EncodingFile        `json:"encodings"`
	WrongCharset          []string              `json:"wrong_charset"`
	MixedContent          []URLProblem          `json:"mixed_content"`
	AbsoluteLinks         []AbsoluteLinkProblem `json:"absolute_links"`
	ASPLinks              []ASPLinkProblem      `json:"asp_links"`
	Kinds                 []FileKind            `json:"kinds"`
	HeaviestPages         []PageWeight          `json:"heaviest_pages"`
	Unnamed               []AssetRef            `json:"unnamed_files"`
	ReferencesScanned     int                   `json:"references_scanned"`
	ReferenceScanLimited  bool                  `json:"reference_scan_limited,omitempty"`
	Skipped               []AnalyzeSkip         `json:"skipped,omitempty"`
}

// AnalyzeSkip is a file the analysis could not parse; it is left out of the measured findings.
type AnalyzeSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"` // parse_failed | parse_timeout | parse_too_large | read_failed
}

type CompressibleIssue struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Type   string `json:"type"`
	Reason string `json:"reason"` // too_small | too_large | not_smaller
}

type AssetRef struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Type string `json:"type,omitempty"`
}

type ImageAsset struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type ReferenceProblem struct {
	From   string `json:"from"`
	Target string `json:"target"`
	Path   string `json:"path"`
}

// CaseProblem is a link whose file exists in another spelling of upper and lower case.
// DoublePage is an address with two files: /about shows about.html, /about/ shows
// about/index.html. Visitors can land on either, so one of them should go.
type DoublePage struct {
	Path  string `json:"path"`
	HTML  string `json:"html"`
	Index string `json:"index"`
}

type CaseProblem struct {
	From   string `json:"from"`
	Target string `json:"target"`
	Actual string `json:"actual"`
}

// EncodingFile is a text file whose stored encoding is not UTF-8.
type EncodingFile struct {
	Path     string `json:"path"`
	Encoding string `json:"encoding"`
}

type URLProblem struct {
	From string `json:"from"`
	URL  string `json:"url"`
}

type AbsoluteLinkProblem struct {
	From string `json:"from"`
	URL  string `json:"url"`
	Host string `json:"host"`
	Self bool   `json:"self"`
}

type ASPLinkProblem struct {
	From   string `json:"from"`
	Target string `json:"target"`
	Path   string `json:"path"`
}

const (
	maxAnalysisList       = 100
	maxAnalyzeRefsPerPage = 1000
	maxAnalyzeRefsSite    = 500000
	maxAnalyzeText        = 2 << 20 // scan at most this much of one HTML/CSS file
	maxAnalyzeImage       = 8 << 20 // header readers for images
	maxAnalyzeRefValue    = 4096    // report at most this much of one reference
	largeFileBytes        = 1 << 20
	largeImageBytes       = 300 << 10
	oversizedImagePx      = 2560
)

var (
	htmlAttrRe   = regexp.MustCompile(`(?i)\s(?:src|href|poster|data-src)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	formActionRe = regexp.MustCompile(`(?i)<form\b[^>]*\saction\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	srcsetRe     = regexp.MustCompile(`(?i)\ssrcset\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	// A quoted url("…") / url('…') is taken whole up to its own closing quote, so the other quote
	// kind and an inner url(…) inside a data: value (an SVG filter, say) are never read as links.
	cssURLRe    = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^"'()\s]+))\s*\)`)
	metaCharset = regexp.MustCompile(`(?i)<meta[^>]+charset\s*=`)
)

// Known paths of the panel's own contact form listener. They are served by ZeroStack when
// forms are on, not files of the site, so the file map must not treat them as missing links.
func isFormPath(resolved string) bool {
	switch resolved {
	case "/_zerostack/form-helper.js", "/_zerostack/form", "/_zerostack/form/token":
		return true
	}
	return false
}

// transferBytes is the total transfer size assuming brotli, then gzip, then identity.
func transferBytes(files map[string]*content.Entry) int64 {
	var total int64
	for _, e := range files {
		total += entryTransfer(e)
	}
	return total
}

func entryTransfer(e *content.Entry) int64 {
	switch {
	case e.Enc[content.EncBrotli] > 0:
		return e.Enc[content.EncBrotli]
	case e.Enc[content.EncGzip] > 0:
		return e.Enc[content.EncGzip]
	}
	return e.Size
}

// Analyze inspects the current index generation of a site and returns measured findings.
func (p *Publisher) Analyze(ctx context.Context, site string) (Analysis, error) {
	s, err := p.Get(ctx, site)
	if err != nil {
		return Analysis{}, err
	}
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return Analysis{}, err
	}
	if ix == nil {
		return Analysis{}, ErrNotFound
	}
	var formsEnabled int
	if err := p.db.R.QueryRowContext(ctx, `SELECT forms_enabled FROM sites WHERE id = ? AND deleted_at IS NULL`, site).Scan(&formsEnabled); err != nil {
		return Analysis{}, err
	}
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return Analysis{}, err
	}
	defer reader.Close()
	files := newFileMap()
	a := Analysis{
		Generation:            gen,
		Files:                 len(ix.Files),
		TransferBytes:         transferBytes(ix.Files),
		CompressibleNoDerivs:  []CompressibleIssue{},
		UnfingerprintedAssets: []AssetRef{},
		LargeFiles:            []AssetRef{},
		LargeImages:           []AssetRef{},
		OversizedImages:       []ImageAsset{},
		MissingReferences:     []ReferenceProblem{},
		FormsDisabled:         []ReferenceProblem{},
		CaseLinks:             []CaseProblem{},
		MissingCharset:        []string{},
		DoublePages:           []DoublePage{},
		Encodings:             []EncodingFile{},
		WrongCharset:          []string{},
		MixedContent:          []URLProblem{},
		AbsoluteLinks:         []AbsoluteLinkProblem{},
		ASPLinks:              []ASPLinkProblem{},
	}
	domains := map[string]bool{}
	for _, d := range s.Domains {
		domains[strings.ToLower(d.Name)] = true
	}
	folded := content.Fold(ix)
	paths := slices.Sorted(maps.Keys(ix.Files))
	knownNames := make([]string, 0, len(ix.Files))
	knownSet := map[string]bool{}
	for pth := range ix.Files {
		name := strings.ToLower(path.Base(pth))
		if !knownSet[name] {
			knownSet[name] = true
			knownNames = append(knownNames, name)
		}
	}
	slices.Sort(knownNames)
	for _, pth := range paths {
		if dir, ok := strings.CutSuffix(pth, "/index.html"); ok && dir != "" && ix.Files[dir+".html"] != nil {
			a.DoublePages = appendCapped(a.DoublePages, DoublePage{Path: dir, HTML: dir + ".html", Index: pth})
		}
	}
	deadline := time.Now().Add(analyzeTotalBudget)
	textSkipped := false
	seenMissing := map[[32]byte]bool{}
	seenForm := map[[32]byte]bool{}
	seenURL := map[[32]byte]bool{}
	seenASP := map[[32]byte]bool{}
	refsScanned := 0
	type pendingText struct {
		item        analyzeTextItem
		storedLabel string
	}
	var pending []pendingText
	pendingBytes := 0
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		items := make([]analyzeTextItem, len(pending))
		for j := range pending {
			items[j] = pending[j].item
		}
		results, err := analyzeTexts(ctx, knownNames, items, deadline)
		if err != nil {
			return err
		}
		for j, item := range pending {
			res := results[j]
			pth := item.item.Path
			if !res.Analyzed {
				if res.SkipReason != "" {
					textSkipped = true
					a.Skipped = appendCapped(a.Skipped, AnalyzeSkip{Path: pth, Reason: res.SkipReason})
				}
				continue
			}
			encLabel := res.Charset
			if encLabel == "" {
				encLabel = item.storedLabel
			}
			if encLabel != "" && encLabel != "utf-8" {
				a.Encodings = appendCapped(a.Encodings, EncodingFile{Path: pth, Encoding: encLabel})
			}
			if item.item.IsHTML && res.Declared == "utf-8" && !res.ValidUTF8 && len(item.item.Text) < maxAnalyzeText {
				a.WrongCharset = appendStringCapped(a.WrongCharset, pth)
			}
			files.addNames(res.Names)
			if !item.item.IsHTML && !item.item.IsCSS {
				continue
			}
			if item.item.IsHTML && res.MissingCharset {
				a.MissingCharset = appendStringCapped(a.MissingCharset, pth)
			}
			var refs []string
			if refsScanned < maxAnalyzeRefsSite {
				refs = res.Refs
				if res.RefsLimited {
					a.ReferenceScanLimited = true
				}
			} else {
				a.ReferenceScanLimited = true
			}
			for _, ref := range refs {
				if refsScanned >= maxAnalyzeRefsSite {
					a.ReferenceScanLimited = true
					break
				}
				refsScanned++
				raw := strings.TrimSpace(ref)
				if raw == "" || strings.HasPrefix(raw, "#") {
					continue
				}
				low := strings.ToLower(raw)
				if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
					u, perr := url.Parse(raw)
					if perr == nil && u.Host != "" {
						host := strings.ToLower(u.Hostname())
						a.AbsoluteLinks = appendCapped(a.AbsoluteLinks, AbsoluteLinkProblem{From: pth, URL: clipAnalyzeRef(raw), Host: clipAnalyzeRef(host), Self: isSelfHost(host, domains)})
					}
					if strings.HasPrefix(low, "http://") {
						key := analyzeSeenKey(pth, raw)
						if !seenURL[key] {
							seenURL[key] = true
							a.MixedContent = appendCapped(a.MixedContent, URLProblem{From: pth, URL: clipAnalyzeRef(raw)})
						}
					}
					continue
				}
				resolved, ok := resolveReference(pth, raw)
				if !ok {
					continue
				}
				if isFormPath(resolved) {
					if formsEnabled == 0 {
						key := analyzeSeenKey(pth, raw)
						if !seenForm[key] {
							seenForm[key] = true
							a.FormsDisabled = appendCapped(a.FormsDisabled, ReferenceProblem{From: pth, Target: clipAnalyzeRef(raw), Path: clipAnalyzeRef(resolved)})
						}
					}
					continue
				}
				actual := folded.File(resolved)
				htmlFile := content.HTMLFile(resolved)
				if htmlFile != "" && ix.Files[resolved] == nil && ix.Files[htmlFile] != nil {
					// /about is served from about.html.
					files.use(pth, htmlFile)
					continue
				}
				if ix.Files[resolved] != nil || (actual != "" && ix.Files[actual] != nil) {
					target := resolved
					if ix.Files[resolved] == nil {
						target = actual
					}
					files.use(pth, target)
				}
				if _, exists := ix.Files[resolved]; !exists {
					// A folder reference may resolve to its index.html; a redirect rule also
					// covers the path.
					if _, dirExists := ix.Files[strings.TrimSuffix(resolved, "/")+"/index.html"]; !dirExists && folded.Redirect(resolved) == "" {
						key := analyzeSeenKey(pth, raw)
						if seenMissing[key] {
							continue
						}
						seenMissing[key] = true
						if actual != "" && strings.TrimSuffix(actual, "/") != strings.TrimSuffix(resolved, "/") {
							a.CaseLinks = appendCapped(a.CaseLinks, CaseProblem{From: pth, Target: clipAnalyzeRef(raw), Actual: clipAnalyzeRef(actual)})
						} else {
							a.MissingReferences = appendCapped(a.MissingReferences, ReferenceProblem{From: pth, Target: clipAnalyzeRef(raw), Path: clipAnalyzeRef(resolved)})
						}
					}
				}
				resolvedBase := strings.ToLower(resolved)
				if strings.HasSuffix(resolvedBase, ".asp") || strings.HasSuffix(resolvedBase, ".aspx") {
					if folded.Redirect(resolved) == "" && folded.Redirect(raw) == "" {
						key := analyzeSeenKey(pth, raw)
						if !seenASP[key] {
							seenASP[key] = true
							a.ASPLinks = appendCapped(a.ASPLinks, ASPLinkProblem{From: pth, Target: clipAnalyzeRef(raw), Path: clipAnalyzeRef(resolved)})
						}
					}
				}
			}
		}
		clear(pending)
		pending = pending[:0]
		pendingBytes = 0
		return nil
	}
	type pendingImage struct {
		path string
		size int64
		data []byte
	}
	var pendingImages []pendingImage
	pendingImageBytes := 0
	flushImages := func() error {
		if len(pendingImages) == 0 {
			return nil
		}
		images := make([][]byte, len(pendingImages))
		for j := range pendingImages {
			images[j] = pendingImages[j].data
		}
		results, err := analyzeImages(ctx, images, deadline)
		if err != nil {
			return err
		}
		for j, item := range pendingImages {
			res := results[j]
			if res.SkipReason != "" {
				a.Skipped = appendCapped(a.Skipped, AnalyzeSkip{Path: item.path, Reason: res.SkipReason})
				continue
			}
			if res.OK && (res.Width > oversizedImagePx || res.Height > oversizedImagePx) {
				a.OversizedImages = appendCapped(a.OversizedImages, ImageAsset{Path: item.path, Size: item.size, Width: res.Width, Height: res.Height})
			}
		}
		clear(pendingImages)
		pendingImages = pendingImages[:0]
		pendingImageBytes = 0
		return nil
	}
	for _, pth := range paths {
		if err := ctx.Err(); err != nil {
			return Analysis{}, err
		}
		e := ix.Files[pth]
		base := e.Type
		if i := strings.IndexByte(base, ';'); i >= 0 {
			base = strings.TrimSpace(base[:i])
		}
		storedLabel := ""
		if policy.IsTextType(base) {
			storedLabel = textenc.CharsetFromType(e.Type)
		}
		a.SourceBytes += e.Size
		files.add(pth, e)
		if e.Cache == policy.CacheImmutable {
			a.ImmutableFiles++
		} else {
			a.RevalidateFiles++
		}
		if policy.Compressible(e.Type) && len(e.Enc) == 0 {
			reason := "not_smaller"
			switch {
			case e.Size < policy.MinCompressSize:
				reason = "too_small"
			case e.Size > content.MaxCompressSize:
				reason = "too_large"
			}
			a.CompressibleNoDerivs = appendCapped(a.CompressibleNoDerivs, CompressibleIssue{Path: pth, Size: e.Size, Type: e.Type, Reason: reason})
		}
		if e.Cache == policy.CacheRevalidate {
			ext := strings.ToLower(path.Ext(pth))
			if ext == ".js" || ext == ".mjs" || ext == ".css" {
				a.UnfingerprintedAssets = appendCapped(a.UnfingerprintedAssets, AssetRef{Path: pth, Size: e.Size, Type: e.Type})
			}
		}
		if e.Size > largeFileBytes {
			a.LargeFiles = appendCapped(a.LargeFiles, AssetRef{Path: pth, Size: e.Size, Type: e.Type})
		}
		isImage := strings.HasPrefix(base, "image/") && base != "image/svg+xml" && base != "image/x-icon"
		if isImage && e.Size > largeImageBytes {
			a.LargeImages = appendCapped(a.LargeImages, AssetRef{Path: pth, Size: e.Size, Type: e.Type})
		}
		if isImage {
			data, ierr := p.readImageObject(reader, site, e)
			if ierr != nil {
				if ctx.Err() != nil {
					return Analysis{}, ctx.Err()
				}
				a.Skipped = appendCapped(a.Skipped, AnalyzeSkip{Path: pth, Reason: "read_failed"})
			} else {
				pendingImages = append(pendingImages, pendingImage{path: pth, size: e.Size, data: data})
				pendingImageBytes += len(data)
				if pendingImageBytes >= analyzeImageBatchBytes || len(pendingImages) >= analyzeImageBatchItems {
					if err := flushImages(); err != nil {
						return Analysis{}, err
					}
				}
			}
		}
		isHTML := strings.HasPrefix(e.Type, "text/html")
		isCSS := strings.HasPrefix(e.Type, "text/css")
		kind := fileKind(pth, e.Type)
		if !isHTML && !isCSS && kind != "scripts" && !strings.Contains(e.Type, "json") && !strings.Contains(e.Type, "xml") {
			if storedLabel != "" && storedLabel != "utf-8" {
				if err := flush(); err != nil {
					return Analysis{}, err
				}
				a.Encodings = appendCapped(a.Encodings, EncodingFile{Path: pth, Encoding: storedLabel})
			}
			continue
		}
		text, err := p.readTextObject(reader, site, e, maxAnalyzeText)
		if err != nil {
			if ctx.Err() != nil {
				return Analysis{}, ctx.Err()
			}
			textSkipped = true
			a.Skipped = appendCapped(a.Skipped, AnalyzeSkip{Path: pth, Reason: "read_failed"})
			continue
		}
		pending = append(pending, pendingText{item: analyzeTextItem{Path: pth, Text: text, IsHTML: isHTML, IsCSS: isCSS}, storedLabel: storedLabel})
		pendingBytes += len(text)
		if pendingBytes >= analyzeTextBatchBytes || len(pending) >= analyzeTextBatchItems {
			if err := flush(); err != nil {
				return Analysis{}, err
			}
		}
	}
	if err := flush(); err != nil {
		return Analysis{}, err
	}
	if err := flushImages(); err != nil {
		return Analysis{}, err
	}
	a.ReferencesScanned = refsScanned
	a.SavingsBytes = a.SourceBytes - a.TransferBytes
	a.Kinds, a.HeaviestPages = files.kindList(), files.heaviest(ix.Files)
	if textSkipped {
		a.Unnamed = []AssetRef{}
	} else {
		a.Unnamed = files.unnamed(ix.Files)
	}
	return a, nil
}

func isSelfHost(host string, domains map[string]bool) bool {
	if domains[host] {
		return true
	}
	if strings.HasPrefix(host, "www.") && domains[strings.TrimPrefix(host, "www.")] {
		return true
	}
	if domains["www."+host] {
		return true
	}
	return false
}

func clipAnalyzeRef(s string) string {
	if len(s) <= maxAnalyzeRefValue {
		return s
	}
	return strings.Clone(s[:maxAnalyzeRefValue])
}

func analyzeSeenKey(from, raw string) [32]byte {
	return sha256.Sum256([]byte(from + "\x00" + raw))
}

func appendCapped[T any](list []T, item T) []T {
	if len(list) >= maxAnalysisList {
		return list
	}
	return append(list, item)
}

func appendStringCapped(list []string, item string) []string {
	if len(list) >= maxAnalysisList {
		return list
	}
	return append(list, item)
}

func (p *Publisher) readTextObject(reader *content.Reader, site string, e *content.Entry, limit int64) ([]byte, error) {
	f, err := reader.OpenObject(site, e)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func (p *Publisher) readImageObject(reader *content.Reader, site string, e *content.Entry) ([]byte, error) {
	f, err := reader.OpenObject(site, e)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxAnalyzeImage))
}

// scanReferences extracts resource references from HTML attributes, srcset and CSS url()s.
func scanReferences(text []byte, isHTML, isCSS bool) ([]string, bool) {
	out := make([]string, 0, 32)
	limited := false
	add := func(v string) {
		if len(out) >= maxAnalyzeRefsPerPage {
			limited = true
			return
		}
		out = append(out, v)
	}
	scan := func(re *regexp.Regexp, pick func([][]byte) string) {
		remaining := maxAnalyzeRefsPerPage - len(out)
		if remaining <= 0 {
			return
		}
		for _, m := range re.FindAllSubmatch(text, remaining+1) {
			if len(out) >= maxAnalyzeRefsPerPage {
				limited = true
				return
			}
			add(pick(m))
		}
	}
	if isHTML {
		scan(htmlAttrRe, func(m [][]byte) string { return string(firstNonNil(m[1], m[2], m[3])) })
		scan(formActionRe, func(m [][]byte) string { return string(firstNonNil(m[1], m[2], m[3])) })
		if remaining := maxAnalyzeRefsPerPage - len(out); remaining > 0 {
			for _, m := range srcsetRe.FindAllSubmatch(text, remaining+1) {
				if len(out) >= maxAnalyzeRefsPerPage {
					limited = true
					break
				}
				v := string(firstNonNil(m[1], m[2]))
				for _, part := range strings.Split(v, ",") {
					if len(out) >= maxAnalyzeRefsPerPage {
						limited = true
						break
					}
					fields := strings.Fields(part)
					if len(fields) > 0 {
						add(fields[0])
					}
				}
			}
		}
	}
	if isHTML || isCSS {
		scan(cssURLRe, func(m [][]byte) string { return string(firstNonNil(m[1], m[2], m[3])) })
	}
	return out, limited || len(out) >= maxAnalyzeRefsPerPage
}
func firstNonNil(b ...[]byte) []byte {
	for _, x := range b {
		if len(x) > 0 {
			return x
		}
	}
	return nil
}

// resolveReference turns a reference from fromPath into a canonical absolute site path.
// External URLs, data/mailto/javascript links and protocol-relative URLs are ignored.
func resolveReference(fromPath, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	// "#id" and its encoded form "%23id" (url(%23noise) in SVG) point into the page itself.
	if ref == "" || strings.HasPrefix(ref, "#") || len(ref) >= 3 && strings.EqualFold(ref[:3], "%23") {
		return "", false
	}
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "//") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "tel:") || strings.HasPrefix(lower, "javascript:") {
		return "", false
	}
	if strings.Contains(ref, ":") {
		return "", false
	}
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		ref = ref[:i]
	}
	if ref == "" {
		return "", false
	}
	if dec, err := url.PathUnescape(ref); err == nil {
		ref = dec
	}
	if strings.Contains(ref, "\\") || strings.ContainsRune(ref, 0) {
		return "", false
	}
	var full string
	if strings.HasPrefix(ref, "/") {
		full = path.Clean(ref)
	} else {
		full = path.Clean(path.Join(path.Dir(fromPath), ref))
	}
	if !strings.HasPrefix(full, "/") || strings.Contains(full, "..") {
		return "", false
	}
	if full == "/" || strings.HasSuffix(ref, "/") {
		if !strings.HasSuffix(full, "/") {
			full += "/"
		}
		full += "index.html"
	}
	return full, true
}

// webpDimensions reads width/height from a WebP header (VP8, VP8L or VP8X), header only.
func webpDimensions(data []byte) (int, int, bool) {
	if len(data) < 30 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, false
	}
	chunk := string(data[12:16])
	p := data[20:]
	switch chunk {
	case "VP8X":
		if len(p) < 10 {
			return 0, 0, false
		}
		w := int(uint32(p[4])|uint32(p[5])<<8|uint32(p[6])<<16) + 1
		h := int(uint32(p[7])|uint32(p[8])<<8|uint32(p[9])<<16) + 1
		return w, h, true
	case "VP8L":
		if len(p) < 5 || p[0] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(p[1:5])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, true
	case "VP8 ":
		if len(p) < 10 || p[3] != 0x9d || p[4] != 0x01 || p[5] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(p[6:8]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(p[8:10]) & 0x3fff)
		return w, h, true
	}
	return 0, 0, false
}
