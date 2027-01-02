package content

import "strings"

// Folded finds the paths of an index whatever their upper and lower case is. Sites that come from
// a Windows server have links such as /Images/Logo.png for /images/logo.png, and so have search
// engines and other sites.
type Folded struct {
	files     map[string]string
	redirects map[string]string
}

// Fold builds the lookup of an index. A name that exists in several spellings is left out: which
// one is meant cannot be told.
func Fold(ix *Index) *Folded {
	f := &Folded{files: make(map[string]string, len(ix.Files)), redirects: make(map[string]string, len(ix.Redirects))}
	add := func(m map[string]string, path string) {
		key := strings.ToLower(path)
		if prev, ok := m[key]; ok && prev != path {
			path = ""
		}
		m[key] = path
	}
	for p := range ix.Files {
		add(f.files, p)
	}
	for _, r := range ix.Redirects {
		add(f.redirects, RedirectKey(r.From))
	}
	return f
}

// Redirect returns the key (RedirectKey) of the rule that is meant with path, or "".
func (f *Folded) Redirect(path string) string { return f.redirects[strings.ToLower(path)] }

// File returns the address of the file or folder that is meant with path, or "". An extensionless
// address served from its .html file (HTMLFile) is returned without the extension.
func (f *Folded) File(path string) string {
	key := strings.ToLower(path)
	if !strings.HasSuffix(key, "/") {
		if actual := f.files[key]; actual != "" {
			return actual
		}
		if file := HTMLFile(key); file != "" {
			if actual := f.files[file]; actual != "" {
				return strings.TrimSuffix(actual, ".html")
			}
		}
		key += "/"
	}
	return strings.TrimSuffix(f.files[key+"index.html"], "index.html")
}

// HTMLFile is the file an extensionless page address is served from: "/about" -> "/about.html", so
// an exported /about keeps its address. It is "" for a folder address ("/about/") and when the last
// segment already has an extension.
func HTMLFile(path string) string {
	base := path[strings.LastIndexByte(path, '/')+1:]
	if base == "" || strings.Contains(base, ".") {
		return ""
	}
	return path + ".html"
}
