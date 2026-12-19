package mail

import (
	"io/fs"
	"strings"
	"sync"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

// The brand logo is carried inside the mail as an inline image: remote images are blocked by
// default in Outlook and the panel may not be reachable from the recipient. The embedded PNG
// is rendered from assets/brand/logo-dark.svg at 2x (displayed at 148x38) on a dark safe
// background so it stays readable in light and dark mail views.
const (
	MailLogoContentID = "zerostack-logo@zerostack"
	MailLogoFilename  = "zerostack-logo.png"
)

var (
	logoOnce sync.Once
	logoData []byte
)

func logoPNG() []byte {
	logoOnce.Do(func() {
		b, err := fs.ReadFile(i18n.MailFS(), "logo.png")
		if err != nil {
			panic("mail logo missing: " + err.Error())
		}
		logoData = b
	})
	return logoData
}

// hasInlineLogo reports whether the HTML refers to the embedded brand logo, so messages that
// do not (plain test messages, generated notices without the shared layout) stay unchanged.
func hasInlineLogo(html string) bool {
	return html != "" && strings.Contains(html, "cid:"+MailLogoContentID)
}
