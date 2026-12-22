# Cloudflare API token'ı oluştur

Panel bir Cloudflare API token'ıyla alan adlarınızı bulur, durumlarını gösterir, DNS kayıtlarını düzeltir ve önbelleği
temizler. Ek izinler SSL sertifikası, “Sitem atak altında” modu, bot koruması ve iletişim formları için Cloudflare
Turnstile ekler.

**Önizleme adresi ve Cloudflare sertifikaları.** ZeroStack'in varsayılan önizleme adı panel adının DNS zone'unun bir
seviye altındadır (`panel.example.com` → `panel-preview.example.com`; zone kökü `example.com` → `p.example.com`), bu
yüzden Cloudflare'in ücretsiz universal sertifikası onu kapsar. Açıkça verdiğiniz önizleme adını da o seviyede tutun;
zone'un iki seviye altındaki bir ad Cloudflare'de TLS el sıkışmasını geçemez.

## Önce ne lazım

- Panelin yöneteceği alan adlarının eklendiği bir Cloudflare hesabı.
- O Cloudflare hesabında API token'ı oluşturma yetkisi.
- Token'ı kopyalarken saklayacağınız bir yer: Cloudflare token'ı yalnızca bir kez gösterir.
- Panelde *Ayarlar > Cloudflare* sayfası.

Hesabın bağlanması için yalnızca aşağıdaki dört zorunlu izin gerekir. İsteğe bağlı satırlar ek özellikleri açar; yeni bir
token oluşturmadan bunları sonra da token'a ekleyebilirsiniz.

## Adımlar

1. *Ayarlar > Cloudflare* sayfasını açın ve *Hesap ekle* düğmesini seçin. *Cloudflare hesabı ekle* sayfası açılır.
2. *Token nasıl oluşturulur* bölümündeki *Token formunu aç* düğmesini seçin. Tarayıcınız Cloudflare'in token formunu
   aşağıdaki izin satırları hazır doldurulmuş olarak açar.
   - Formu kendiniz açacaksanız: Cloudflare'de sağ üstteki profil simgesini seçin, sonra **Settings** → **User settings** →
     **API credentials** → **API tokens** → **Create token** → **Start from scratch**. Zone izinleri için **Start with a
     Zone policy** seçin. Turnstile bir **Account policy** iznidir: onun için **Start with an Account policy** seçin ya da
     bir Account policy ekleyin.
3. **Zone policy** şu zorunlu izinleri ister:

   | İzin | Panelin bununla yaptığı iş |
   |---|---|
   | *Zone* → *Read* | *Alan adlarınızı bulur* |
   | *Zone Settings* → *Read* | *SSL modunu gösterir* |
   | *DNS* → *Edit* | *DNS kayıtlarını gösterir ve düzeltir* |
   | *Cache Purge* → *Purge* | *Önbelleği temizler* |

   İsteğe bağlı satırlar, yalnızca ilgili özelliği istiyorsanız:

   | İzin | Policy | Panelin bununla yaptığı iş |
   |---|---|---|
   | *SSL and Certificates* → *Edit* | Zone | *SSL sertifikası oluşturur* |
   | *Config Rules* → *Edit* | Zone | *Bu site için “Sitem atak altında” modunu açar* |
   | *Bot Management* → *Edit* | Zone | *Alan adı için bot korumasını açar veya kapatır* |
   | *Turnstile* → *Edit* | Account | *İletişim formları için Cloudflare Turnstile kurar* |

   *Token formunu aç* düğmesi dört zorunlu satırı ve isteğe bağlı *SSL and Certificates* satırını doldurur. Bu iki özelliği
   istiyorsanız *Config Rules* ve *Bot Management* satırlarını Zone policy'ye elle ekleyin. *Turnstile* satırını hesabınızı
   seçtiğiniz bir **Account policy**'ye ekleyin; Zone policy'de bulunmaz.
4. Zone policy’de alan adlarınızı seçin: **All zones** ya da yalnızca panelin ilgileneceği alan adları. Turnstile için
   Account policy'de hesabınızı seçin.
5. Formu kendiniz oluşturuyorsanız token'a bir ad verin, örnek `ZeroStack`. İsterseniz **Token expiration** altında bir son
   kullanma süresi belirleyebilirsiniz; token'ın süresi varsa panel son 14 gününde uyarır ve süresi geçince *Token süresi
   doldu* gösterir. Sonra **Continue to summary** düğmesini seçin, izinleri kontrol edin, **Create token** deyip token'ı hemen
   kopyalayın. Cloudflare token'ı yalnızca bir kez gösterir.
6. Panele dönüp token'ı *API token'ı* alanına yapıştırın. Tam token yapıştırılınca hemen bağlanır ve *İzin kontrolü* açılır.
   Token'ı elle yazıyorsanız *Etiket (isteğe bağlı)* alanına hesabı tanıyacak bir ad yazın (örnek `Üretim`) ve *Doğrula ve
   bağla* düğmesini seçin. Token şifreli saklanır ve bir daha gösterilmez.

## Bağlandığını nasıl anlarsın

- Panel *Cloudflare hesabı bağlandı.* bildirir ve hesap *Ayarlar > Cloudflare* altındaki listede etiketi, gizlenmiş token'ı,
  bağlantı tarihi ve varsa son kullanma tarihiyle görünür. Beşten fazla hesap bağlıysa listenin üstünde *Hesapları filtrele*
  alanı çıkar.
- *İzin kontrolü* her izin satırını dener ve sonucunu gösterir. İzinleri alan adlarınızdan birinde dener ve şunu söyler:
  *{zone} üzerinde denendi. Hiçbir şey değiştirilmedi.* Her satır *Var*, *Eksik*, *Okuyor, düzenleme denenmedi* ya da
  *Kontrol edilemedi* gösterir.
- Denetimin kararı, zorunlu ve isteğe bağlı bütün izinler çalışıyorsa *Token’da gereken izinler var.* olur. İsteğe bağlı bir
  satır eksikse hesap bağlıdır ve karar *Bağlandı. {count} isteğe bağlı izin eksik* der; o satırın özellikleri satır
  eklenene kadar çalışmaz. Zorunlu bir satır eksikse karar *{count} izin eksik* olur. *Token hiçbir alan adını görmüyor*,
  token'ın Zone policy'sinin hiçbir alan adını kapsamadığını gösterir.
- Hesap satırındaki *Kontrol et* düğmesi *İzin kontrolünü* istediğiniz zaman yeniden açar; *Tamam* kapatır.
- Bağlandıktan sonra hesap, alan adları için alan adı durumu ve otomatik önbellek temizlemede kullanılır; panelin
  Cloudflare özellikleri token'ın sahip olduğu izinleri kullanabilir.

## Sık görülen hata ve çözümü

- *Token hiçbir alan adını görmüyor* — Zone policy alan adlarını kapsamıyor ya da token'ın Zone policy'si yok. Panelde *Token’ı
  düzenle* düğmesini seçip Cloudflare'in API tokens sayfasını açın, token'ı orada açın, Zone policy'de alan adlarınızı
  seçin, kaydedin ve panele dönün. *Yeniden kontrol et* düğmesini seçin. Alan adları Cloudflare'de henüz yoksa önce oraya
  ekleyin.
- *{count} izin eksik* — *Eksik* işaretli satırlara bakın. Panel şunu der: *İşaretli satırların yaptığı işler o zamana dek
  çalışmaz. Cloudflare’de token’ı düzenleyip bu satırları ekleyin ve kaydedin. Token değişmez; buraya dönünce yeniden
  kontrol edilir.* Eksik satırı Cloudflare'de ekleyin (dört zorunlu satır *Zone → Read*, *Zone Settings → Read*, *DNS → Edit*,
  *Cache Purge → Purge*; isteğe bağlı satırlar yukarıdadır ve *Turnstile* Account policy altındadır), token'ı kaydedin ve
  panelde *Yeniden kontrol et* düğmesini seçin. Token'ın değeri değişmez; yeniden düzenlemeniz gerekirse *Token’ı düzenle*
  Cloudflare'in API tokens sayfasını açar; token'ı orada açabilirsiniz.
- *Bağlandı. {count} isteğe bağlı izin eksik* — Token zorunlu özellikler için çalışır. İhtiyacınız olan isteğe bağlı satırı
  ekleyin (örnek formlar için bir Account policy altında *Turnstile → Edit*, SSL sertifikaları için *SSL and
  Certificates → Edit*), token'ı kaydedin ve *Yeniden kontrol et* deyin.
- *Cloudflare token'ı reddetti. Geçerli bir API token'ı olduğunu kontrol edin.* ya da *Cloudflare token'ı etkin değil
  ({status}).* — Token eksik kopyalanmış, yanlış, iptal edilmiş ya da etkin değil. Cloudflare'de yeni bir token oluşturun,
  tamamını kopyalayın ve panele ekleyin. Var olan bir hesabı değiştirmek için *Ayarlar > Cloudflare* altında eski hesabı
  kaldırın, yeni token'ı *Hesap ekle* ile ekleyin.
- *Token süresi doldu* ya da *Token'ın süresi N gün içinde doluyor* — Cloudflare'de token'a son kullanma süresi
  verilmiş. Uyarı *Token süresi doldu* olmadan önce yeni bir token oluşturun (ya da Cloudflare'de yenileyin) ve hesabı
  panelde yenisiyle değiştirin; süresi dolmuş token'lar reddedilir.
- *Token boşluk veya satır sonu içeremez.* / *API token'ı girin.* / *Token çok uzun.* — Tam token'ı satır sonu ve baştaki
  sondaki boşluklar olmadan yapıştırın.
- *Etiket tek satır olmalı.* / *Etiket en çok 100 karakter olabilir.* — *Etiket (isteğe bağlı)* alanına tek satırlık kısa
  bir ad yazın ya da boş bırakın.
- *Cloudflare zamanında yanıt vermedi.* ya da *Cloudflare beklememizi istedi; N saniye sonra tekrar deneyin.* — Cloudflare
  kontrole zamanında yanıt vermedi ya da isteği sınırladı. Bekleyip *Yeniden kontrol et* deyin.
- *Sitenin alan adlarıyla eşleşen bir Cloudflare alan adı yok.* — Sitenin alan adı bağlı bir Cloudflare hesabında
  yok ya da token o alan adı için sınırlandırılmamış. Alan adını Cloudflare'e ekleyin ya da Zone policy'si onu kapsayan bir
  token bağlayın.
- *Bu Cloudflare planı alan adına göre temizlemeye izin vermiyor.* — Hesabın Cloudflare planı tek bir alan adı için
  önbellek temizlemeyi desteklemiyor; önbellek temizleme bu planda çalışmaz. Bu izne ihtiyaç duymayan diğer özellikler
  çalışır.
- *Cloudflare bir hata döndürdü.* — Cloudflare hata yanıtı verdi. Biraz sonra *Yeniden kontrol et* deyin; sürerse API tokens
  sayfasından token'ın izin kontrolünde listelenen satırlara hâlâ sahip olduğunu kontrol edin.
- Zorunlu bir satır *Kontrol edilemedi* görünüyor ya da karar *Bağlandı, ama bütün izinler kontrol edilemedi* diyorsa — Cloudflare o
  satır için net yanıt vermedi. Biraz sonra *Yeniden kontrol et* deyin. Bu kararla birlikte şu metin görünür: *Cloudflare
  işaretli satırlar için net yanıt vermedi. Biraz sonra yeniden deneyin.*

## Nasıl kaldırılır

1. *Ayarlar > Cloudflare* sayfasını açın ve hesabın satırındaki çöp kutusu düğmesini seçin (*{label} hesabını kaldır*;
   etiketi yoksa hesabın adı olarak gizlenmiş token kullanılır).
2. *Hesabı kaldır* penceresinde hesabın etiketini (etiketi yoksa gizlenmiş token'ını) *Onaylamak için … yazın* alanına yazın
   ve *Hesabı kaldır* düğmesini seçin. Panel *Cloudflare hesabı kaldırıldı.* bildirir.
3. Bu hesabın alan adları için Cloudflare durumu ve otomatik önbellek temizleme durur. Cloudflare'de zaten önbellekte olan
   kopyalar normal süreleri dolana kadar kalır. Token yalnızca panelde saklanır; hesabı kaldırmak token'ı panelden siler,
   ama Cloudflare'de iptal etmez. İptal etmek için Cloudflare'deki API tokens sayfasını açın ve o token'ı orada silin.
