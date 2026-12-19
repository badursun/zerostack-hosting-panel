# Resend'i bağla

Resend panelin e-postalarını kendi API'si üzerinden gönderir: yenileme hatırlatmaları, site sahibi bildirimleri, form
mesajları ve deneme mesajları. Mesajlar, Resend'de doğruladığınız bir alan adına ait adresten çıkar.

## Önce ne lazım

- Bir Resend hesabı ve DNS kayıtlarını düzenleyebileceğiniz, size ait bir alan adı ya da alt alan adı (örnek:
  `example.com`).
- Gönderim izinli bir API anahtarı. İsterseniz gönderdiğiniz alan adıyla sınırlayabilirsiniz.
- Doğrulanmış alan adına ait bir gönderen adresi, örnek: `ZeroStack <noreply@example.com>`. Doğrulanmış alan adındaki her
  adres çalışır; bir posta kutusu olması gerekmez, ama yanıt alabilecek bir adres seçmek en iyisidir.
- Panelde *Ayarlar > E-posta* sayfası.

## Adımlar

### 1. Alan adını Resend'de doğrulayın

1. Resend panosunda **Domains** sayfasını açın ve **Add Domain** düğmesini seçin.
2. Alan adınızı ya da alt alan adınızı, örnek `example.com`, yazın, bir bölge seçin ve ekleyin.
3. Alan adının **Records** sekmesini açın ve orada gösterilen her kaydı DNS sağlayıcınızda ekleyin. Adları, türleri ve
   değerleri Resend'in gösterdiği gibi birebir kopyalayın. Bir kayıt CNAME ise o kayıt için proxy'yi (Cloudflare'deki
   turuncu bulutu) açmayın.
4. Resend'in alan adını doğrulamasını bekleyin. Kayıtlar yerindeyken genellikle yaklaşık 15 dakika sürer, DNS yayılırken
   daha uzun sürebilir (en fazla 72 saat). 72 saat sonra hâlâ doğrulanmadıysa **Restart verification** düğmesini seçin.
5. `notifications.example.com` gibi bir alt alan adı doğruladıysanız gönderen adresi de o alt alan adında olmalıdır;
   `example.com` olamaz.

Resend gönderim için doğrulanmış bir alan adı ister. E-posta adresi ya da gönderen kimliği oluşturmanız gerekmez:
doğrulanmış alan adındaki herhangi bir adres gönderen alanında kullanılabilir. Başlamak için DMARC kaydı zorunlu değildir,
ama Resend teslim edilebilirlik için eklemenizi önerir.

### 2. Resend'de API anahtarını oluşturun

1. Resend panosunda **API keys** sayfasını açın ve **Create API Key** düğmesini seçin.
2. Anahtara bir ad verin, örnek `ZeroStack`. İzin olarak **Sending access** seçin. İsterseniz anahtarı doğruladığınız alan
   adıyla sınırlayabilirsiniz.
3. Anahtarı oluşturup hemen kopyalayın: anahtar yalnızca bir kez gösterilir.
4. Anahtarın adını, iznini ya da alan adını sonra **More options** → **Edit API key** ile değiştirebilirsiniz. Anahtarın
   değeri orada bir daha gösterilmez.

### 3. Resend'i panele ekleyin

1. *Ayarlar > E-posta* sayfasını açın.
2. *Servisler* altında *Servis ekle* düğmesini seçin ve *Resend* seçin.
3. Anahtarı *API anahtarı* alanına yapıştırın. Şifreli saklanır ve bir daha gösterilmez. İpucu şöyle der: *resend.com'da
   gönderim izinli bir API anahtarı oluşturun.*
4. *Gönderen* alanına doğrulanmış alan adınızdan bir adres yazın, örnek `ZeroStack <noreply@example.com>`. İpucu şöyle
   der: *Adresin alan adı Resend'de doğrulanmış olmalı.*
5. *Kaydet* düğmesini seçin. Yeni servis gönderim sırasına katılır. Tek servis varsa satırında *İlk bu denenir*; ikinci
   servis varsa *Üstteki çalışmazsa bu kullanılır* yazar. *Kapat* servisi silmeden duraklatır, *Düzenle* ayarlarını ya da
   anahtarını değiştirir, ok düğmesi sıradaki yerini değiştirir.
6. *Hatırlatmalar* altında *Alıcılar* alanına en az bir adres ekleyin (her adresten sonra Enter’a basın; birden fazlasını
   birlikte yapıştırabilirsiniz). Adres girilene kadar panel şöyle der: *Alıcı girene kadar hatırlatma gönderilmez.*

## Bağlandığını nasıl anlarsın

- Resend satırı *Servisler* altında gönderen adresiniz ve sıradaki yeriyle görünür.
- Resend satırında *Dene* düğmesini seçin. *Resend denemesi* sayfası açılır. Alıcıyı *Alıcı* alanına yazın ve *Deneme
  e-postası gönder* düğmesini seçin. Deneme, gönderim sırası ne olursa olsun her zaman Resend üzerinden gider.
- *Servis kabul etti*, Resend'in mesajı kabul ettiğini gösterir. Panel şunu ekler: *Gelen kutunuza bakın; spam klasörünü de
  kontrol edin.* Resend'in kabul ettiği bir mesaj teslim sırasında yine gecikebilir ya da reddedilebilir; gelmezse spam
  klasörüne ve Resend'deki **Emails** Dashboard sayfasına bakın.
- Deneme başarılı olmazsa durumun altında *Reddedildi*, *Şimdilik gönderilemedi* ya da *Belirsiz* ve nedeni görünür.
  Sonraki bölüme bakın.
- Resend satırındaki *Deneme e-postası gönder* yalnızca bağlantıyı dener. Hatırlatmalar, bitiş tarihi olan siteler için
  alıcılar ve gönderim servisi ayarlıyken hatırlatma günlerinden biri geldiğinde gönderilir.

## Sık görülen hata ve çözümü

- *Göndereni adres ya da Ad <adres> biçiminde yazın.* — *Gönderen* alanını düzeltin. Bir adres ya da `Ad <adres>`
  kullanın, örnek `ZeroStack <noreply@example.com>` ya da `noreply@example.com`.
- Alan adının doğrulanmadığını ya da alan adı uyuşmadığını söyleyen *Reddedildi* — Alan adını **Domains** sayfasında
  doğrulayın, **Records** sekmesindeki bütün kayıtları ekleyin ve *Gönderen* alanının o doğrulanmış alan adından (ya da
  doğrulanmış alt alan adından) bir adres kullandığından emin olun. Sonra yeniden *Dene* deyin.
- Kimlik doğrulama hatasıyla *Reddedildi* — API anahtarı yanlış ya da silinmiş, veya gönderim izni yok. Resend'de
  **Sending access** izinli yeni bir anahtar oluşturun, Resend satırında *Düzenle* deyin, yeni anahtarı *API anahtarı*
  alanına yapıştırın ve *Kaydet* deyin. Anahtar bir alan adıyla sınırlıysa o alan adı gönderenin alan adıyla aynı olmalıdır.
- *Şimdilik gönderilemedi* — Resend'de ya da ağda geçici bir sorun, hız sınırı ya da sunucu hatası. Bekleyip yeniden
  *Dene* deyin. Panelin yeniden deneyebildiği hatırlatma mesajlarını panel tekrar dener.
- *Belirsiz* — İstek gönderildikten sonra bağlantı koptu, yani Resend mesajı almış olabilir. Otomatik olarak yeniden
  gönderilmez; yeniden denemeden önce gelen kutusuna, spam klasörüne ve Resend'deki **Emails** Dashboard sayfasına bakın.
- *Çok fazla deneme yapıldı. N saniye sonra tekrar deneyin.* — Panel deneme e-postası gönderimini sınırlar. Gösterdiği
  saniye kadar bekleyip yeniden *Deneme e-postası gönder* deyin.
- Gelen kutusunda mesaj yok — Spam klasörüne, sonra Resend'deki **Emails** Dashboard sayfasına bakın. **Records**
  sekmesindeki DNS kayıtlarının birebir eklendiğini ve *Gönderen* alanının doğrulanmış alan adını kullandığını kontrol
  edin. Resend DMARC kaydını önerir; teslim edilebilirliğe yardım eder.

## Nasıl kaldırılır

1. *Ayarlar > E-posta* sayfasında *Servisler* altındaki Resend satırını bulun ve *Kaldır* düğmesini seçin.
2. *Resend servisini kaldır* penceresinde *Kaldır* ile onaylayın. Ayarları ve anahtarı panelden silinir. Resend gönderim
   yapıyorsa diğer servis devralır; başka servis yoksa e-posta gönderilmez. Silmeden duraklatmak için bunun yerine
   *Kapat* düğmesini kullanın.
3. Anahtarı Resend'de geçersiz kılmak için **API keys** sayfasını açın, anahtarda **More options** düğmesini seçin ve
   **Remove API key** deyin. Yalnızca Resend'de anahtarı silmek, panele yeni bir anahtar eklenene kadar gönderimi
   durdurur. Doğrulanmış alan adı Resend hesabınızda kalır; isterseniz orada silin ya da bırakın.
