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
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".mjs": "text/javascript; charset=utf-8", ".json": "application/json",
	".map": "application/json", ".webmanifest": "application/manifest+json",
	".xml": "application/xml", ".txt": "text/plain; charset=utf-8", ".csv": "text/csv; charset=utf-8",
	".md": "text/markdown; charset=utf-8", ".svg": "image/svg+xml",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon", ".bmp": "image/bmp",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".eot": "application/vnd.ms-fontobject",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
	".wav": "audio/wav", ".pdf": "application/pdf", ".zip": "application/zip",
	".wasm": "application/wasm",
}

// MIMEType returns the content type for a file path, or "" if the extension is not known.
func MIMEType(p string) string {
	return mimeTypes[strings.ToLower(path.Ext(p))]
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
