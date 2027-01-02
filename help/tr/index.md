# Ne yapmak istiyorsunuz?

Yapmak istediğinizi bulun ve bağlantısını açın. Her iş, panelde gördüğünüz adlarla adım adım anlatılır.

## İlk adımlar

- [ZeroStack'i bir sunucuya kur](getting-started.md#install)
- [Yöneticiyi oluştur](getting-started.md#administrator)
- [Kurulum adımlarını yeniden aç](getting-started.md#first-steps)
- [Kurulu bir Caddy ya da Traefik'in yanında kullan](getting-started.md#existing-web-server)
- [Hangi sitelerle ilgilenmek gerektiğini gör](overview.md#health)
- [Sitelerime ne kadar istek geldiğini gör](overview.md#traffic)

## Bir siteyi yayına al

- [ZIP dosyasından site oluştur](sites.md#create-zip)
- [İnternetteki bir ZIP dosyasından site oluştur](sites.md#create-url)
- [Git deposundan site oluştur](git.md#create-from-git)
- [Başka bir yerde yayında olan siteyi taşı](move.md#move-site)
- [Taşınan sitenin eski adreslerini çalışır tut](move.md#old-addresses)
- [Birçok siteyi bir arada içe aktar](sites.md#import-many)

## Bir siteyi değiştir

- [Bir sayfadaki metni değiştir](content.md#edit)
- [Dosya yükle, yeniden adlandır ya da sil](content.md#files)
- [Sitenin tamamını değiştir](content.md#replace)
- [Alan adı buraya yönlenmeden siteye bak](content.md#preview)
- [Eski bir adresi yeni sayfaya yönlendir](content.md#redirects)
- [Neyin değişeceğini site ajanına söyle](agent.md#change-a-site)

## Önceki bir duruma dön

- [Önceki bir sürüme dön](content.md#roll-back)
- [Bir siteyi yedekten geri yükle](backups.md#restore-site)
- [Silinmiş bir siteyi geri yükle](backups.md#restore-deleted)
- [Her şeyi yeni bir sunucuya geri yükle](backups.md#new-server)

## Alan adları, www ve SSL

- [Alan adını bu sunucuya yönlendir](domains.md#point-domain)
- [www adresini de çalıştır](domains.md#www)
- [Alt alan adı ya da ikinci bir alan adı ekle](domains.md#add-address)
- [Siteyi başka bir alan adına taşı](domains.md#change-domain)
- [SSL sertifikasını al](domains.md#certificate)

## Cloudflare

- [Cloudflare hesabını bağla](cloudflare.md#connect)
- [DNS kayıtlarını panelden düzelt](cloudflare.md#fix-dns)
- [Değişiklikten sonra önbelleği temizle](cloudflare.md#clear-cache)
- [Atak altındaki bir siteyi koru](cloudflare.md#under-attack)
- [Bot korumasını aç ya da kapat](cloudflare.md#bots)
- [Sunucu sertifikası oluştur](cloudflare.md#server-certificate)

## Formlar ve e-posta

- [İletişim formunun mesajlarını e-postayla al](forms.md#receive)
- [Bir sayfaya iletişim formu ekle](forms.md#add-form)
- [Ulaşmayan bir mesajı bul](forms.md#messages)
- [Spam'i Turnstile ile durdur](forms.md#turnstile)
- [Resend ile e-posta gönder](mail.md#resend)
- [Kendi posta sunucumla e-posta gönder (SMTP)](mail.md#smtp)
- [Hangi e-postaların gönderildiğini gör](mail.md#log)

## Müşteriler ve tarihler

- [Bir siteyi 1 yıl uzat](sites.md#extend)
- [Bir sitenin süresi dolmadan hatırlatma al](mail.md#reminders)
- [Sürenin biteceğini site sahibine bildir](sites.md#owner-notice)
- [Bir siteyi askıya al, sonra yayına al](sites.md#suspend)
- [Bir siteyi bakıma al](sites.md#maintenance)
- [Bu sırada görünen sayfayı değiştir](settings.md#holding-page)
- [Bir siteyi sil](sites.md#delete)

## Bir siteyi hızlandır

- [Siteyi yavaşlatan ya da bozan şeyleri bul](performance.md#analyze)
- [İndirilen dosyaları küçült](performance.md#optimize)
- [Görselleri WebP yap](performance.md#webp)
- [Kodu küçült](performance.md#minify)
- [Sunucunun ne kadar yük kaldırdığını dene](performance.md#load-test)

## Yedekler ve güncellemeler

- [Her gün Cloudflare R2'ye ya da başka bir S3 deposuna yedekle](backups.md#connect-storage)
- [Şimdi yedekle](backups.md#back-up-now)
- [Gizli anahtarı güvenli bir yere kopyala](backups.md#secret-key)
- [Gizli anahtarı değiştir](backups.md#change-key)
- [Yeni sürümü kur](updates.md#update)
- [Güncellemenin neden tamamlanmadığını öğren](updates.md#failed)

## Güvenlik

- [İki aşamalı girişi aç](security.md#two-factor)
- [Parolayı değiştir](security.md#password)
- [Diğer tarayıcılardaki oturumları kapat](security.md#sessions)
- [Kimin neyi değiştirdiğini gör](security.md#audit-log)
- [Parola ya da telefon kaybolunca yeniden giriş yap](security.md#forgotten-password)

## Git ve yapay zekâ

- [GitHub ya da GitLab hesabını bağla](git.md#connect-account)
- [Her push'ta yayınla](git.md#publish-on-push)
- [Yapay zekâ sağlayıcısı ekle (Anthropic, OpenAI, OpenCode Go)](agent.md#provider)
- [Ajanın harcamasını sınırla](agent.md#limits)
- [Claude Code, Claude Desktop ya da Cursor bağla](mcp.md#connect-client)
- [Yapay zekâ istemcisinin değişikliklerini yayından önce onayla](mcp.md#confirm)

## Panelin kendisi

- [Panelin ya da genel sayfaların dilini değiştir](settings.md#language)
- [Renkleri, kontrastı ya da koyu modu değiştir](settings.md#appearance)
- [İletişim bilgilerimi müşterilere göster](settings.md#contact-details)
- [Sunucunun adreslerine ve sınırlarına bak](settings.md#server)

## Bir sorun var

- [Sorunu panelde yazan metinden bul](troubleshooting.md)
- [Bir sözcüğün anlamına bak](glossary.md)

## Bütün bölümler

- [Başlangıç](getting-started.md): ZeroStack'i kurun, yöneticiyi oluşturun, ilk adımları tamamlayın.
- [Genel bakış ve menüler](overview.md): İlk sayfanın, yan menünün ve site listesinin size ne söylediği.
- [Siteler](sites.md): Site oluşturma, içe aktarma, askıya alma ve silme; tarihler ve site sahibi bildirimleri.
- [Siteyi buraya taşıma](move.md): Başka bir yerde yayında olan siteyi, dinamik olsa bile, statik dosyalar olarak getirin; eski adresleri çalışmaya devam etsin.
- [Dosyalar, önizleme ve sürümler](content.md): Sitenin içeriğini değiştirin, önce önizleyin, hata olursa önceki sürüme dönün.
- [Alan adları, DNS ve SSL](domains.md): Sitenin adresleri, www, gereken DNS kayıtları ve SSL sertifikaları.
- [Cloudflare](cloudflare.md): Hesabınızı bağlayın; DNS'i düzeltin, önbelleği temizleyin, siteyi koruyun.
- [Performans](performance.md): Siteyi analiz edin, küçültün ve sunucuyu deneyin.
- [Formlar](forms.md): Sitedeki iletişim formunun mesajlarını e-postayla alın.
- [E-posta](mail.md): E-postaları gönderen servisler, hatırlatmalar ve e-posta günlüğü.
- [Yedekler ve gizli anahtar](backups.md): Sunucu dışında günlük kopyalar, geri yükleme ve bunun için gereken anahtar.
- [Güncellemeler](updates.md): Yeni sürümler, neyin değiştiği ve güncelleme tamamlanmazsa ne olduğu.
- [Giriş ve güvenlik](security.md): Parola, iki aşamalı giriş, oturumlar ve denetim kaydı.
- [Git'ten yayınlama](git.md): GitHub ya da GitLab'ı bağlayın; bir dalı, isterseniz her push'ta yayınlayın.
- [Site ajanı](agent.md): Siteyi sade bir dille değiştirin; sağlayıcılar, modeller, sınırlar ve maliyet.
- [Yapay zekâ istemcileri (MCP)](mcp.md): Claude Code, Cursor ya da başka bir istemci, sizin koyduğunuz sınırlar içinde sitelerinizde çalışsın.
- [Panel ayarları](settings.md): Görünüm, diller, iletişim bilgileri, bekletme sayfası ve sunucu bilgileri.
- [Sorun giderme](troubleshooting.md): Sorunu panelde yazan metinden bulun.
- [Sözlük](glossary.md): Paneldeki sözcüklerin bir iki cümlelik açıklamaları.
