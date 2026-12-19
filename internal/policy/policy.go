// Package policy holds the static rules shared by publication and serving: MIME types, which
// types are worth precompressing, and which file names are safe to cache immutably.
package policy

import (
	"path"
	"regexp"
	"strings"
)

// mimeTypes is the explicit extension table. Serving never sniffs content.
var mimeTypes = map[string]string{
	".html": "text/html", ".htm": "text/html",
	".css": "text/css", ".js": "text/javascript",
	".mjs": "text/javascript", ".json": "application/json",
	".map": "application/json", ".webmanifest": "application/manifest+json",
	".xml": "application/xml", ".txt": "text/plain", ".csv": "text/csv",
	".md": "text/markdown", ".svg": "image/svg+xml",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon", ".bmp": "image/bmp",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".eot": "application/vnd.ms-fontobject",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
	".wav": "audio/wav", ".pdf": "application/pdf", ".zip": "application/zip",
	".wasm": "application/wasm",
}

// MIMEType returns the base media type for a file path, without a charset parameter, or ""
// if the extension is not known. The stored content type adds the detected charset.
func MIMEType(p string) string {
	return mimeTypes[strings.ToLower(path.Ext(p))]
}

// IsTextType reports whether a media type (with or without parameters) is text whose encoding
// is detected and named in the Content-Type header.
func IsTextType(contentType string) bool {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(contentType)), ";")
	base = strings.TrimSpace(base)
	if strings.HasPrefix(base, "text/") {
		return true
	}
	switch base {
	case "application/json", "application/xml", "application/manifest+json", "image/svg+xml":
		return true
	}
	return false
}

var compressible = map[string]bool{
	"text/html": true, "text/css": true, "text/javascript": true, "text/plain": true,
	"text/csv": true, "text/markdown": true, "application/json": true,
	"application/manifest+json": true, "application/xml": true, "image/svg+xml": true,
	"image/x-icon": true, "image/bmp": true, "font/ttf": true, "font/otf": true,
	"application/vnd.ms-fontobject": true, "application/wasm": true,
}

// Compressible reports whether precompressing this content type is worthwhile.
// Already-compressed formats (images, woff2, media, zip, pdf) are excluded.
func Compressible(contentType string) bool {
	base, _, _ := strings.Cut(contentType, ";")
	return compressible[strings.TrimSpace(base)]
}

// MinCompressSize is the smallest file worth precompressing.
const MinCompressSize = 1024

// Cache classes stored in a site index.
const (
	CacheRevalidate = "revalidate" // public, no-cache
	CacheImmutable  = "immutable"  // public, max-age=31536000, immutable
)

// A fingerprint is a name segment of 8+ hex characters mixing digits and letters, or 8+ base64url characters that mix
// letters and digits, separated by '.' or '-' from the rest of the name:
// app.3f9a1c2b.js, main-B7xQ2k9a.css, chunk.abcdef0123456789.mjs.
var (
	hexSegment = regexp.MustCompile(`^[0-9a-fA-F]{8,}$`)
	b64Segment = regexp.MustCompile(`^[0-9A-Za-z_]{8,}$`)
	hasDigit   = regexp.MustCompile(`[0-9]`)
	hasLetter  = regexp.MustCompile(`[A-Za-z]`)
)

// CacheClass decides how long browsers may cache a file, from its URL path alone.
// HTML is never immutable; anything without a recognisable fingerprint revalidates.
func CacheClass(p string) string {
	name := path.Base(p)
	ext := strings.ToLower(path.Ext(name))
	if ext == ".html" || ext == ".htm" || ext == "" {
		return CacheRevalidate
	}
	stem := strings.TrimSuffix(name, path.Ext(name))
	for _, seg := range strings.FieldsFunc(stem, func(r rune) bool { return r == '.' || r == '-' }) {
		if seg == stem {
			continue // the whole name is not a fingerprint of itself
		}
		// Hex fingerprints must mix digits and letters, so dates and version numbers
		// (photo-20240101.jpg) are not mistaken for hashes; a rare all-digit hash just revalidates.
		if hexSegment.MatchString(seg) && hasDigit.MatchString(seg) && hasLetter.MatchString(seg) {
			return CacheImmutable
		}
		if b64Segment.MatchString(seg) && hasDigit.MatchString(seg) && hasLetter.MatchString(seg) &&
			strings.ToLower(seg) != seg && strings.ToUpper(seg) != seg {
			return CacheImmutable
		}
	}
	return CacheRevalidate
}

// CacheControl returns the Cache-Control header value for a cache class.
func CacheControl(class string) string {
	if class == CacheImmutable {
		return "public, max-age=31536000, immutable"
	}
	return "public, no-cache"
}

// Reasons a file is not published.
const (
	SkipServerSide  = "server_side" // .asp, .php, ... (source must never be served)
	SkipSensitive   = "sensitive"   // .env, .git, .htaccess, keys, configs
	SkipExecutable  = "executable"  // .exe, .sh, ...
	SkipSystem      = "system"      // .DS_Store, Thumbs.db, __MACOSX
	SkipHidden      = "hidden"      // other dot-files and dot-directories
	SkipUnsupported = "unsupported" // extension not in the MIME table
)

var blockedExt = map[string]string{
	".asp": SkipServerSide, ".aspx": SkipServerSide, ".asa": SkipServerSide, ".ascx": SkipServerSide,
	".ashx": SkipServerSide, ".asmx": SkipServerSide, ".cshtml": SkipServerSide, ".vbhtml": SkipServerSide,
	".php": SkipServerSide, ".phtml": SkipServerSide, ".php5": SkipServerSide, ".inc": SkipServerSide,
	".cgi": SkipServerSide, ".pl": SkipServerSide, ".py": SkipServerSide, ".rb": SkipServerSide,
	".jsp": SkipServerSide, ".cfm": SkipServerSide, ".shtml": SkipServerSide, ".vb": SkipServerSide, ".cs": SkipServerSide,
	".config": SkipSensitive, ".ini": SkipSensitive, ".env": SkipSensitive, ".htaccess": SkipSensitive,
	".htpasswd": SkipSensitive, ".key": SkipSensitive, ".pem": SkipSensitive, ".crt": SkipSensitive,
	".p12": SkipSensitive, ".pfx": SkipSensitive, ".sql": SkipSensitive, ".mdb": SkipSensitive,
	".accdb": SkipSensitive, ".db": SkipSensitive, ".sqlite": SkipSensitive, ".bak": SkipSensitive,
	".log": SkipSensitive, ".dll": SkipExecutable, ".exe": SkipExecutable, ".bat": SkipExecutable,
	".cmd": SkipExecutable, ".ps1": SkipExecutable, ".sh": SkipExecutable, ".jar": SkipExecutable,
	".war": SkipExecutable, ".msi": SkipExecutable, ".com": SkipExecutable, ".scr": SkipExecutable,
}

var systemNames = map[string]bool{".ds_store": true, "thumbs.db": true, "desktop.ini": true, "__macosx": true}

// Publishable reports whether a site-relative URL path may be published, and why not.
// Every path segment is checked, so /.git/config and /app_data/x.mdb are both refused.
func Publishable(p string) (bool, string) {
	segs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, seg := range segs {
		lower := strings.ToLower(seg)
		if systemNames[lower] {
			return false, SkipSystem
		}
		if strings.HasPrefix(seg, ".") && !(i == 0 && lower == ".well-known") {
			if lower == ".git" || lower == ".svn" || lower == ".env" || strings.HasPrefix(lower, ".ht") {
				return false, SkipSensitive
			}
			return false, SkipHidden
		}
		if lower == "web.config" || lower == "global.asa" || lower == "app_data" || lower == "bin" && i < len(segs)-1 {
			return false, SkipSensitive
		}
	}
	ext := strings.ToLower(path.Ext(p))
	if reason, ok := blockedExt[ext]; ok {
		return false, reason
	}
	if MIMEType(p) == "" {
		return false, SkipUnsupported
	}
	return true, ""
}

// Editable reports whether a file of this type may be opened in the text editor.
func Editable(contentType string) bool {
	base, _, _ := strings.Cut(contentType, ";")
	switch strings.TrimSpace(base) {
	case "text/html", "text/css", "text/javascript", "application/json", "application/xml",
		"text/plain", "text/csv", "text/markdown", "image/svg+xml", "application/manifest+json":
		return true
	}
	return false
}
