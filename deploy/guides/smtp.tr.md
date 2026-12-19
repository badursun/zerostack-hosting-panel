# Bir SMTP sunucusu bağla

SMTP, panelin e-postalarını posta sağlayıcınızın ya da aktarıcınızın giden posta sunucusu üzerinden gönderir: yenileme
hatırlatmaları, site sahibi bildirimleri, form mesajları ve deneme mesajları.

## Önce ne lazım

- Posta sağlayıcınızın giden SMTP ayarları: sunucu adı, port, şifreleme ve sunucu giriş istiyorsa kullanıcı adı ile parola.
- Sunucunun izin verdiği bir gönderen adresi, örnek `ZeroStack <noreply@example.com>`. Alan adı sağlayıcınızda izinli ya da
  doğrulanmış olmalıdır; mesajların reddedilmemesi ya da spam sayılmaması için sağlayıcınızın SPF ve DKIM yönergelerine
  uyun.
- Panelde *Ayarlar > E-posta* sayfası.

Panel *Şifreleme* alanında üç seçenek sunar:

| Seçenek | Ne demek |
|---|---|
| *STARTTLS (genellikle 587)* | Porta bağlanır ve bağlantıyı TLS'e yükseltir. |
| *TLS (genellikle 465)* | Doğrudan TLS üzerinden bağlanır. |
| *Yok (yalnızca bu makinedeki sunucu)* | Şifresiz SMTP. Yalnızca aynı makinedeki bir sunucu için, örnek `localhost`, kullanılabilir. |

Sunucu sertifikası her zaman doğrulanır; doğrulamayı atlama seçeneği yoktur. Kullanıcı adı ve parola yalnızca şifreli
bağlantıda kabul edilir.

## Adımlar

1. Posta sağlayıcınızın giden SMTP yönergelerinden sunucu adını (örnek `smtp.example.com`), portu (STARTTLS için genellikle
   `587`, TLS için `465`), şifrelemeyi, giriş gerekiyorsa kullanıcı adı ve parolayı ve sağlayıcının izin verdiği bir
   gönderen adresini alın.
2. *Ayarlar > E-posta* sayfasını açın.
3. *Servisler* altında *Servis ekle* düğmesini seçin ve *SMTP* seçin.
4. *SMTP* sayfasındaki alanları doldurun:
   - *Sunucu*: yalnızca sunucu adı, örnek `smtp.example.com`. Yapıştırılan `https://` ön eki kaldırılır; yol yazmayın.
   - *Port*: sağlayıcının portu. Farklı bir değer girmediyseniz *Şifreleme* değiştikçe onun olağan portu seçilir.
   - *Şifreleme*: *STARTTLS (genellikle 587)*, *TLS (genellikle 465)* ya da *Yok (yalnızca bu makinedeki sunucu)*. Son
     seçenek yalnızca bu makinedeki bir sunucu için kabul edilir ve giriş alanlarını gizler.
   - *Kullanıcı adı* ve *Parola*: sunucu giriş istiyorsa ikisini de doldurun. Parola şifreli saklanır ve bir daha
     gösterilmez. *Yok* seçeneğinde bu alanlar gösterilmez ve parola gönderilmez.
   - *Gönderen*: adres ya da `Ad <adres>`, örnek `ZeroStack <noreply@example.com>`. Alan adı sağlayıcınızın izin verdiği
     bir alan adı olmalıdır.
5. *Kaydet* düğmesini seçin. Yeni servis gönderim sırasına katılır. Tek servis varsa satırında *İlk bu denenir*; ikinci
   servis varsa *Üstteki çalışmazsa bu kullanılır* yazar. Satır sunucu ve portu, gönderen adresini ve sıradaki yerini gösterir. *Kapat*
   servisi silmeden duraklatır, *Düzenle* ayarlarını ya da parolayı değiştirir, ok düğmesi sıradaki yerini değiştirir.
6. *Hatırlatmalar* altında *Alıcılar* alanına en az bir adres ekleyin (her adresten sonra Enter’a basın; birden fazlasını
   birlikte yapıştırabilirsiniz). Adres girilene kadar panel şöyle der: *Alıcı girene kadar hatırlatma gönderilmez.*

## Bağlandığını nasıl anlarsın

- SMTP satırı *Servisler* altında sunucu, port, gönderen ve sıradaki yeriyle görünür.
- SMTP satırında *Dene* düğmesini seçin. *SMTP denemesi* sayfası açılır. Alıcıyı *Alıcı* alanına yazın ve *Deneme e-postası
  gönder* düğmesini seçin. Deneme, gönderim sırası ne olursa olsun her zaman SMTP üzerinden gider.
- *Servis kabul etti*, SMTP sunucusunun mesajı teslim için kabul ettiğini gösterir. Panel şunu ekler: *Gelen kutunuza
  bakın; spam klasörünü de kontrol edin.* Son teslim yine sağlayıcınıza ve alıcıya bağlıdır; gelmezse spam klasörüne bakın.
- Deneme başarılı olmazsa durumun altında *Reddedildi*, *Şimdilik gönderilemedi* ya da *Belirsiz* ve nedeniyle sunucunun
  yanıtı görünür. Sonraki bölüme bakın.
- Deneme yalnızca bağlantıyı dener. Hatırlatmalar, bitiş tarihi olan siteler için alıcılar ve gönderim servisi ayarlıyken
  hatırlatma günlerinden biri geldiğinde gönderilir.

## Sık görülen hata ve çözümü

- *Sunucu adını kontrol edin.* — *Sunucu* bir sunucu adı olmalıdır, örnek `smtp.example.com`; yol ya da boşluk içeren bir
  adres yazmayın.
- *Portu kontrol edin.* — 1 ile 65535 arasında bir port girin; *STARTTLS (genellikle 587)* için genellikle `587`, *TLS
  (genellikle 465)* için `465`.
- *Şifreleme olmadan yalnızca bu makinedeki bir sunucu kullanılabilir.* — *Yok (yalnızca bu makinedeki sunucu)* yalnızca
  `localhost`, `127.0.0.1`, `::1` ya da `*.localhost` bir sunucu için kabul edilir. Başka makinedeki bir sunucu için
  STARTTLS ya da TLS seçin.
- *Parola yalnızca şifreli bağlantıda gönderilir.* / *SMTP kullanıcı adını girin.* / *SMTP parolasını girin.* — STARTTLS ya
  da TLS ile sunucu giriş istiyorsa kullanıcı adını ve parolayı girin; giriş istemeyen bir aktarıcı için ikisini de boş
  bırakın.
- *Göndereni adres ya da Ad <adres> biçiminde yazın.* — *Gönderen* alanını düzeltin. Bir adres ya da `Ad <adres>`
  kullanın, örnek `ZeroStack <noreply@example.com>` ya da `noreply@example.com`.
- *Reddedildi* — Sunucu girişi ya da mesajı reddetti. Olağan nedenler yanlış kullanıcı adı ya da parola, hesap parolası
  yerine uygulama parolası gerektirilmesi ya da sunucunun izin vermediği bir gönderen adresidir. Bilgileri ya da göndereni
  düzeltin (posta sağlayıcınızın yardımına bakın) ve yeniden *Dene* deyin.
- *Şimdilik gönderilemedi* — Geçici bir ret ya da bağlantı sorunu. Sunucu adının ve portun seçilen şifrelemeyle doğru
  olduğunu, STARTTLS seçtiyseniz sunucunun STARTTLS sunduğunu, sertifikasının geçerli ve güvenilir olduğunu ve makinenin
  o porta sunucuya ulaşabildiğini kontrol edin. Sonra yeniden *Dene* deyin. Panel, sıradaki hatırlatmalar için geçici
  hataları yeniden dener.
- *Belirsiz* — Mesaj gönderildikten sonra bağlantı koptu, yani sunucu mesajı almış olabilir. Sonucu belirsiz bir SMTP
  mesajı otomatik olarak yeniden gönderilmez; yeniden denemeden önce gelen kutusuna ve spam klasörüne bakın.
- *Çok fazla deneme yapıldı. N saniye sonra tekrar deneyin.* — Panel deneme e-postası gönderimini sınırlar. Gösterdiği
  saniye kadar bekleyip yeniden *Deneme e-postası gönder* deyin.
- Gelen kutusunda mesaj yok — Spam klasörüne ve varsa sağlayıcınızın gönderilenler ya da günlük görünümüne bakın. Gönderen
  alan adının izinli olduğundan ve sağlayıcınızın istediği SPF ile DKIM kayıtlarının bulunduğundan, SMTP sunucusunun
  yalnızca iç ya da deneme aktarıcısı olmadığından emin olun.

## Nasıl kaldırılır

1. *Ayarlar > E-posta* sayfasında *Servisler* altındaki SMTP satırını bulun ve *Kaldır* düğmesini seçin.
2. *SMTP servisini kaldır* penceresinde *Kaldır* ile onaylayın. Ayarları ve parolası panelden silinir. SMTP gönderim
   yapıyorsa diğer servis devralır; başka servis yoksa e-posta gönderilmez. Silmeden duraklatmak için bunun yerine
   *Kapat* düğmesini kullanın.
3. Posta sağlayıcınızda artık ihtiyacınız yoksa giden SMTP bilgilerini ya da uygulama parolasını silin. Yalnızca orada
   bilgileri silmek, panele geçerli bilgiler eklenene kadar gönderimi durdurur.
