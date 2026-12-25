<p align="center">
  <img src="assets/brand/cover.webp" alt="ZeroStack: sade statik barındırma. Kendi sunucunuzda, açık kaynak. Üst üste üç bloğun yanında genel bakışı ve site listesiyle panel" width="100%">
</p>

<h1 align="center">ZeroStack Hosting Panel</h1>

<p align="center">
  <strong>Web ajansları için hafif, kendi sunucunuzda çalışan statik web sitesi barındırma paneli</strong><br>
  Çok sayıda statik web sitesini geleneksel bir barındırma yığını olmadan kendi sunucunuzda yayınlayın, yönetin ve sürdürün.<br>
  <em>Varsayılan olarak statik. İstediğinizde akıllı.</em>
</p>

<p align="center"><sub>kendi sunucunuzda · açık kaynak · statik öncelikli · ajans odaklı</sub></p>

<p align="center">
  <a href="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml"><img alt="develop dalı CI durumu" src="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml/badge.svg?branch=develop"></a>
  <a href="LICENSE"><img alt="Lisans: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg"></a>
  <img alt="Proje durumu: kararlı" src="https://img.shields.io/badge/status-stable-brightgreen.svg">
</p>

<p align="center"><a href="https://badursun.github.io/zerostack-hosting-panel/tr/"><strong>Tanıtım sayfasına bakın</strong></a></p>

<p align="center"><a href="README.md">English</a> · <strong>Türkçe</strong></p>

<p align="center">
  <img src="assets/screenshots/overview-tr.webp" alt="ZeroStack yönetim panelinde site sayıları, trafik grafiği, sunucu yükü ve haftanın trafiği, en yoğun siteler ile bağlı servisleri gösteren yan menüyle Genel bakış sayfası" width="100%">
</p>
<p align="center"><sub>ZeroStack paneli — yan menüyle Genel bakış (örnek veriler).</sub></p>

> [!IMPORTANT]
> `v0.2.1`, ZeroStack'in güncel kararlı sürümüdür. Testlerimizin dışında nelerin denendiğini ve nelerin denenmediğini
> burada yazıyoruz; kendi siteleriniz için kararı buna göre verin.
>
> Gerçek bir sunucuda veya gerçek bir hesapla denenenler: Traefik arkasında kurulum; sürüm adayları arasında (rc.1'den
> rc.4'e) ve `v0.1.0`'dan panelden imzalı güncelleme ve önceki sürüme elle dönüş; Git'ten yayınlama; Cloudflare DNS'e proxy'li A kaydı
> yazma ve Cloudflare SSL sertifikası kontrolü; SMTP üzerinden iletişim formu e-postası ve ziyaretçinin Turnstile
> doğrulaması; WebP'ye çevirme, eski dinamik sayfa adreslerinin yönlendirilmesi ve eski Türkçe kodlamalardaki sayfalar;
> Cloudflare R2'ye yedek ve tek site geri yükleme; Anthropic ve OpenAI hesaplarıyla site ajanı, istekten yayınlanan sürüme kadar.
>
> Henüz denenmeyenler: izole bir sunucuda performans ölçümü (bu yüzden hız ve kapasite rakamı vermiyoruz); temiz bir
> sunucuda her şeyi R2'den geri yükleme; OpenCode Go ile site ajanı; Resend ile gönderim; Cloudflare origin sertifikası oluşturma ve kurma,
> Cloudflare önbelleğini temizleme, “Sitem atak altında” modunu veya bot korumasını açma; otomatik konteyner
> testlerimiz dışında, boş bir sunucuya veya Caddy arkasına kurulum.

## ZeroStack nedir?

ZeroStack, Linux için **kendi sunucunuzda çalışan bir statik web sitesi barındırma panelidir**. Statik siteleri, zaten kullandığınız Caddy veya Traefik proxy'si üzerinden kendi sunucunuzda yayınlar, yönetir ve sürdürür. Bilinçli olarak küçüktür: tek bir Go programı, salt okunur tek statik origin ve tek SQLite dosyası — PHP yok, Node çalışma ortamı yok, veritabanı sunucusu yok.

Her barındırma ürününün yerini almak için değildir. Barındırma panellerinin, bulut platformlarının ve kendi sunucunuzda çalışan uygulama platformlarının statik siteler için ortak yaptığı işi bir araya getirir — dosyaları yayınlamak, alan adlarını bağlamak, siteleri yayında tutmak, formları ve yedekleri yönetmek — ve gerisini bilerek dışarıda bırakır.

İlk hedef kitle ajanslardır; serbest çalışanlar, yapay zekâyla site üretenler, statik site oluşturucu kullananlar ve eski Windows barındırmasından taşınan ekipler de buradadır.

## ZeroStack nasıl karşılaştırılır?

Tablo her ürünün tipik rolünü ve statik web siteleri için ZeroStack'in bunun yerine ne yaptığını anlatır. İfadeler geneldir: bir ürünün sundukları sürüme, plana ve kuruluma bağlıdır.

| Ürün | Statik siteler için genellikle yaptığı | ZeroStack'in yaptığı | ZeroStack'in bilerek yapmadığı |
|---|---|---|---|
| **cPanel** | Genellikle geleneksel bir barındırma yığınının kontrol panelidir: site dosyalarının yanında web sunucusu, PHP, veritabanları, e-posta, FTP ve DNS. | Statik sürümleri zaten kullandığınız Caddy veya Traefik arkasında yayınlar; alan adlarını, yenilemeleri, formları ve yedekleri tek küçük panelde tutar. | PHP, veritabanları, posta sunucusu, FTP, DNS barındırma, bayiler ve faturalama. |
| **Plesk** | Geniş bir barındırma araç seti olan genel sunucu kontrol panelidir: web sunucusu, PHP, veritabanları, posta, DNS, uzantılar ve uygulama yükleyicileri. | Yalnızca statik sitelere odaklı bir akış: ZIP, URL veya Git yayını; proxy üzerinden alan adları ve sertifikalar; formlar, yenilemeler ve yedekler. | PHP ve uygulama çalışma ortamları, veritabanları, posta sunucusu, DNS barındırma, uzantılar ve bayi araçları. |
| **Netlify** | Siteleri Git'ten derleyip kendi ağında sunan yönetilen bir bulut platformudur; önizlemeler, işlevler ve ilgili servisler sunar. | Kendi sunucunuzda çalışır; ZIP, URL veya Git sürümlerini yayınlar, DNS yönlenmeden önce imzalı önizleme bağlantısı verir ve sürüm listesinden geri dönmenizi sağlar. | Yönetilen barındırma ve küresel CDN, serverless işlevler, edge çalışma ortamları ve bulut derleme servisleri. |
| **Cloudflare Pages** | Cloudflare ağı üzerinde Git derlemeleri, doğrudan yüklemeler ve Pages Functions ile yönetilen statik barındırma. | Caddy veya Traefik arkasında kendi sunucunuzda çalışan statik origin; Cloudflare DNS, önbellek ve Turnstile için isteğe bağlı kalır. | Yönetilen edge barındırma ve işlevler; isteğe bağlı API token'ı dışında Cloudflare hesabı yönetilmez. |
| **Vercel** | Git'ten yayınlama, önizleme adresleri, framework derlemeleri, serverless ve edge işlevleri sunan yönetilen bir frontend bulutu. | Kontrol ettiğiniz bir sunucuda düz statik dosyalar; ZIP, URL veya Git'ten tek adımda yayına giren sürümler ve imzalı önizleme bağlantısı. | Yönetilen bulut barındırma ve CDN, sunucu taraflı işleme, serverless ve edge çalışma ortamları, framework'e özel araçlar. |
| **Coolify** | Uygulamaları, veritabanlarını ve konteynerleri Docker ile yayınlayan açık kaynaklı, kendi sunucunuzda çalışan bir platform; genellikle Traefik arkasında. | Statik siteler için odaklı bir panel ve salt okunur statik origin; zaten kullandığınız ters proxy'yi kullanır. | Uygulama çalışma ortamları, veritabanları, konteyner orkestrasyonu, tek tıkla servisler ve ekip hesapları. |
| **Dokploy** | Uygulamaları, veritabanlarını ve servisleri Docker içinde Traefik entegrasyonuyla yayınlayan açık kaynaklı, kendi sunucunuzda çalışan bir platform. | Yayınlama, yönlendirmeler, eski site kodlamaları, formlar, yenilemeler ve yedekler için küçük bir statik barındırma paneli. | Uygulama çalışma ortamları, veritabanları, servis şablonları, ekip hesapları ve bayiler. |

## Nerelerde kullanılır?

- **40 kurumsal sitesi olan bir ajans** — Tüm siteler alan adı, durumu, sağlığı ve yenileme tarihiyle tek listede durur. Yeni site ZIP, URL veya Git deposudur; değişiklikler sürüm olarak çıkar ve panel rotaları zaten kullandığınız proxy'de tutar.
- **Tasarımcıdan ZIP alan serbest çalışan** — Yeni site oluşturun, arşivi ekleyin, alan adını yazın ve yayınlayın; kurulacak bir PHP veya kontrol paneli yığını yoktur. Yönlendirmeler, formlar ve yenileme hatırlatmaları aynı yerde olduğu için site çalışır durumda teslim edilir.
- **Yapay zekâyla üretilmiş bir site** — Üretilen HTML, CSS ve JavaScript'i ZIP olarak kaydedin ya da Git'e gönderin ve sürüm olarak yayınlayın. DNS'i sunucuya çevirmeden önce imzalı önizlemeye bakın, gerekirse dosyayı tarayıcıda düzenleyin ve sonuç yanlışsa önceki sürüme dönün.
- **Statik yapıya taşınan eski bir ASP veya IIS sitesi** — Sayfaları statik HTML'e aktarıp ZIP olarak yükleyin. Site başına yönlendirmeler eski `.asp` adreslerini çalışır tutar, eski karakter kodlamaları (windows-125x, ISO-8859-x, Shift_JIS, GBK ve diğerleri) doğru harfleri gösterir ve yalnızca büyük/küçük harfte farklı bağlantılar Windows'taki gibi bulunup ele alınır.
- **Git'ten yayınlanan bir Astro veya Hugo sitesi** — Siteyi CI'da veya yerelde derleyin, üretilen çıktıyı bir Git deposunda, dalda veya klasörde tutun. GitHub veya GitLab hesabını bağlayıp o klasörü seçin; her push statik dosyaları yeni bir sürüm olarak yayınlar, eski sürümler geri dönebilmeniz için saklanır.
- **PHP'siz bir iletişim formu** — Sayfaya tek satır kod, forma `data-zerostack-form` özniteliğini ekleyin ya da panelin sayfalardaki bozuk formları bulmasına izin verin. Mesajlar kontrol edilir, hız sınırına tabi tutulur ve isteğe bağlı Cloudflare Turnstile ile SMTP veya Resend üzerinden iletilir; arada üçüncü taraf form servisi yoktur.
- **Müşteri siteleri için süre hatırlatması** — Her sitenin açılış ve bitiş tarihlerini girin. Tarihten 30, 7 ve 1 gün önce hatırlatma, süre dolunca da bir bildirim size gider; site sahibine de sahip bildirimleri açıksa bitiş tarihinden itibaren 7 gün içinde bir bildirim gider. Siteyi bir yıl uzatmak tek tıktır.
- **Tek sitenin yedekten geri yüklenmesi** — R2 veya S3 uyumlu başka bir bucket bağlayın; günlük yedek yalnızca değişenleri yükler. Bir geri yükleme noktası seçip tek siteyi ya da tüm kurulumu geri yükleyin; yanlış bir gizli anahtar girilirse geri yükleme hiçbir şey yazmadan durur ve nedenini açıklar.

## Panele bir bakış

Görüntülerdeki site [`examples/test-site`](examples/test-site/); Cloudflare hesabı, sertifikalar ve trafik örnek veridir.

<table>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/login-tr.webp" alt="ZeroStack logosu, kullanıcı adı ve parola alanları ile dil seçiciyi gösteren ZeroStack giriş ekranı" width="440"><br><sub>Giriş</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/site-summary-tr.webp" alt="test-site.example.com için site özeti: site önizlemesi, yayında alan adı ve SSL, Cloudflare, abonelik, formlar ve e-posta, bekletme sayfası, dosyalar, yönlendirmeler, sürümler ve performans" width="440"><br><sub>Site özeti</sub></td>
  </tr>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/file-manager-tr.webp" alt="test-site.example.com sitesinin assets, img ve index.html gibi klasör ve dosyalarını listeleyen dosya yöneticisi" width="440"><br><sub>Dosya yöneticisi</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/forms-turnstile-tr.webp" alt="test-site.example.com için Turnstile koruması sayfası yeni bir Cloudflare widget’ını ve alan adını şimdi–sonra olarak önizliyor" width="440"><br><sub>Formlar ve Turnstile</sub></td>
  </tr>
</table>

## Site oluşturma ve yayınlama

Siteye bir ad verin, alan adını girin, ZIP arşivini ekleyin ve yayınlayın. ZeroStack arşivi doğrular, yeni bir sürüm olarak yayınlar ve statik origin üzerinden sunar.

## Deneyin

Her özelliği tek seferde denemek için [`test-site.zip`](https://github.com/badursun/zerostack-hosting-panel/releases) dosyasını `v0.1.0` veya sonraki bir sürümden yükleyin (kaynak: [`examples/test-site`](examples/test-site/)).

## Nasıl çalışır?

```text
Internet ── Caddy / Traefik ──┬── panel.example.com ── zerostack control ── SQLite, backups, mail
                              └── any-site.example ─── zerostack origin  ── read-only site files
```

**control** süreci yönetim panelini çalıştırır ve bir yayın manifesti yazar. **origin** süreci yalnızca bu manifesti ve site dosyalarını okur; `GET`/`HEAD` isteklerini yanıtlar. Site trafiği veritabanına veya panele hiç dokunmaz.

## Site ajanı

Ajanı panelin herhangi bir ekranından açın, bir site seçin, neyin değişeceğini söyleyin ("yeni çalışma saatlerini
iletişim sayfasına koy") ve gereken dosyaları ya da fotoğrafları ekleyin: birden fazla, sürükleyerek ya da telefonda
kameradan.

<p align="center">
  <img src="assets/screenshots/agent-tr.webp" alt="Panelin yanında site ajanı: istek, ajanın okuduğu ve değiştirdiği dosyalar, yanıtı ve üç değişiklikli taslak ile Önizle ve Yayınla düğmeleri" width="70%">
  <img src="assets/screenshots/agent-phone-tr.webp" alt="Aynı ajan konuşması telefonda, değişen dosyaların listesi ve Yayınla düğmesiyle" width="25%">
  <br><sub>Site ajanı masaüstünde ve telefonda, örnek bir konuşmayla</sub>
</p>

- **Yalnızca taslakta** — ajan sitenin dosyalarını kendi taslağında okur ve değiştirir, canlı siteye hiç dokunmaz. Başka
  sitelere, ayarlara, parolalara ve form mesajlarına erişemez; komut satırı yoktur.
- **Yayını siz yaparsınız** — sohbetin altında değişen dosyaları görür, birini salt okunur açar ve taslağı önizleme
  adresinde önizlersiniz. Siz **Yayınla**'ya basmadan hiçbir şey canlıya çıkmaz; canlı site bu arada değiştiyse yayın,
  üzerine yazmak yerine reddedilir. Yayınlanan her taslak, önceki sürüme dönülebilen normal bir sürümdür.
- **Kendi sağlayıcınız** — Ayarlar → Yapay zekâ altında kendi API anahtarınızla Anthropic (Claude), OpenAI ya da OpenCode
  Go; modeli siz seçersiniz. Token sayıları sağlayıcıdan gelir; tutar yalnızca sağlayıcı bildirdiğinde ya da fiyatların
  tarihiyle birlikte tahmini olarak gösterilir.
- **Çalışmaya devam eder** — konuşma sunucuda sürer: tarayıcıyı kapatsanız da devam eder, başka bir cihazdan açtığınızda
  oradadır.

Ajan bu sürümde yenidir ve gerçek Anthropic ve OpenAI hesaplarıyla denendi; OpenCode Go ile çalıştığı henüz
doğrulanmadı.

## Yapay zekâ erişimi, iki aşamalı giriş, birçok site birden

- **Yapay zekâ erişimi (MCP)** — Claude Code, Claude Desktop, Cursor ya da başka bir MCP istemcisini Ayarlar →
  Yapay zekâ bölümünde tek tıkla bağlayın ve gösterilen satırı yapıştırın. İstemci, token'ın izin verdiği
  kadarıyla sitelerinizi ve dosyalarını okuyabilir, değiştirebilir, yayınlayabilir, önceki sürüme dönebilir, siteleri
  askıya alıp yeniden açabilir: her token'ın kendi izinleri (okuma, içerik, yayın, askıya alma ve sürdürme), siteleri ve süresi
  vardır, hemen iptal edilebilir. Her değişiklik önceki sürüme dönülebilen normal bir sürümdür, her çağrı denetim
  kaydındadır; *Yayından önce onay* açıkken istemcinin yayınlayacağı her şey panelde sizi bekler. Site silmek, ayarlar,
  parolalar ve form mesajları istemcinin erişiminin dışındadır. Yalnızca yerel bir program başlatabilen istemciler
  sürümdeki küçük `zerostack-mcp` programını kullanır.
- **İki aşamalı giriş** — Doğrulama uygulamasından kodlar ve on tek kullanımlık kurtarma kodu; siz açana kadar
  kapalıdır.
- **Birçok site birden** — Paneldeki **Yeni site** penceresine birden fazla ZIP bırakın ya da `zerostack admin import-sites`
  bir klasördeki her ZIP'ten bir site oluştursun. Ayrı site dışa
  aktarma aracı (`tools/siteexport`), eski bir siteyi eski adreslerinden yönlendirmeleriyle (`sayfa.asp?id=7` türü
  dahil) böyle bir ZIP'e çevirir.
- **Anahtarınız güvende** — Panel gizli anahtarın bir kopyasını saklamanızı ister, `zerostack admin rotate-key` anahtarı
  değiştirir, `zerostack restore --sites-only` anahtar kaybolsa bile siteleri yedekten geri yükler.

## v0.1 kapsamında neler var?

İlk kararlı sürüm `v0.1.0` şunları içerir:

- **ZIP, URL veya Git'ten yayınlama** — elle veya her push'ta; doğrulanan arşivler (Zip Slip, zip bombaları, güvenli olmayan dosyalar), önce hazırlanıp tek adımda yayına giren sürümler, tarayıcıda dosya yöneticisi ve kod düzenleyici.
- **Hızlı statik HTML barındırma** — önceden sıkıştırılmış Brotli ve Gzip, güçlü ETag'ler, `304` yanıtları, Range desteği, güvenli önbellek başlıkları ve parmak izli varlıklar için değişmez önbellek; panel kapalıyken origin sunmaya devam eder.
- **Caddy ve Traefik barındırma entegrasyonu** — alan adlarını Caddy Admin API'si veya Traefik dosya sağlayıcısıyla, diğer uygulamaların yollarına dokunmadan yönlendirir; DNS/TLS durumu panelde gösterilir.
- **E-posta gönderen iletişim formları** — sayfaya tek satır kod, forma bir HTML özniteliği ekleyin ya da panel sitedeki bozuk formları bulup bağlasın. Mesajlar sizin SMTP veya Resend hesabınızla site sahibine gider; iletilemeyen saklanır ve yeniden gönderilir. İmzalı tek kullanımlık token, tuzak alan, ziyaretçi ve site başına sınırlar, sessizce silmek yerine karantina ve isteğe bağlı Cloudflare Turnstile.
- **Eski siteler için** — `/about.asp` → `/about.html` ya da `/haber.asp?id=7` → `/haber-7.html` gibi site başına 301/308 kuralları, Windows sunucularında olduğu gibi yalnızca büyük/küçük harfi farklı bağlantılar ve windows-125x, ISO-8859-x, Shift_JIS, GBK gibi kodlamalardaki sayfalarda doğru harfler.
- **Önce genel bakış** — siteler ve abonelikler, 24 saatlik, 7 ve 30 günlük istek ve veri, sunucunun yükü, sırada bitecekler ve bakılması gerekenler. Yalnızca toplamlar sayılır; ziyaretçinin adresi ya da açtığı sayfalar kaydedilmez.
- **Askıya alma, yayına alma ve bakım** — kendi sayfanızla gerçek `503 Service Unavailable`: sade, logonuzla ya da iletişim bilgilerinizle. Bakım, seçtiğiniz saatte panel kapalıyken bile kendiliğinden biter; dosyalar korunur.
- **Barındırma yenileme takibi** — bitiş tarihleri, tek tıkla "1 yıl uzat", SMTP ve/veya Resend üzerinden size ve isterseniz site sahibine giden, yedekli 30/7/1 günlük hatırlatmalar; siteler otomatik olarak asla askıya alınmaz.
- **S3 uyumlu yedek deposuna yedekler** — Cloudflare R2, MinIO veya AWS S3; artımlı site başına arşivler, geri yükleme noktaları, site başına geri yükleme ve kaybedilen bir sunucuyu yedekten geri yükleyen komut.
- **İki sekme, kaybolan düzenleme yok** — Çok alanlı kayıtlar sürümlüdür: başka bir sekme veya pencere aynı ayarları ya da
  listeyi değiştirdiyse panel neyin değiştiğini gösterir ve yazdıklarınızı korur; *Güncelini al* ya da *Değişikliklerimi
  koru* seçeneklerini sunar. Düzenleyicideki taslak, oturum başka yerde sona erse de korunur.
- **Önizleme** — DNS'i sunucuya yönlenmeden siteye imzalı bir bağlantıyla bakın; varsayılan önizleme adı panelin DNS zone'unun bir seviye altında olur, böylece joker sertifikalar kapsar.
- **Daha hızlı sayfalar** — kırık bağlantıları ve ağır dosyaları bulur, planı gösterdikten sonra görselleri WebP'ye çevirir, HTML, CSS ve JavaScript'in daha küçük halini sunar, yük testi yapar.
- **Cloudflare (isteğe bağlı)** — önce/sonra görünümlü DNS kayıtları, origin sertifikaları, önbellek ve koruma.
- **Panelden güncelleme** — imzalı sürümler ve değişiklikleri panelde; yeni sürüm çalışmazsa kendiliğinden önceki sürüme dönülür.
- **Disk dolduğunda** — Yüklemeler, düzenlemeler ve yayınlar genel bir hata yerine boş yer açmayı söyleyen tek ve açık bir
  mesajla durur; yarım kalan geçici dosyalar silinir. Oturum açma, askıdaki bir siteyi silme ve arka plan temizliği, yer
  açabilmeniz için ayrılmış küçük bir alanla çalışmaya devam eder.
- **Temiz kaldırma** — `zerostack admin remove-routes`, mevcut bir Traefik veya Caddy'den yalnızca ZeroStack'e ait yolları ve
  sertifikaları listeler ve kaldırır (önce control'ü durdurun); kaldırma rehberi boş sunucu, Traefik ve Caddy
  kurulumlarını ve Traefik klasörünün değişen sahipliğinin nasıl eski haline getirileceğini anlatır.
- **Çok dilli** — önce panel, e-postalar ve herkese açık sayfalar için İngilizce ve Türkçe.
- **Küçük güvenlik yüzeyi** — tek yönetici, Argon2id parola karması, CSRF ve host kontrolleri, panelin barındırılan sitelerden yalıtılması, salt okunur ve root olmayan origin, şifreli saklanan gizli bilgiler.
- **Klavye ve ekran okuyucular** — Her sayfa ve yan panel yalnızca klavyeyle kullanılabilir: görünür odak, bir panel
  kapandığında odağın onu açan öğeye dönmesi, etiketli kontroller ve bölümler, yan menü trafiği ile sunucu grafikleri için
  ekran okuyucu özetleri, her temada açık/koyu, yüksek karşıtlık ve renk körlüğü güvenli modda WCAG AA karşıtlığı, sistemin
  hareketi azaltma tercihi, %200 yakınlaştırma ve dokunmatik ekranlarda 44 px dokunma hedefleri.

## Yol haritası

| Aşama | Kapsam | Durum |
|---|---|---|
| P0 | Temel: program dosyası, web uygulaması iskeleti, CI | ✅ Tamamlandı |
| P1 | Statik origin sunucusu | ✅ Tamamlandı |
| P2 | Kontrol düzlemi çekirdeği ve güvenlik | ✅ Tamamlandı |
| P3 | Site yaşam döngüsü (ZIP yayını, dosyalar, yönlendirmeler, askıya alma, bitiş) | ✅ Tamamlandı |
| P4 | Caddy ve Traefik sağlayıcıları | ✅ Tamamlandı |
| P5 | Yönetim paneli arayüzü | ✅ Tamamlandı |
| P6 | E-posta ve yenileme hatırlatmaları | ✅ Tamamlandı (v0.1.0) |
| P7 | Yedekleme ve geri yükleme | ✅ Tamamlandı (v0.1.0) |
| P8 | Performans analizi ve iyileştirme | ✅ Tamamlandı (v0.1.0) |
| P9 | Derleme hattı ve panel içi güncellemeler | ✅ Tamamlandı (v0.1.0) |
| P10 | Sıkılaştırma, dokümantasyon ve `v0.1.0` sürümü | ✅ Tamamlandı (v0.1.0) |
| P11 | Cloudflare entegrasyonu | ✅ Tamamlandı (v0.1.0) |
| P12 | E-postayla iletişim formları, site sahibine bildirim | ✅ Tamamlandı (v0.1.0) |
| P13 | Eski siteleri taşımaya yardım, bütün sitelerin durumu, dashboard | ✅ Tamamlandı (v0.1.0) |
| P14 | Daha sade panel, yapay zekâ erişimi (MCP), site ajanı, iki aşamalı giriş, anahtar güvenliği, toplu içe aktarma, güvenlik sıkılaştırmaları | ✅ Tamamlandı, sonraki sürümde |
| Sıradaki | İzole bir sunucuda performans ölçümü, temiz bir sunucuda her şeyi R2'den geri yükleme | ⬜ Planlandı |

## Kurulum

Docker kurulu bir Linux sunucusunda bu komut en son kararlı sürümü kurar:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash
```

Kurulum aracı kendiliğinden hiçbir zaman ön sürüm seçmez. Bir ön sürümü denemek için sürüm numarasını verin:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash -s -- --version X.Y.Z-rc.N
```

Kurulum aracı compose dosyalarını ve imajı seçilen GitHub sürümünden indirir, her dosyayı o sürümün `SHA256SUMS` dosyasıyla doğrular ve imajı `IMAGE_DIGEST` içindeki digest ile çeker. İsteğe bağlı bağımsız kontrol: program dosyası için `gh attestation verify zerostack_linux_amd64 --repo badursun/zerostack-hosting-panel`, imaj için `docker buildx imagetools inspect ghcr.io/badursun/zerostack@sha256:<digest> --format '{{ json .Provenance.SLSA }}'`.

Sunucuda Docker içinde Traefik veya Caddy çalışıyorsa kurulum aracı onu tanır, ayarını değiştirmeden ve yeniden başlatmadan ZeroStack'i yanına kurar; diğer web sunucularını yalnızca bildirir. `--check` ne bulduğunu ve ne yapacağını gösterir, hiçbir şeyi değiştirmez. Onsuz da önce bunu gösterir, sonra sorar. Ayrıntılar ve elle kurulum (İngilizce): [boş sunucuda](deploy/compose/standalone/README.md) · mevcut bir [Caddy](deploy/compose/caddy/README.md) veya [Traefik](deploy/compose/traefik/README.md) arkasında · [Docker olmadan](deploy/systemd/README.md).

Güncelleme, yedekler, kaybedilen sunucu, unutulan parola: [ZeroStack'i işletmek](deploy/OPERATIONS.md). Ters giden bir şey varsa: [Sorun giderme](deploy/TROUBLESHOOTING.tr.md). Bütün ayarlar: [CONFIGURATION.md](deploy/CONFIGURATION.md).

## SSS

### ZeroStack üretim için hazır mı?

`v0.2.1` güncel kararlı sürümdür: sınırlarını bilerek kendi statik siteleriniz için kullanabilirsiniz. Tek yönetici hesabı vardır, müşteri hesabı yoktur. Henüz az sayıda gerçek sunucuda çalışmış genç bir projedir; nelerin denenmediği bu sayfanın başındaki listede yazar. `v1.0.0`'a kadar güvenlik düzeltmelerini yalnızca en son sürüm alır; bu yüzden güncel tutun ve ona güvenmeden önce bir yedek deposu bağlayın. Bu sürümde yalnız güvendiğiniz kişilerin hazırladığı site içeriğini ve Git depolarını yayınlayın; güvenilmeyen içeriğe karşı ek sınırlar sonraki sürümlere gelecek. Ayrıntılar (İngilizce): [ZeroStack'i işletmek](deploy/OPERATIONS.md) ve [SECURITY.md](SECURITY.md).

### Statik sitede iletişim formu çalışır mı?

ZeroStack'in form iletimi tam bunun için. Sayfa düz HTML kalır, form sizin sunucunuza gönderilir, sunucu mesajı kontrol edip site sahibine e-postayla iletir. Sitenin içinde hiçbir şey çalışmaz, mesajları dışarıdan bir form servisi görmez.

### ZeroStack bir cPanel alternatifi mi?

Statik web siteleri için evet — statik web siteleri için odaklı bir **cPanel alternatifidir**. PHP, MySQL, posta kutuları, DNS barındırma, bayi hesapları veya faturalama gerekiyorsa cPanel, Plesk veya geleneksel bir barındırma paneli kullanın; bu özellikler bilinçli olarak kapsam dışındadır.

### ZeroStack PHP, veritabanları veya Node.js destekliyor mu?

Hayır. Statik HTML barındırma için geliştirilmiştir: düz HTML, CSS ve JavaScript dosyaları. PHP/ASP/CGI çalıştırma, site veritabanı sunucusu, üretimde Node çalışma ortamı ve FTP/SFTP yoktur.

### Caddy ve Traefik barındırma nasıl çalışır?

ZeroStack alan adlarınızı yönlendirmek için zaten çalıştırdığınız ters proxy'yi — Caddy Admin API'sini veya Traefik dosya sağlayıcısını — kullanır. Proxy'nizin yerini almaz veya ilgisiz yolları değiştirmez. Otomatik HTTPS Caddy veya Traefik'te kalır; ZeroStack gerçek DNS/TLS durumunu okuyup panelde gösterir.

### ZeroStack açık kaynak mı ve kendi sunucumda mı çalışır?

Evet. ZeroStack AGPL-3.0 altında açık kaynaklıdır ve kendi Linux sunucunuzda Docker ile ya da tek bir program dosyası olarak çalışır. Control servisi ve statik origin ayrı Go süreçleridir; durum bir SQLite dosyasında ve bir içerik klasöründe tutulur, satıcıya bağlı bir hizmet yoktur.

### ZeroStack kimler için?

Caddy veya Traefik çalışan bir Linux sunucusunda çok sayıda küçük statik siteyi yöneten ajanslar, serbest çalışanlar, küçük ekipler ve kendi sunucusunu yönetenler. Özellikle statik HTML'e aktarılmış eski Classic ASP/IIS sitelerini taşırken kullanışlıdır.

### ZeroStack yönetilen statik barındırma platformlarından nasıl farklı?

Yönetilen statik barındırma platformları sitelerinizi kendi altyapılarında çalıştırır. ZeroStack kendi sunucunuzda çalışır: sunucu, alan adları, TLS proxy'si ve veriler sizde kalır; yanında bu iş için tasarlanmış küçük bir yönetim paneli ve statik origin bulunur. Genel amaçlı bir barındırma paneli ile yönetilen statik platform arasındaki orta yoldur.

### Hangi diller destekleniyor?

Panel, e-postalar ve herkese açık sayfalar için desteklenen ilk diller İngilizce ve Türkçedir. Yerelleştirme dosyaları herkese açık deponun parçasıdır.

## Kapsam dışında

İçerik yönetim sistemi veya sayfa oluşturucu yok; sunucu taraflı kod (PHP, ASP, Node, CGI) yok; site veritabanları yok; FTP/SFTP yok; posta sunucusu yok; müşteri hesapları, faturalama veya çok kiracılılık yok. ZeroStack bilinçli olarak küçük kalır.

## Katkıda bulunma

Hata bildirimleri ve pull request'ler memnuniyetle karşılanır — lütfen önce [CONTRIBUTING.md](CONTRIBUTING.md) dosyasını okuyun. Çeviriler de memnuniyetle karşılanır; proje panel ve sunucu iletileri için yerelleştirme dosyalarını kullanır.

## Güvenlik

Güvenlik açıklarını lütfen özel olarak bildirin; bkz. [SECURITY.md](SECURITY.md).

## Lisans

[GNU Affero General Public License v3.0](LICENSE). ZeroStack'i özgürce kullanabilir, değiştirebilir ve kendi sunucunuzda barındırabilirsiniz; değiştirilmiş bir sürümü ağ hizmeti olarak sunarsanız değişikliklerinizi yayınlamalısınız.
