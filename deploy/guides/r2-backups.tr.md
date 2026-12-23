# Cloudflare R2'ye yedekleme

Panel, sitelerinizin ve panel veritabanının günlük yedeklerini özel bir bucket'ta saklar. Cloudflare R2, kullanabileceği
S3 uyumlu yedek depolarından biridir; aynı *Yedek deposu* formu başka S3 uyumlu servisleri de kabul eder.

## Önce ne lazım

- R2'nin açık olduğu bir Cloudflare hesabı (R2 aboneliği).
- Özel bir R2 bucket'ı. Bucket'ı özel tutun; genel erişimi açmayın.
- Yalnızca o bucket ile sınırlı, **Object Read & Write** izinli bir R2 API token'ı ve bunun **Access Key ID** ile **Secret
  Access Key** değerleri. Secret Access Key token oluşturulurken yalnızca bir kez gösterilir.
- Yedek deposu adresi için Cloudflare hesap kimliğiniz.
- Panelde *Ayarlar > Yedekler* sayfası.
- Yedek deposu bilgilerini ve `ZEROSTACK_SECRET_KEY` değerini bu sunucunun dışında güvenli bir yerde saklayacağınız bir yer.
  Panelin uyarısı şöyle: *Bu yedek deposu bilgilerini ve ZEROSTACK_SECRET_KEY değerini sunucu dışında güvenli bir yerde
  saklayın. Site dosyaları ve site listesi yedekte şifresiz durur; site listesinde site sahiplerinin e-posta adresleri de
  bulunur. Gizli bilgiler (ayarlardaki parolalar ve anahtarlar) ile veritabanı yedeği şifrelidir; bunlar
  ZEROSTACK_SECRET_KEY olmadan okunamaz. Bucket'ı yalnız size ait tutun.*

**Bucket'ta neler şifreli.** Bu yedek deposu bilgilerini ve `ZEROSTACK_SECRET_KEY` değerini sunucu dışında güvenli bir
yerde saklayın. Site dosyaları ve site listesi yedekte şifresiz durur; site listesinde site sahiplerinin e-posta
adresleri de bulunur. Gizli bilgiler (ayarlardaki parolalar ve anahtarlar) ile veritabanı yedeği şifrelidir; bunlar
`ZEROSTACK_SECRET_KEY` olmadan okunamaz. Bucket'ı yalnız size ait tutun.

## Adımlar

### 1. Bucket'ı Cloudflare R2'de oluşturun

1. Cloudflare panosunda **Storage & databases > R2 > Overview** sayfasına (R2 object storage sayfası) gidin.
2. **Create bucket** düğmesini seçin.
3. Bir bucket adı yazın, örnek `zerostack-backups`. Bucket adları yalnızca küçük harf (a-z), rakam (0-9) ve tire (-)
   içerebilir; 3 ile 63 karakter arasında olmalı ve tire ile başlayıp bitmemelidir.
4. **Location** altında otomatik seçim için **None** seçili bırakın ya da listeden bir bölge seçin. Bir yargı bölgesi
   (jurisdiction) seçerseniz bunu unutmayın: yedek deposu adresi eşleşen yargı bölgesi ucunu kullanmalıdır (aşağıya bakın).
5. **Create bucket** düğmesini seçin. Bucket'lar varsayılan olarak özeldir; yedek bucket'ı için genel erişimi açmayın.

### 2. R2 API token'ını oluşturun

1. **R2 object storage** sayfasında **Account Details** bölümünü bulun ve **API Tokens** yanındaki **Manage** düğmesini
   seçin.
2. **Create Account API token** ya da **Create User API token** seçin.
3. **Permissions** altında **Object Read & Write** seçin.
4. Bucket kapsamında token'ı oluşturduğunuz bucket ile sınırlandırın (bütün bucket'larla değil). Böylece panel yalnızca
   kendi yedekleri için gereken erişime sahip olur.
5. Token'ı oluşturun, sonra **Access Key ID** ile **Secret Access Key** değerlerini hemen kopyalayın. Secret Access Key bir
   daha gösterilmez.
6. Yedek deposu adresini not edin: `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`. `<ACCOUNT_ID>` yerine Cloudflare hesap
   kimliğinizi yazın. Bucket'ı Avrupa Birliği, FedRAMP ya da Amerika Birleşik Devletleri yargı bölgesinde oluşturduysanız
   onun yerine eşleşen yargı bölgesi ucunu kullanın (`https://<ACCOUNT_ID>.eu.r2.cloudflarestorage.com`, `.fedramp.` ya da
   `.us.`).

### 3. Yedek deposunu panelde bağlayın

1. *Ayarlar > Yedekler* sayfasını açın. *Yedek deposu* altında *Yedek deposu bağla* düğmesini seçin (yedek deposu
   bağlı değilse kart *Yedek deposu bağlı değil, bu yüzden henüz hiçbir şey yedeklenmiyor.* der).
2. *Yedek deposu bağla* sayfasındaki alanları doldurun:
   - *Adres (S3 API)*: `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`, hesap kimliğinizle. İpucu bir örnek gösterir:
     *R2'nin gösterdiği gibi, ör. https://HESAP.r2.cloudflarestorage.com*. Adres zaten bucket adıyla bitiyorsa *Bucket*
     alanını boş bırakabilirsiniz.
   - *Bucket*: bucket adı, örnek `zerostack-backups`.
   - *Access Key ID*: R2 token'ındaki Access Key ID.
   - *Secret Access Key*: R2 token'ındaki Secret Access Key. Şifreli saklanır ve bir daha gösterilmez.
   - *Diğer seçenekler*: *Klasör* alanını `zerostack` olarak (bucket'ın yalnızca bu klasörü kullanılır) ve *Bölge* alanını
     `auto` olarak (R2'nin bölgesi) bırakın; başka bir klasör ya da bölge gerekmiyorsa değiştirmeyin.
3. *Dene ve bağla* düğmesini seçin. Denerken düğme *Deneniyor…* gösterir. Panel önce anahtarları klasör altında küçük bir
   deneme nesnesi yazıp listeleyip okuyup silerek kontrol eder. Bu ancak başarılı olursa ayarları kaydeder; sayfa kapanır
   ve panel *Yedek deposu bağlandı.* bildirir.

## Bağlandığını nasıl anlarsın

- *Yedek deposu* kartı bağlı *Adres (S3 API)*, *Bucket* ve *Klasör* bilgilerini, *Değiştir* ve *Yedek deposu bağlantısını kes* düğmeleriyle
  gösterir.
- *Günlük yedek* kartı zamanlamayla (*Her gün saat …* ve kaç yedeğin saklandığı) ve *Şimdi yedekle* düğmesiyle görünür;
  yedek sürerken *Yedekleniyor…* yazar. *Son yedek* en son çalışmayı ve durumunu (*Tamam*, *Sürüyor*, *Başarısız* ya da
  *Yarıda kaldı*) gösterir; *Geri yükleme noktaları* ilk yedekten sonra geri yüklenebilen noktaları listeler.
- Yedek deposu panelde değil kurulumun ortam dosyasında ayarlıysa kart *Yedek deposu, kurulumun ortam dosyasında ayarlı;
  buradan değiştirilemez.* der ve panel bunları yalnızca gösterir.
- Şifreli gizli bilgileri ve veritabanı yedeğini başka bir sunucuda okumak için yedek deposu bilgileri ve
  `ZEROSTACK_SECRET_KEY` gerekir; bunları bu sunucunun dışında güvenli bir yerde saklayın.

## Sık görülen hata ve çözümü

- *Yedek deposu anahtarları reddetti. Bu bucket için okuma ve yazma izni gerekir.* — Token'da **Object Read & Write** izni yok, token
  başka bir bucket'a sınırlı, Access Key ID ya da Secret Access Key yanlış veya yedek deposu adresi başka bir hesaba ait. Bu bucket
  için **Object Read & Write** izinli R2 token'ını oluşturun ya da düzeltin, sonra iki anahtarı yeniden girip *Dene ve bağla*
  deyin. Var olan yedek deposunu Secret Access Key yazmadan değiştirirken saklı anahtar yalnızca aynı adrese ve Access Key ID'ye
  gönderilir; ikisinden birini değiştirirseniz anahtarı yeniden girin.
- *Böyle bir bucket yok.* — *Bucket* alanında yazım hatası olup olmadığına, adresin doğru hesap kimliğini kullanıp
  kullanmadığına ve yargı bölgesine bakın: bir yargı bölgesinde oluşturulan bucket o yargı bölgesinin adresini kullanmalıdır.
  Adres bucket adıyla bitiyorsa *Bucket* boş bırakılabilir ya da onunla aynı olabilir.
- *Adresi, bucket'ı, klasörü ve iki anahtarı kontrol edin.* — Alanlardan biri geçersiz: adres tam bir `https://` adresi
  olmalıdır (düz `http://` yalnızca yerel ya da özel bir ağda kabul edilir), bucket adı bucket kurallarına uymalıdır, klasör harf, rakam,
  `-` ve `_` karakterlerinden oluşup `/` ile ayrılabilir ve iki anahtar da dolu olmalıdır. Alanı düzeltip yeniden deneyin.
- *Yedek deposuna ulaşılamıyor.* — Sunucu adrese ulaşamadı. Adresin yazımını, sunucunun dışarı HTTPS ve DNS erişimi
  olduğunu ve bir güvenlik duvarı ya da vekil sunucunun R2 ucunu engellemediğini kontrol edin. Cloudflare'de ya da ağda
  geçici bir sorun varsa bekleyip yeniden deneyin.
- *Yedek deposu, kurulumun ortam dosyasında ayarlı; buradan değiştirilemez.* — Yedekler kurulumun ortam dosyasındaki `ZEROSTACK_S3_*`
  değerleriyle ayarlanmış; panel bunları yalnızca gösterir. Yedek deposu değişecekse sunucudaki ortam yapılandırmasını değiştirin.
- Yedek deposu bağlanıyor ama bir yedek çalışması *Başarısız* bitiyorsa hata ayrıntılarını açın. *Böyle bir bucket yok.* ya da *Yedek
  deposu anahtarları reddetti. Bu bucket için okuma ve yazma izni gerekir.* gibi mesajlar yukarıdaki bucket ya da token sorununa,
  *Yedek deposuna ulaşılamıyor.* ağ ya da uç sorununa işaret eder. Yedek deposunu düzeltip yeniden *Şimdi yedekle* deyin.

## Nasıl kaldırılır

1. *Ayarlar > Yedekler* sayfasında *Yedek deposu* kartındaki *Yedek deposu bağlantısını kes* düğmesini seçin.
2. *Yedek deposu bağlantısını kes* penceresinde bucket adını *Onaylamak için … yazın* alanına yazın ve *Yedek deposu bağlantısını kes*
   düğmesini seçin. Pencere şöyle der: *Yedekleme durur. Bucket'taki yedekler yerinde kalır.* Panel saklı ayarları ve
   anahtarları siler ve kart yeniden *Yedek deposu bağla* gösterir.
3. Bucket'ta zaten bulunan dosyalar panel tarafından silinmez. R2 token'ını kaldırmak için **R2 object storage** →
   **Account Details** → **API Tokens** yanındaki **Manage** sayfasını açın ve token'ı orada silin. Bucket'ı silmek için
   önce nesnelerini boşaltın, sonra Cloudflare'de silin. Hâlâ ihtiyaç duyduğunuz yedekleri saklayın; başka bir sunucuda geri
   yüklemek için yedek deposu bilgileri ve `ZEROSTACK_SECRET_KEY` de gerekir.
