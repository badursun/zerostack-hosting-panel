# Sorun giderme

Ne görürsünüz, neden olur, ne yaparsınız. Tırnak içindeki panel metinleri Türkçe paneldendir; İngilizce olanlar
[İngilizce sayfada](TROUBLESHOOTING.md). Komutları `compose.yml` ve `.env` dosyalarının bulunduğu klasörde çalıştırın
(`deploy/install.sh` ile kurulduysa `/opt/zerostack`). Komutlar Docker Compose içindir; Docker olmadan kurulum için
[systemd](systemd/README.md) sayfasına bakın. ZeroStack'i işletmekle ilgili diğer her şey: [OPERATIONS.md](OPERATIONS.md)
(ikisi de İngilizce).

| Ne görüyorsunuz? | |
|---|---|
| Ayarlar > Güncelleme, imajın hâlâ eski sürümde olduğunu söylüyor | [Çözüm](#image-still-old) |
| v0.2.0'dan güncellemeden sonra "neler yeni" açılmıyor | [Çözüm](#whats-new-missing) |
| "Güncelleme tamamlanmadı." yazıyor ve eski sürüm çalışıyor | [Çözüm](#update-rolled-back) |
| Ayarlar > Güncelleme, güncelleme düğmesi yerine bir komut gösteriyor | [Çözüm](#update-shows-command) |
| Girişte "Çok fazla deneme." yazıyor | [Çözüm](#too-many-attempts) |
| Kayıtlı parolalar ve anahtarlar "okunamıyor" | [Çözüm](#saved-with-another-key) |
| "Bu alan adının henüz SSL sertifikası yok." | [Çözüm](#no-certificate) |
| Sunucudaki `curl`, Cloudflare'in doğrulama sayfasını alıyor | [Çözüm](#cloudflare-challenge) |
| "431 Request Header Fields Too Large" | [Çözüm](#error-431) |
| Panel açılmıyor, siteler açılıyor | [Çözüm](#panel-down) |

<a id="image-still-old"></a>
## İmaj hâlâ eski sürümde

**Belirti.** Panelden güncellemeden sonra Ayarlar > Güncelleme şunu gösterir: "İmajdaki program hâlâ v0.2.0; panel,
panelden yapılan güncellemeyle v0.2.1 sürümünü çalıştırıyor. Geri dönme gibi yönetici komutları da güncel sürümü
kullansın diye imajı da güncelleyin."

**Neden.** Panelden güncelleme böyle çalışır: yeni sürüm veri klasöründe `releases/` altına kurulur, `.env` içindeki
`ZEROSTACK_IMAGE` ise ilk kurduğunuz imajı göstermeye devam eder. Siteler bundan etkilenmez. İmajı da güncelleyene kadar
bu mesaj panelden yapılan her güncellemeden sonra yeniden çıkar.

**Çözüm.** `TAG` değerine panelin şu an çalıştırdığı sürümü yazın (Ayarlar > Güncelleme > Sürüm), sonra:

```sh
TAG=vX.Y.Z
digest=$(curl -fsSL --proto '=https' --proto-redir '=https' "https://github.com/badursun/zerostack-hosting-panel/releases/download/$TAG/IMAGE_DIGEST")
case "$digest" in sha256:*) ;; *) echo "invalid IMAGE_DIGEST" >&2; exit 1 ;; esac
hex=${digest#sha256:}
case "$hex" in ""|*[!0-9a-f]*) echo "invalid IMAGE_DIGEST" >&2; exit 1 ;; esac
[ "${#hex}" -eq 64 ] || { echo "invalid IMAGE_DIGEST" >&2; exit 1; }
cp .env .env.bak
sed -i "s|^ZEROSTACK_IMAGE=.*|ZEROSTACK_IMAGE=ghcr.io/badursun/zerostack@$digest|" .env
docker compose pull control origin
docker compose up -d control origin
```

Son komut iki konteyneri de yeniden oluşturur; panel ve siteler kısa bir an kapanır.

<a id="whats-new-missing"></a>
## v0.2.0'dan güncellemeden sonra "neler yeni" açılmıyor

**Belirti.** v0.2.0'dan güncelleme bitti, ama yeni sürümün "neler yeni" listesi açılmıyor.

**Neden.** Tarayıcıda hâlâ v0.2.0'ın paneli açıktır ve o, yeni paneli kendiliğinden yüklemez. Sonraki sürümler yükler.

**Çözüm.** Sayfayı bir kez yenileyin.

<a id="update-rolled-back"></a>
## Güncelleme tamamlanmadı

**Belirti.** "Güncelleme tamamlanmadı." ve "Önceki v0.2.0 sürümü yeniden çalışıyor; siteler yayında kaldı." Daha sonra
Ayarlar > Güncelleme şunu söyler: "v0.2.1 sürümü daha önce başlamadı ve yeniden önerilmiyor. Daha yeni bir sürümü
bekleyin."

**Neden.** Yeni sürüm, yeniden başladıktan sonraki en fazla iki dakikalık denemeyi geçemedi. ZeroStack eski sürüme ve
veritabanının güncellemeden önceki hâline döndü. Deneme sırasında panelde yapılan değişiklikler kaybolur.

**Çözüm.** Onarmanız gereken bir şey yok. Neden başarısız olduğu günlükte yazar; bir sonraki sürüm her zamanki gibi
önerilir.

```sh
docker compose logs --tail 100 control
```

<a id="update-shows-command"></a>
## Ayarlar > Güncelleme, güncelleme düğmesi yerine bir komut gösteriyor

**Belirti.** "Bu kurulum sabitlenmiş imaj digest’ini değiştirip konteynerleri yeniden oluşturarak güncellenir. Sunucuda
bunu çalıştırın:"

**Neden.** `.env` dosyasında `ZEROSTACK_UPDATE_MODE=image` ayarlı: panel yeni sürümleri yalnızca haber verir.

**Çözüm.** Orada gösterilen komutu çalıştırın. Bunun yerine panelden güncellemek için `.env` dosyasında
`ZEROSTACK_UPDATE_MODE=in-app` yazın, sonra:

```sh
docker compose up -d control
```

<a id="too-many-attempts"></a>
## Girişte çok fazla deneme

**Belirti.** "Çok fazla deneme. 60 saniye sonra tekrar deneyin."

**Neden.** Sizin adresinizden beş ya da aynı adres aralığından yirmi yanlış parola geldi. Bekleme süresi bir saate kadar
uzar. Panelin adresi Cloudflare proxy'si gibi bir CDN'den geçiyorsa bütün ziyaretçileri tek adres sayılabilir.

**Çözüm.** Bekleyin ya da yeni bir parola belirleyin. Yeni parola bütün beklemeleri bitirir ve herkesin oturumunu kapatır:

```sh
docker compose exec control zerostack admin reset-password
```

CDN arkasındaysanız onun adres aralıklarını da `ZEROSTACK_TRUSTED_PROXIES` ayarına ekleyin; ayrıntılar (İngilizce):
[Forgotten password](OPERATIONS.md#forgotten-password).

<a id="saved-with-another-key"></a>
## Kayıtlı parolalar ve anahtarlar okunamıyor

**Belirti.** Genel bakışta: "Kayıtlı 3 parola ya da anahtar başka bir anahtarla kaydedilmiş ve okunamıyor. Yeniden
girin."

**Neden.** `.env` dosyasındaki `ZEROSTACK_SECRET_KEY`, bunlar kaydedilirken kullanılan anahtar değil.

**Çözüm.** Eski anahtar duruyorsa onu `.env` dosyasına geri yazın ve çalıştırın:

```sh
docker compose up -d
```

Bu arada diğer anahtarla girdiklerinizi yeniden girmeniz gerekir. Eski anahtar kaybolduysa okunamayanları yeniden girin; hangileri olduğunu Ayarlar > Güvenlik listeler. Anahtarı hiçbir şey
kaybetmeden değiştirmek için [`admin rotate-key`](OPERATIONS.md#changing-the-secret-key) kullanın.

<a id="no-certificate"></a>
## Bir alan adının SSL sertifikası yok

**Belirti.** Sitenin "Alan adları ve SSL" bölümünde: "Bu alan adının henüz SSL sertifikası yok. DNS buraya yönlendikten
sonraki birkaç dakika için normaldir."

**Neden.** Çoğu zaman alan adının DNS kaydı henüz bu sunucuyu göstermiyordur ya da daha yeni göstermeye başlamıştır.

**Çözüm.** Alan adının DNS kaydını panelin gösterdiğiyle karşılaştırın, birkaç dakika bekleyip "Şimdi kontrol et"
deyin. Düzelmezse sorunun nedeni günlükte yazar:

```sh
docker compose logs --tail 100 control
```

<a id="cloudflare-challenge"></a>
## Sunucudaki `curl`, Cloudflare'in doğrulama sayfasını alıyor

**Belirti.** Site tarayıcıda açılıyor, ama sunucunun kendisinde `curl https://www.example.com/` "Just a moment..."
başlıklı bir sayfa alıyor.

**Neden.** Alan adı Cloudflare proxy'sinden geçer ve oradaki bot koruması sunucudan gelen istekten tarayıcı doğrulaması
ister. Yanıt ZeroStack'ten değil, Cloudflare'den gelir.

**Çözüm.** Doğrudan bu makinedeki web sunucusuna sorun. `-k`, yalnızca Cloudflare'in güvendiği origin sertifikasını
kabul eder:

```sh
curl -kI --resolve www.example.com:443:127.0.0.1 https://www.example.com/
```

<a id="error-431"></a>
## 431 Request Header Fields Too Large

**Belirti.** Panel "431 Request Header Fields Too Large" yanıtını veriyor.

**Neden.** Tarayıcı çok fazla çerez gönderiyor. Önizlenen bir site, panelin ve önizleme adresinin ortak alan adının
tamamı için çerez yazabilir.

**Çözüm.** Tarayıcının site ayarlarından o alan adının çerezlerini silin ve sayfayı yenileyin. Bir daha olmasın diye
`.env` dosyasında `ZEROSTACK_PREVIEW_HOST` ayarına başka bir kayıtlı alan adının altında, DNS kaydı ve sertifikası olan
bir ad yazın, sonra:

```sh
docker compose up -d
```

<a id="panel-down"></a>
## Panel açılmıyor, siteler açılıyor

**Belirti.** Panelin adresi yanıt vermiyor, ama siteler yayında.

**Neden.** Siteleri `origin` sunar; ne panele ne de veritabanına ihtiyacı vardır. Yalnızca `control` durmuştur.

**Çözüm.**

```sh
docker compose ps                         # ikisi de "healthy" olmalı
docker compose logs --tail 100 control
docker compose restart control
```

Bir güncellemeden sonra başlamıyorsa [önceki sürüme dönün](OPERATIONS.md#updates) (İngilizce).
