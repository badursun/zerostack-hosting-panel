package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The backup storage holds site files and the site list without encryption, while secrets and the
// database copy are encrypted. User-facing text must not claim that every backup is unreadable
// without the key.
func TestBackupEncryptionScopeIsDocumented(t *testing.T) {
	root := filepath.Join("..", "..")
	cases := []struct {
		path string
		want []string
	}{
		{"deploy/OPERATIONS.md", []string{
			"Keep these storage details and ZEROSTACK_SECRET_KEY in a safe place outside this server",
			"Site files and the site list are stored unencrypted in backups",
			"site owners' e-mail addresses",
			"database backup are encrypted",
			"ZEROSTACK_SECRET_KEY",
			"Keep the bucket to yourself",
		}},
		{"deploy/guides/r2-backups.md", []string{
			"Keep these storage details and ZEROSTACK_SECRET_KEY in a safe place outside this server",
			"Site files and the site list are stored unencrypted in backups",
			"database backup are encrypted",
			"Keep the bucket to yourself",
		}},
		{"deploy/guides/r2-backups.tr.md", []string{
			"Bu yedek deposu bilgilerini ve ZEROSTACK_SECRET_KEY değerini sunucu dışında güvenli bir yerde saklayın",
			"Site dosyaları ve site listesi yedekte şifresiz durur",
			"e-posta adresleri",
			"veritabanı yedeği şifrelidir",
			"ZEROSTACK_SECRET_KEY",
			"Bucket'ı yalnız size ait tutun",
		}},
		{"web/src/locales/en.json", []string{
			"Keep these storage details and ZEROSTACK_SECRET_KEY in a safe place outside this server",
			"Site files and the site list are stored unencrypted in backups",
			"site list includes the site owners' e-mail addresses",
			"database backup are encrypted",
			"ZEROSTACK_SECRET_KEY",
			"Keep the bucket to yourself",
		}},
		{"web/src/locales/tr.json", []string{
			"Bu yedek deposu bilgilerini ve ZEROSTACK_SECRET_KEY değerini sunucu dışında güvenli bir yerde saklayın",
			"Site dosyaları ve site listesi yedekte şifresiz durur",
			"e-posta adresleri",
			"veritabanı yedeği şifrelidir",
			"ZEROSTACK_SECRET_KEY",
			"Bucket'ı yalnız size ait tutun",
		}},
		{"SECURITY.md", []string{
			"publish only site content and Git repositories prepared by people you trust",
			"additional limits\nfor untrusted content will arrive in later releases",
		}},
		{"README.md", []string{
			"publish only site content and Git repositories prepared by people you trust",
			"additional limits for untrusted content will arrive in later releases",
		}},
		{"README.tr.md", []string{
			"Bu sürümde yalnız güvendiğiniz kişilerin hazırladığı site içeriğini ve Git depolarını yayınlayın; güvenilmeyen içeriğe karşı ek sınırlar sonraki sürümlere gelecek.",
		}},
	}
	for _, tc := range cases {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(tc.path)))
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		flat := strings.Join(strings.Fields(string(b)), " ")
		flat = strings.ReplaceAll(flat, "`", "")
		for _, want := range tc.want {
			want = strings.ReplaceAll(want, "`", "")
			if !strings.Contains(flat, strings.Join(strings.Fields(want), " ")) {
				t.Errorf("%s does not say %q", tc.path, want)
			}
		}
	}
}
