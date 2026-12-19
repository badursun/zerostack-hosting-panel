// Package formhelper has the script that the pages of sites load to send their contact forms
// (ADR-0021). form-helper.js is the only copy: it is made small when the program starts.
package formhelper

import (
	_ "embed"
	"errors"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

//go:embed form-helper.js
var source string

// Script returns the script as it is served.
var Script = sync.OnceValues(func() ([]byte, error) {
	res := api.Transform(source, api.TransformOptions{
		Loader: api.LoaderJS, Target: api.ES2018, Charset: api.CharsetUTF8, LegalComments: api.LegalCommentsNone,
		MinifyWhitespace: true, MinifySyntax: true, MinifyIdentifiers: true,
	})
	if len(res.Errors) > 0 {
		return nil, errors.New("form helper: " + res.Errors[0].Text)
	}
	return res.Code, nil
})
