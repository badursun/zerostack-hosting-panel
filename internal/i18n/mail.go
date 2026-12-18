package i18n

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
	"sync"
)

// Mail templates live beside the message catalogs:
// mail/<lang>/<template>/{subject.txt,body.txt,body.html}, drawn by mail/layout.html.
//
//go:embed mail
var mailFiles embed.FS

// MailFS returns the embedded mail templates.
func MailFS() fs.FS {
	sub, err := fs.Sub(mailFiles, "mail")
	if err != nil {
		panic(err)
	}
	return sub
}

var (
	catalogOnce sync.Once
	catalogSet  Catalogs
)

func cachedCatalogs() Catalogs {
	catalogOnce.Do(func() {
		c, err := Load()
		if err == nil {
			catalogSet = c
		}
	})
	return catalogSet
}

// Text returns a catalog text for code without a Catalogs value at hand (mail templates).
func Text(lang, key string) string {
	if c := cachedCatalogs(); c != nil {
		return c.T(lang, key)
	}
	return key
}

// FormatDate renders a calendar date in lang ("2 January 2027" / "2 Ocak 2027") using the
// month names and date layout of the language catalog. Unknown tags fall back to English.
func FormatDate(lang string, year, month, day int) string {
	fallback := fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	c := cachedCatalogs()
	if c == nil {
		return fallback
	}
	monthName := c.T(lang, fmt.Sprintf("date.month.%d", month))
	layout := c.T(lang, "date.format")
	if strings.Contains(layout, "{day}") {
		layout = strings.ReplaceAll(layout, "{day}", fmt.Sprintf("%d", day))
		layout = strings.ReplaceAll(layout, "{month}", monthName)
		layout = strings.ReplaceAll(layout, "{year}", fmt.Sprintf("%d", year))
		return layout
	}
	return fmt.Sprintf("%d %s %d", day, monthName, year)
}
