<p align="center">
  <img src="assets/brand/cover.webp" alt="ZeroStack: sade statik barındırma. Kendi sunucunuzda, açık kaynak. Üst üste üç bloğun yanında genel bakışı ve site listesiyle panel" width="100%">
</p>

<h1 align="center">ZeroStack Hosting Panel</h1>

<p align="center">
  <strong>Hafif, açık kaynaklı bir kontrol paneliyle kendi sunucunuzda statik web sitesi barındırma.</strong><br>
  Tek Go ikilisi · tek SQLite dosyası · mevcut Caddy veya Traefik'iniz · PHP yok, Node yok, veritabanı sunucusu yok.
</p>

<p align="center">
  <a href="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml"><img alt="develop dalı CI durumu" src="https://github.com/badursun/zerostack-hosting-panel/actions/workflows/ci.yml/badge.svg?branch=develop"></a>
  <a href="LICENSE"><img alt="Lisans: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg"></a>
  <img alt="Proje durumu: sürüm adayı" src="https://img.shields.io/badge/status-release--candidate-orange.svg">
</p>

<p align="center"><a href="README.md">English</a> · <strong>Türkçe</strong></p>

<p align="center">
  <img src="assets/screenshots/overview-tr.webp" alt="ZeroStack yönetim panelinde site sayıları, trafik grafiği, sunucu yükü ve haftanın trafiği, en yoğun siteler ile bağlı servisleri gösteren yan menüyle Genel bakış sayfası" width="100%">
</p>
<p align="center"><sub>ZeroStack paneli — yan menüyle Genel bakış (örnek veriler).</sub></p>

> [!IMPORTANT]
> ZeroStack, `v0.1.0` öncesi sürüm adayı aşamasındadır: sürüm adayı yayımlandı ve gerçek bir sunucuda deneniyor. Henüz
> üretim kullanımına hazır değildir; ilk kararlı sürüm `v0.1.0` olacaktır ve buradaki ekran görüntüleri mevcut derlemeyi
> gösterir.
>
> Şimdiye kadar gerçek servislerle denenenler: SMTP üzerinden iletişim formu e-postası, Cloudflare API token'ı ve Turnstile
> widget kurulumu, Cloudflare R2'ye yedek ve tek site geri yükleme. Resend ile gönderim, Cloudflare DNS ve sertifika
> değişiklikleri, Turnstile ziyaretçi doğrulaması ve kapatma henüz denenmedi. Gerçek sunucuya kurulum ve yayımlanmış sürüm
> hattı bu sürüm adayıyla deneniyor.

## ZeroStack nedir?

ZeroStack, Linux için kendi sunucunuzda çalıştırabileceğiniz bir **statik web sitesi barındırma platformu** ve **statik site barındırma panelidir**. Açık kaynaklı bir **barındırma kontrol paneli** olarak hafif kalır: HTML, CSS ve JavaScript'ten oluşan bir ZIP yükleyin, bir alan adı bağlayın ve sitenizi hâlihazırda kullandığınız Caddy veya Traefik sunucusu üzerinden yayınlayın. **Statik web siteleri için odaklı bir cPanel alternatifidir** — PHP yok, Node çalışma zamanı yok, veritabanı sunucusu yok; yalnızca küçük bir Go kontrol servisi, salt okunur bir statik origin ve bir SQLite dosyası vardır.

Kendi sunucusunda statik site barındıran kişilerin dört günlük sorununu çözer:

- **Statik sitelerde iletişim formu** — Statik bir sayfa e-posta gönderemez; site taşınınca ilk bozulan şey formdur. ZeroStack mesajları kendisi iletir: PHP betiği de, üçüncü taraf form servisi de gerekmez.
- **Eski siteleri Windows/IIS'ten taşımak** — Classic ASP sayfalarını statik HTML'e aktarın, eski `.asp` adreslerini site başına yönlendirmelerle çalışır tutun ve eski sunucuyu kapatın.
- **Tam bir barındırma yığını olmadan çok sayıda küçük siteyi yönetmek** — ajanslar, serbest çalışanlar ve ekipler; PHP, MySQL, posta ve FTP servislerini sürdürmek zorunda kalmadan yayınlama, dosya düzenleme, yenileme, askıya alma/yayına alma ve yedeklemeyi tek yerden yapar.
- **Statik barındırmayı basit ve kendi sunucunuzda tutmak** — **Caddy ve Traefik barındırma** mevcut proxy'nizde kalır; ZeroStack yalnızca verdiğiniz alan adlarını yönlendirir, başka yolları asla değiştirmez ve panelde gerçek DNS/TLS durumunu gösterir.

**Kimler için:** Caddy veya Traefik çalışan bir Linux sunucusunda statik HTML siteleri yöneten ajanslar, serbest çalışanlar, küçük ekipler ve kendi sunucusunu yönetenler. Dinamik uygulamalar, sunucu taraflı kod, veritabanları, e-posta barındırma, müşteri hesapları veya bayi (reseller) hizmetleri için **değildir**.

## Panele bir bakış

<table>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/login-tr.webp" alt="ZeroStack logosu, kullanıcı adı ve parola alanları ile dil seçiciyi gösteren ZeroStack giriş ekranı" width="440"><br><sub>Giriş</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/site-summary-tr.webp" alt="acme.example.com için site özeti: site önizlemesi, yayında alan adı ve SSL, Cloudflare, abonelik, formlar ve e-posta, bekletme sayfası, dosyalar, yönlendirmeler, sürümler ve performans" width="440"><br><sub>Site özeti</sub></td>
  </tr>
  <tr>
    <td align="center" width="50%"><img src="assets/screenshots/file-manager-tr.webp" alt="acme.example.com için css, images ve js klasörleri ile about.html ve index.html dosyalarını listeleyen dosya yöneticisi" width="440"><br><sub>Dosya yöneticisi</sub></td>
    <td align="center" width="50%"><img src="assets/screenshots/forms-turnstile-tr.webp" alt="acme.example.com için Turnstile koruması sayfası yeni bir Cloudflare widget’ını ve alan adını şimdi–sonra olarak önizliyor" width="440"><br><sub>Formlar ve Turnstile</sub></td>
  </tr>
</table>

## Site oluşturma ve yayınlama

Siteye bir ad verin, alan adını girin, ZIP arşivini ekleyin ve yayınlayın. ZeroStack arşivi doğrular, yeni bir sürüm olarak yayınlar ve statik origin üzerinden sunar.

## Nasıl çalışır?

```text
Internet ── Caddy / Traefik ──┬── panel.example.com ── zerostack control ── SQLite, backups, mail
                              └── any-site.example ─── zerostack origin  ── read-only site files
```

**control** süreci yönetim panelini çalıştırır ve bir yayın manifesti yazar. **origin** süreci yalnızca bu manifesti ve site dosyalarını okur; `GET`/`HEAD` isteklerini yanıtlar. Site trafiği veritabanına veya panele hiç dokunmaz.

## Nasıl karşılaştırılır?

ZeroStack bilinçli olarak dar bir kapsama sahiptir. cPanel ve Plesk geniş özellik ve ekosisteme sahip olgun, genel amaçlı barındırma panelleridir; geleneksel paylaşımlı barındırma ise sağlayıcının yönettiği bir yığın sunar. Tablo her seçeneğin tipik modelini karşılaştırır — kesin özellikler sürüme, plana ve yapılandırmaya bağlıdır.

| | ZeroStack | cPanel | Plesk | Geleneksel paylaşımlı barındırma |
|---|---|---|---|---|
| En uygun olduğu yer | Kendi Linux sunucunuzda çok sayıda statik HTML/CSS/JS sitesi | PHP, veritabanı, posta ve DNS gerektiren dinamik siteler | Geniş barındırma araç setiyle dinamik siteler ve WordPress | Sağlayıcının yönettiği hesapta elle iş gerektirmeyen barındırma |
| Nerede çalışır | Sizin sunucunuz; ayrı kontrol ve salt okunur statik origin süreçleri | Sizin sunucunuz veya bir barındırma sağlayıcısı | Sizin sunucunuz, VPS veya sağlayıcı | Sağlayıcı altyapısı |
| Çalışma zamanı ayak izi | Tek Go kontrol ikilisi, tek Go origin, SQLite; PHP/Node çalışma zamanı veya veritabanı sunucusu yok | Web sunucusu, PHP, MySQL/MariaDB, posta, FTP ve ilgili servisler | Web sunucusu, PHP, veritabanları, posta, DNS ve uzantılar | Sağlayıcının yönettiği yığın, genellikle PHP/MySQL |
| Statik HTML barındırma | Brotli/Gzip, ETag/304, Range ve önbellek başlıklarıyla yerleşik statik origin | Web sunucusu kurulumuna, uzantılara veya CDN'e bağlı | Web sunucusu kurulumuna, uzantılara veya CDN'e bağlı | Plana ve sağlayıcıya göre değişir |
| Caddy ve Traefik barındırma | Hâlihazırda çalıştırdığınız Caddy Admin API'sini veya Traefik dosya sağlayıcısını kullanır | Genellikle kendi web sunucusunu yönetir | Genellikle kendi web sunucusunu yönetir | Sağlayıcı yönetir |
| Yönetim modeli | Tek yönetici; müşteri, faturalama veya bayi yok | Çok kullanıcı, bayi hesapları ve faturalama entegrasyonları | Çok kullanıcı, bayi hesapları ve faturalama entegrasyonları | Plan başına tek müşteri hesabı; sağlayıcı portalı |
| Kaynak ve lisans | AGPL-3.0 altında açık kaynak | Ticari/sahipli, sürüme göre değişir | Ticari/sahipli, sürüme göre değişir | Sağlayıcıya ait hizmet |

## v0.1 kapsamında neler var?

İlk kararlı sürüm `v0.1.0` olacak; kapsamı şunları içerir:

- **ZIP, URL veya Git'ten yayınlama** — elle veya her push'ta; doğrulanan arşivler (Zip Slip, zip bombaları, güvenli olmayan dosyalar), aşamalı atomik yayınlar, tarayıcıda dosya yöneticisi ve kod düzenleyici.
- **Hızlı statik HTML barındırma** — önceden sıkıştırılmış Brotli ve Gzip, güçlü ETag'ler, `304` yanıtları, Range desteği, güvenli önbellek başlıkları ve parmak izli varlıklar için değişmez önbellek; panel kapalıyken origin sunmaya devam eder.
- **Caddy ve Traefik barındırma entegrasyonu** — alan adlarını Caddy Admin API'si veya Traefik dosya sağlayıcısıyla, diğer uygulamaların yollarına dokunmadan yönlendirir; DNS/TLS durumu panelde gösterilir.
- **E-posta gönderen iletişim formları** — bir satır betik ve bir öznitelik ekleyin ya da panel sitedeki bozuk formları bulup bağlasın. Mesajlar sizin SMTP veya Resend hesabınızla site sahibine gider; iletilemeyen saklanır ve yeniden gönderilir. İmzalı tek kullanımlık jeton, tuzak alan, ziyaretçi ve site başına sınırlar, sessizce silmek yerine karantina ve isteğe bağlı Cloudflare Turnstile.
- **Eski siteler için** — `/about.asp` → `/about.html` gibi site başına 301/308 kuralları, Windows sunucularında olduğu gibi yalnızca büyük/küçük harfi farklı bağlantılar ve windows-125x, ISO-8859-x, Shift_JIS, GBK gibi kodlamalardaki sayfalarda doğru harfler.
- **Önce genel bakış** — siteler ve abonelikler, 24 saatlik, 7 ve 30 günlük istek ve veri, sunucunun yükü, sırada bitecekler ve bakılması gerekenler. Yalnızca toplamlar sayılır; ziyaretçinin adresi ya da açtığı sayfalar kaydedilmez.
- **Askıya alma, yayına alma ve bakım** — kendi sayfanızla gerçek `503 Service Unavailable`: sade, logonuzla ya da iletişim bilgilerinizle. Bakım, seçtiğiniz saatte panel kapalıyken bile kendiliğinden biter; dosyalar korunur.
- **Barındırma yenileme takibi** — bitiş tarihleri, tek tıkla "1 yıl uzat", SMTP ve/veya Resend üzerinden size ve isterseniz site sahibine giden, yedekli 30/7/1 günlük hatırlatmalar; siteler otomatik olarak asla askıya alınmaz.
- **S3 uyumlu yedek deposuna yedekler** — Cloudflare R2, MinIO veya AWS S3; artımlı site başına arşivler, geri yükleme noktaları, site başına geri yükleme ve felaket kurtarma komutu.
- **İki sekme, kaybolan düzenleme yok** — Çok alanlı kayıtlar sürümlüdür: başka bir sekme veya pencere aynı ayarları ya da
  listeyi değiştirdiyse panel neyin değiştiğini gösterir ve yazdıklarınızı korur; *Güncelini al* ya da *Değişikliklerimi
  koru* seçeneklerini sunar. Düzenleyicideki taslak, oturum başka yerde sona erse de korunur.
- **Önizleme** — DNS'i sunucuya yönlenmeden siteye imzalı bir bağlantıyla bakın; varsayılan önizleme adı panelin DNS zone'unun bir seviye altında olur, böylece joker sertifikalar kapsar.
- **Daha hızlı sayfalar** — kırık bağlantıları ve ağır dosyaları bulur, planı gösterdikten sonra görselleri WebP'ye çevirir, HTML, CSS ve JavaScript'in daha küçük halini sunar, yük testi yapar.
- **Cloudflare (isteğe bağlı)** — önce/sonra görünümlü DNS kayıtları, origin sertifikaları, önbellek ve koruma.
- **Panelden güncelleme** — imzalı sürümler ve değişiklikleri panelde; çalışmayan sürüm kendiliğinden geri alınır.
- **Disk dolduğunda** — Yüklemeler, düzenlemeler ve yayınlar genel bir hata yerine boş yer açmayı söyleyen tek ve açık bir
  mesajla durur; yarım kalan geçici dosyalar silinir. Oturum açma, askıdaki bir siteyi silme ve arka plan temizliği, yer
  açabilmeniz için ayrılmış küçük bir alanla çalışmaya devam eder.
- **Temiz kaldırma** — `zerostack admin remove-routes`, mevcut bir Traefik veya Caddy'den yalnızca ZeroStack'e ait yolları ve
  sertifikaları listeler ve kaldırır (önce control'ü durdurun); kaldırma rehberi kendi sunucusunda, Traefik ve Caddy
  kurulumlarını ve değiştirilmiş Traefik dizini sahipliğinin nasıl geri alınacağını anlatır.
- **Çok dilli** — önce panel, e-postalar ve herkese açık sayfalar için İngilizce ve Türkçe.
- **Küçük güvenlik yüzeyi** — tek yönetici, Argon2id parola karması, CSRF ve host kontrolleri, panelin barındırılan sitelerden yalıtılması, salt okunur ve root olmayan origin, şifreli sırlar.
- **Klavye ve ekran okuyucular** — Her sayfa ve yan panel yalnızca klavyeyle kullanılabilir: görünür odak, bir panel
  kapandığında odağın onu açan öğeye dönmesi, etiketli kontroller ve bölümler, yan menü trafiği ile sunucu grafikleri için
  ekran okuyucu özetleri, her temada açık/koyu, yüksek karşıtlık ve renk körlüğü güvenli modda WCAG AA karşıtlığı, sistemin
  hareketi azaltma tercihi, %200 yakınlaştırma ve dokunmatik ekranlarda 44 px dokunma hedefleri.

## Yol haritası

| Aşama | Kapsam | Durum |
|---|---|---|
| P0 | Temel: ikili, web uygulaması iskeleti, CI | ✅ Tamamlandı |
| P1 | Statik origin sunucusu | ✅ Tamamlandı |
| P2 | Kontrol düzlemi çekirdeği ve güvenlik | ✅ Tamamlandı |
| P3 | Site yaşam döngüsü (ZIP yayını, dosyalar, yönlendirmeler, askıya alma, bitiş) | ✅ Tamamlandı |
| P4 | Caddy ve Traefik sağlayıcıları | ✅ Tamamlandı |
| P5 | Yönetim paneli arayüzü | ✅ Tamamlandı |
| P6 | E-posta ve yenileme hatırlatmaları | 🚧 Devam ediyor |
| P7 | Yedekleme ve geri yükleme | 🚧 Devam ediyor |
| P8 | Performans analizi ve iyileştirme | 🚧 Devam ediyor |
| P9 | Derleme hattı ve panel içi güncellemeler | 🚧 Devam ediyor |
| P10 | Sıkılaştırma, dokümantasyon ve `v0.1.0` sürümü | ⬜ Planlandı |
| P11 | Cloudflare entegrasyonu | 🚧 Devam ediyor |
| P12 | E-postayla iletişim formları, site sahibine bildirim | 🚧 Devam ediyor |
| P13 | Eski siteleri taşımaya yardım, bütün sitelerin durumu, dashboard | 🚧 Devam ediyor |

## Kurulum

Kurucu varsayılan olarak yalnızca en son kararlı sürümü alır; ilk kararlı sürüm `v0.1.0` olacak. O zamana kadar sürüm adayını sürüm numarasını vererek kurun:

Docker kurulu bir Linux sunucusunda:

```sh
curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
  | sudo bash -s -- --version 0.1.0-rc.3
```

Kurucu compose dosyalarını ve imajı seçilen GitHub sürümünden indirir, her dosyayı o sürümün `SHA256SUMS` dosyasıyla doğrular ve imajı `IMAGE_DIGEST` içindeki digest ile çeker. İsteğe bağlı bağımsız kontrol: ikili için `gh attestation verify zerostack_linux_amd64 --repo badursun/zerostack-hosting-panel`, imaj için `docker buildx imagetools inspect ghcr.io/badursun/zerostack@sha256:<digest> --format '{{ json .Provenance.SLSA }}'`.

Sunucuda Docker içinde Traefik veya Caddy çalışıyorsa kurulum betiği onu tanır, ayarını değiştirmeden ve yeniden başlatmadan ZeroStack'i yanına kurar; diğer web sunucularını yalnızca bildirir. `--check` ne bulduğunu ve ne yapacağını gösterir, hiçbir şeyi değiştirmez. Onsuz da önce bunu gösterir, sonra sorar. Ayrıntılar ve elle kurulum (İngilizce): [kendi sunucusunda](deploy/compose/standalone/README.md) · mevcut bir [Caddy](deploy/compose/caddy/README.md) veya [Traefik](deploy/compose/traefik/README.md) arkasında · [Docker olmadan](deploy/systemd/README.md).

Güncelleme, yedekler, kaybedilen sunucu, unutulan parola: [ZeroStack'i işletmek](deploy/OPERATIONS.md). Bütün ayarlar: [CONFIGURATION.md](deploy/CONFIGURATION.md).

## SSS

### ZeroStack üretim için hazır mı?

Hayır — ZeroStack henüz üretim kullanımına hazır değildir. `v0.1.0` öncesi sürüm adayı aşamasındadır: sürüm adayı yayımlandı ve gerçek bir sunucuda deneniyor; ancak kararlı `v0.1.0` sürümü henüz yayımlanmadı. Ekran görüntüleri ve özellik listesi mevcut derlemeyi ve v0.1 kapsamını anlatır. Gelişmeleri takip etmek için depoyu yıldızlayın veya izleyin. Bu sürümde yalnız güvendiğiniz kişilerin hazırladığı site içeriğini ve Git depolarını yayımlayın; güvenilmeyen içeriğe karşı ek sınırlar sonraki sürümlere gelecek.

### Statik sitede iletişim formu çalışır mı?

ZeroStack'in form iletimi tam bunun için. Sayfa düz HTML kalır, form sizin sunucunuza gönderilir, sunucu mesajı kontrol edip site sahibine e-postayla iletir. Sitenin içinde hiçbir şey çalışmaz, mesajları dışarıdan bir form servisi görmez.

### ZeroStack bir cPanel alternatifi mi?

Statik web siteleri için evet — statik web siteleri için odaklı bir **cPanel alternatifidir**. PHP, MySQL, posta kutuları, DNS barındırma, bayi hesapları veya faturalama gerekiyorsa cPanel, Plesk veya geleneksel bir barındırma paneli kullanın; bu özellikler bilinçli olarak kapsam dışındadır.

### ZeroStack PHP, veritabanları veya Node.js destekliyor mu?

Hayır. Statik HTML barındırma için geliştirilmiştir: düz HTML, CSS ve JavaScript dosyaları. PHP/ASP/CGI çalıştırma, site veritabanı sunucusu, üretimde Node çalışma zamanı ve FTP/SFTP yoktur.

### Caddy ve Traefik barındırma nasıl çalışır?

ZeroStack alan adlarınızı yönlendirmek için hâlihazırda çalıştırdığınız ters proxy'yi — Caddy Admin API'sini veya Traefik dosya sağlayıcısını — kullanır. Proxy'nizin yerini almaz veya ilgisiz yolları değiştirmez. Otomatik HTTPS Caddy veya Traefik'te kalır; ZeroStack gerçek DNS/TLS durumunu okuyup panelde gösterir.

### ZeroStack açık kaynak mı ve kendi sunucumda mı çalışır?

Evet. ZeroStack AGPL-3.0 altında açık kaynaklıdır ve kendi Linux sunucunuzda Docker veya ikili dosya ile çalışır. Kontrol servisi ve statik origin ayrı Go süreçleridir; durum bir SQLite dosyasında ve bir içerik dizininde tutulur, satıcıya bağlı bir hizmet yoktur.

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
