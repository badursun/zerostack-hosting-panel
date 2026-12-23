# ZeroStack example test site

A small, fictional static site that tries ZeroStack's pages, forms, images, encodings, analysis and release zip in
one upload. It is called **Örnek Atölye** ("Example Workshop"); it is not a real business, person or service. All
addresses use `example.com` and every image is credited in [`CREDITS.md`](CREDITS.md).

**Türkçe açıklama aşağıdadır.** / The Turkish guide follows the English one.

---

## English

### Try it

1. Download **`test-site.zip`** from the assets of release `v0.1.0-rc.5` or later (it is covered by the release's `SHA256SUMS`), or
   build it from this folder with `git archive --format=zip HEAD:examples/test-site`.
2. In ZeroStack open **Sites → New site**, enter a name (for example `Örnek Atölye`) and a test domain
   (for example `test-site.example.com`), attach `test-site.zip` and create the site.
3. Open the new site and follow the list below. The ZIP also contains this README and `CREDITS.md`; they are
   published as ordinary Markdown files of the example site.

### What to try and what to see

The results below were measured against the local panel built from the same commit as this folder. Exact byte totals
can change when the example files are edited; the findings and paths stay the same.

- **Upload and publishing** — the archive has 29 files; ZeroStack skips the legacy server-side file
  `/hakkimizda.asp` (upload report: `skipped_total: 1`, reason `server_side`) and publishes the other 28 files. The
  site opens at `/` with the title **Örnek Atölye**.
- **Pages and folders** — `/`, `/hakkimizda.html`, `/hizmetler/`, `/hizmetler/tasarim.html`,
  `/hizmetler/web/detay.html`, `/galeri/`, `/iletisim/`, `/denemeler/`, `/rehber/baslangic.html` and the two archive
  pages load. The folder `/rehber/` has no `index.html`, so its directory URL returns 404 (that is intentional); the
  page itself loads at `/rehber/baslangic.html`. An unknown address such as `/eski-sayfa.html` returns the custom
  **404.html** page ("Burada bir şey yok.").
- **Fingerprinted and normal assets** — `/assets/app.3f2a1c7e.css` and `/assets/gallery.9b4d2e6a.js` are fingerprinted
  and served with an immutable cache header; `/assets/site.css` and `/assets/site.js` are unfingerprinted and are
  reported under *Unfingerprinted assets*. The gallery filter script drives the buttons on `/galeri/`.
- **Analyze** — open *Performance & optimization → Analyze* (or run the analysis job). Expected findings:
  - **Files:** 28 published files; **Broken references (4):** from `/denemeler/index.html`: `/hakkimizda.asp`,
    `/eski-sayfa.html`, `/img/olmayan-fotograf.jpg` and the broken form target `/cgi-bin/teklif.php`.
  - **Case-only links (3):** `/Hizmetler/Tasarim.html` → `/hizmetler/tasarim.html` (reported from `/denemeler/index.html`
    and `/hizmetler/web/detay.html`) and `/Rehber/Baslangic.html` → `/rehber/baslangic.html`. Clicking either link on
    the running site redirects to the real file.
  - **ASP links (1):** `/hakkimizda.asp` from `/denemeler/index.html`.
  - **Encodings (2):** `/arsiv/iso-8859-9.html` and `/arsiv/windows-1254.html`, both shown as `windows-1254`
    (ISO-8859-9 is normalised to the same browser mapping). No page is missing a charset, has the wrong charset, or
    uses mixed content or absolute external links.
  - **Large files (2) / oversized images (2):** `/img/hero-lake.jpg` (4,288 × 2,848, 12.2 MP) and
    `/img/mountain-large.png` (2,600 × 1,733, 4.5 MP); `/img/beach.jpg` is also listed under large images.
  - **Forms disabled (2):** while forms are off, `/iletisim/index.html` is listed for `/_zerostack/form-helper.js` and
    `/_zerostack/form`. They disappear after forms are switched on.
  - Add a redirect **`/hakkimizda.asp` → `/hakkimizda.html` (301)** in *Redirects*: the old link then redirects (301)
    and the next analysis no longer reports the ASP link or its broken reference.
- **Images to WebP** — *Performance & optimization → Images to WebP* shows 6 used images. Converting them:
  - **Converted (5):** `/img/beach.jpg` → `/img/beach.webp`, `/img/desert.jpg` → `/img/desert.webp`,
    `/img/hero-lake.jpg` → `/img/hero-lake.webp` (the 12.2 MP photo), `/img/lake.jpg` → `/img/lake.webp` and
    `/img/river.png` → `/img/river.webp` (PNG to lossless WebP). The converted files total about 2.66 MB before and
    2.12 MB after; `/`, `/galeri/` and `/hakkimizda.html` are rewritten to the `.webp` names.
  - **Skipped (1):** `/img/mountain-large.png` is left unchanged with the reason *too large; could not be converted
    losslessly* (it has 4.5 MP, above the 4 MP lossless PNG budget). The original JPEG/PNG files stay in place.
- **Minify code** — *Performance & optimization → Minify code* plans 16 HTML/CSS/JS files, skips the two non-UTF-8
  archive pages with reason `encoding` and minifies the other 14 (from 21,619 to 19,985 Brotli-encoded bytes in the
  measured build). After enabling it, the served copies of HTML, CSS and JS are minified while the editor/source files
  stay byte-for-byte as uploaded; `/arsiv/windows-1254.html` and `/arsiv/iso-8859-9.html` keep their original bytes and
  still show Turkish letters correctly.
- **Forms and e-mail** — open *Forms and e-mail → Connect forms*. The plan lists:
  - `/denemeler/index.html` form 0: state `broken`, target `/cgi-bin/teklif.php`, fields `ad`, `email`, `mesaj`,
    **suggested**; connecting it rewrites the action to `/_zerostack/form` and adds the form helper.
  - `/iletisim/index.html` form 0: state `connected`, target `/_zerostack/form`, fields `ad`, `email`, `mesaj` — the
    working contact form with `<div data-zerostack-turnstile></div>` for the optional Turnstile widget. It also loads
    `/_zerostack/form-helper.js`. Switch forms on first (*Receive messages*); with an e-mail service configured the
    form sends a welcome test and visitor messages (without JavaScript the message is held back for review).
- **Old encodings** — `/arsiv/windows-1254.html` and `/arsiv/iso-8859-9.html` display Turkish letters correctly and are
  served as `text/html; charset=windows-1254`; their source bytes are not UTF-8, so minification leaves them alone.
- **Release archive** — `make release-files` creates `dist/test-site.zip` from this folder and `tools/releasesign
  describe` adds it to the release's `SHA256SUMS`; the release workflow uploads it to GitHub release assets.

### Known intentional findings

Everything listed under *Broken references*, *Case-only links*, *ASP links*, *Encodings*, *Forms disabled* and the
large/oversized images is deliberate. Do not "fix" them in the example: they are the input for the panel features.
The only optional fix is the `/hakkimizda.asp` redirect above.

---

## Türkçe

### Deneyin

1. `v0.1.0-rc.5` veya sonraki bir sürümün varlıklarından **`test-site.zip`** dosyasını indirin (sürümün `SHA256SUMS` dosyasında
   vardır) ya da bu klasörden `git archive --format=zip HEAD:examples/test-site` ile üretin.
2. ZeroStack'te **Siteler → Yeni site** bölümünü açın; bir ad (örneğin `Örnek Atölye`) ve deneme alan adı (örneğin
   `test-site.example.com`) yazıp `test-site.zip` dosyasını ekleyin ve siteyi oluşturun.
3. Yeni siteyi açın ve aşağıdaki adımları izleyin. ZIP içinde bu README ve `CREDITS.md` de vardır; örnek sitenin sıradan
   Markdown dosyaları olarak yayımlanır.

### Ne denemeli, panelde ne görülür?

Aşağıdaki sonuçlar bu klasörle aynı commit'ten derlenen yerel panelde ölçüldü. Örnek dosyalar değiştirilirse bayt
toplamları değişebilir; bulgular ve yollar aynı kalır.

- **Yükleme ve yayın** — Arşivde 29 dosya vardır; ZeroStack eski sunucu taraflı `/hakkimizda.asp` dosyasını atlar
  (yükleme raporu: `skipped_total: 1`, neden `server_side`) ve diğer 28 dosyayı yayımlar. Site `/` adresinde **Örnek
  Atölye** başlığıyla açılır.
- **Sayfalar ve klasörler** — `/`, `/hakkimizda.html`, `/hizmetler/`, `/hizmetler/tasarim.html`,
  `/hizmetler/web/detay.html`, `/galeri/`, `/iletisim/`, `/denemeler/`, `/rehber/baslangic.html` ve iki arşiv sayfası
  açılır. `/rehber/` klasöründe `index.html` bilerek yoktur; klasör adresi 404 döner, sayfa `/rehber/baslangic.html`
  adresinden açılır. `/eski-sayfa.html` gibi bilinmeyen bir adres özel **404.html** sayfasını ("Burada bir şey yok.")
  gösterir.
- **Parmak izli ve normal varlıklar** — `/assets/app.3f2a1c7e.css` ve `/assets/gallery.9b4d2e6a.js` parmak izlidir ve
  değişmez (immutable) önbellek başlığıyla sunulur; `/assets/site.css` ve `/assets/site.js` parmak izi taşımaz ve
  *Parmak izsiz varlıklar* listesinde görünür. Galeri süzgeci `/galeri/` sayfasındaki düğmeleri çalıştırır.
- **Analiz** — *Performans ve iyileştirme → Analiz* adımını açın (ya da analiz işini çalıştırın). Beklenen bulgular:
  - **Dosyalar:** 28 yayımlanmış dosya; **Kırık başvurular (4):** `/denemeler/index.html` içinden `/hakkimizda.asp`,
    `/eski-sayfa.html`, `/img/olmayan-fotograf.jpg` ve bozuk formun hedefi `/cgi-bin/teklif.php`.
  - **Yalnız büyük/küçük harf farklı bağlantılar (3):** `/Hizmetler/Tasarim.html` → `/hizmetler/tasarim.html` (hem
    `/denemeler/index.html` hem `/hizmetler/web/detay.html` sayfasından) ve `/Rehber/Baslangic.html` →
    `/rehber/baslangic.html`. Çalışan sitede bu bağlantılara tıklamak gerçek dosyaya yönlendirir.
  - **ASP bağlantıları (1):** `/denemeler/index.html` içinden `/hakkimizda.asp`.
  - **Kodlamalar (2):** `/arsiv/iso-8859-9.html` ve `/arsiv/windows-1254.html`; ikisi de `windows-1254` olarak
    gösterilir (ISO-8859-9 tarayıcılarda aynı harf tablosuna eşlenir). Eksik ya da yanlış kodlamalı sayfa, karışık
    içerik ya da dışarıya giden mutlak bağlantı yoktur.
  - **Büyük dosyalar (2) / aşırı büyük görseller (2):** `/img/hero-lake.jpg` (4.288 × 2.848, 12,2 MP) ve
    `/img/mountain-large.png` (2.600 × 1.733, 4,5 MP); `/img/beach.jpg` de büyük görseller listesindedir.
  - **Formlar kapalı (2):** formlar kapalıyken `/iletisim/index.html`, `/_zerostack/form-helper.js` ve
    `/_zerostack/form` için raporlanır; formlar açılınca kaybolur.
  - *Yönlendirmeler* bölümüne **`/hakkimizda.asp` → `/hakkimizda.html` (301)** kuralını ekleyin: eski bağlantı 301 ile
    yönlendirilir ve sonraki analizde ASP bağlantısı ile kırık başvurusu görünmez.
- **Görselleri WebP'ye çevir** — *Performans ve iyileştirme → Görselleri WebP'ye çevir* planı 6 kullanılan görseli
  gösterir. Dönüştürme sonucu:
  - **Dönüşenler (5):** `/img/beach.jpg` → `/img/beach.webp`, `/img/desert.jpg` → `/img/desert.webp`,
    `/img/hero-lake.jpg` → `/img/hero-lake.webp` (12,2 MP fotoğraf), `/img/lake.jpg` → `/img/lake.webp` ve
    `/img/river.png` → `/img/river.webp` (kayıpsız PNG → WebP). Dönüşen dosyaların toplamı yaklaşık 2,66 MB'dan
    2,12 MB'a iner; `/`, `/galeri/` ve `/hakkimizda.html` yeni `.webp` adlarına göre yeniden yazılır.
  - **Atlanan (1):** `/img/mountain-large.png` değişmeden kalır; neden *çok büyük, kayıpsız dönüştürülemedi* (4,5 MP,
    4 MP'lik kayıpsız PNG sınırının üstünde). Kaynak JPEG/PNG dosyalar yerinde kalır.
- **Kodu küçült** — *Performans ve iyileştirme → Kodu küçült* 16 HTML/CSS/JS dosyasını planlar; iki UTF-8 dışı arşiv
  sayfasını `encoding` nedeniyle atlar, kalan 14 dosyayı küçültür (ölçülen derlemede 21.619'dan 19.985 Brotli
  baytına). Açıldıktan sonra HTML, CSS ve JS'nin sunulan kopyaları küçültülmüş olur; düzenleyici/kaynak dosyalar
  yüklendiği gibi kalır; `/arsiv/windows-1254.html` ve `/arsiv/iso-8859-9.html` baytları korunur ve Türkçe harfleri
  doğru gösterir.
- **Formlar ve e-posta** — *Formlar ve e-posta → Formları bağla* planı şunları listeler:
  - `/denemeler/index.html` form 0: durum `broken`, hedef `/cgi-bin/teklif.php`, alanlar `ad`, `email`, `mesaj`,
    **önerilen**; bağlanınca hedef `/_zerostack/form` olur ve form yardımcısı sayfaya eklenir.
  - `/iletisim/index.html` form 0: durum `connected`, hedef `/_zerostack/form`, alanlar `ad`, `email`, `mesaj` —
    isteğe bağlı Turnstile için `<div data-zerostack-turnstile></div>` taşıyan çalışan iletişim formu. Sayfa
    `/_zerostack/form-helper.js` yardımcısını da yükler. Önce formları açın (*Mesajları al*); e-posta servisi
    ayarlıysa form deneme mesajını ve ziyaretçi mesajlarını gönderir (JavaScript olmadan mesaj incelenmek üzere
    bekletilir).
- **Eski kodlamalar** — `/arsiv/windows-1254.html` ve `/arsiv/iso-8859-9.html` Türkçe harfleri doğru gösterir ve
  `text/html; charset=windows-1254` başlığıyla sunulur; kaynak baytları UTF-8 olmadığı için küçültme onlara dokunmaz.
- **Sürüm arşivi** — `make release-files`, bu klasörden `dist/test-site.zip` üretir; `tools/releasesign describe` onu
  sürümün `SHA256SUMS` dosyasına ekler; sürüm iş akışı GitHub sürüm varlıklarına yükler.

### Bilerek bırakılan bulgular

*Kırık başvurular*, *büyük/küçük harf bağlantıları*, *ASP bağlantıları*, *kodlamalar*, *formlar kapalı* ve büyük/aşırı
büyük görseller listelerindeki her şey bilerek bırakılmıştır. Örnekte bunları "düzeltmeyin": panel özelliklerinin
girdisi bunlardır. Tek isteğe bağlı düzeltme yukarıdaki `/hakkimizda.asp` yönlendirmesidir.
