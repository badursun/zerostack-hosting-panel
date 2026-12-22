//go:build !webui

package webui

import (
	"io/fs"
	"testing/fstest"
)

const stubIndex = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>ZeroStack</title>` +
	`<meta name="robots" content="noindex"></head><body><p>This build does not include the panel UI. ` +
	`Build with <code>make build</code> (tag <code>webui</code>).</p></body></html>`

func assets() fs.FS {
	return fstest.MapFS{"index.html": {Data: []byte(stubIndex)}}
}

// Embedded reports whether the real UI is compiled in.
const Embedded = false
