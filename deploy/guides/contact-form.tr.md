# İletişim formları

ZeroStack, bir sitedeki iletişim formundan gelen mesajları alıp sitenin alıcılarına e-posta ile gönderebilir. Bu kılavuz formun nasıl ekleneceğini, seçeneklerin ve kendi stilinin nasıl kullanılacağını, Turnstile'ın nasıl açılacağını ve verilere ne olduğunu anlatır.

## Başlamadan önce

- Site etkin olmalı ve alan adı ZeroStack üzerinden sunulmalıdır.
- Panelde sitenin formları açık olmalı ve en az bir alıcı tanımlı olmalıdır. Varsayılan alıcı, sitenin sahibinin e-posta adresidir; en fazla beş alıcı eklenebilir.
- Panelde bir posta hizmeti yapılandırılmış olmalı ve sitenin formları **hazır** görünmelidir. Formlar site için kapalıysa veya alan adı etkin bir siteye bağlı değilse `/_zerostack/*` altındaki her adres 404 döner.
- Sitenin önündeki proxy, `/_zerostack/*` isteklerini ZeroStack form dinleyicisine göndermelidir. Kurulum ve güncelleme bunu kendisi ayarlar; kendi proxy'nizi kullanıyorsanız `/_zerostack/*` isteklerini sitenin diğer yolları gibi yönlendirin.

## 1. Kopyala ve yapıştır

Bu formu sitenin herhangi bir sayfasına koyun:

```html
<form data-zerostack-form action="/_zerostack/form" method="post">
  <label for="name">Ad</label>
  <input id="name" name="name" autocomplete="name" required>

  <label for="email">E-posta</label>
  <input id="email" name="email" type="email" autocomplete="email" required>

  <label for="message">Mesaj</label>
  <textarea id="message" name="message" rows="5" required></textarea>

  <button type="submit">Mesajı gönder</button>
  <p data-form-status></p>
</form>

<script src="/_zerostack/form-helper.js" defer></script>
```

- `data-zerostack-form`, yardımcının işleyeceği formu işaretler. Bir sayfada birden fazla işaretli form olabilir; tek bir script etiketi yeterlidir.
- `action="/_zerostack/form"` ve `method="post"`, JavaScript'i kapalı ziyaretçiler için yedektir. JavaScript açıkken yardımcı gönderimi devralır ve formu sayfayı yenilemeden gönderir.
- Her alana bir `name` verin. Alanlar sıradan form alanları olarak gönderilir; dosya kabul edilmez, bu yüzden bu forma `<input type="file">` eklemeyin.
- `_zs_token`, `_zs_trap`, `_zs_page` ve `cf-turnstile-response` adlarını kendi alanlarınız için kullanmayın. Bunları yardımcı ve sunucu kullanır.
- Önce formun kendi HTML doğrulaması (örneğin `required` ve `type="email"`) ve sitenin doğrulaması çalışır. Site gönderimi zaten iptal ettiyse yardımcı durur.

### JavaScript kapalıyken

Tarayıcı form alanlarını doğrudan `/_zerostack/form` adresine gönderir. Sunucu, sitenin teşekkür sayfasına (`thanks_path` form ayarında) veya ayarlı bir sayfa yoksa sitenin dilindeki küçük ZeroStack sayfasına 303 yönlendirmesi yapar. `thanks_path` olarak sitede gerçekten var olan bir sayfayı seçin.

JavaScript'siz gönderimde token yoktur. Sunucu bunu kabul eder ama hemen göndermek yerine incelenmek üzere **karantinada** tutar; ayrıntı için [Verilere ne olur](#6-verilere-ne-olur) bölümüne bakın. Mesajların incelemeden çıkmasını istiyorsanız ziyaretçilerden JavaScript'i açmalarını isteyin. Turnstile açıksa JavaScript'i kapalı tarayıcı doğrulamayı tamamlayamaz.

## 2. Seçenekler

Seçenekler `<form data-zerostack-form>` öğesinin nitelikleridir:

| Nitelik | Varsayılan | Anlamı |
| --- | --- | --- |
| `data-success` | Sayfa dilinden metin | Başarılı gönderimden sonra gösterilen mesaj. |
| `data-error` | Sayfa dilinden metin | Gönderim başarısız olduğunda gösterilen mesaj. Yazılan metin alanlarda kalır. |
| `data-redirect` | yok | Başarılı gönderimden sonra açılacak adres, örneğin `/thanks/`. Boşsa veya yoksa başarı mesajı sayfada kalır. |

Mesajın yeri:

- Formda, formun üst öğesinde veya belgede `data-form-status` nitelikli bir öğe varsa yardımcı mesajı ilk böyle öğeye yazar. `role="status"` niteliğini kendiniz ekleyin veya eksikse yardımcının eklemesine izin verin.
- Böyle bir öğe yoksa yardımcı formun hemen arkasına `<p data-zerostack-status="" role="status"></p>` ekler ve mesajı oraya yazar. Bu öğeyi CSS ile biçimlendirebilirsiniz.

Varsayılan metinler sayfa diline (`<html lang="...">`) göre seçilir:

| Dil | Başarılı | Başarısız |
| --- | --- | --- |
| İngilizce (varsayılan) | Thank you. Your message has been sent. | Your message could not be sent. Please try again. |
| Türkçe (`lang="tr"` veya `lang="tr-..."`) | Teşekkürler. Mesajınız gönderildi. | Mesajınız gönderilemedi. Lütfen yeniden deneyin. |

### Olaylar

Yardımcı formda kabarcıklanan (bubbling) olaylar tetikler:

| Olay | `event.detail` | Ne zaman |
| --- | --- | --- |
| `zerostack:sent` | `{ response }` — sunucunun JSON yanıtı | Mesaj kabul edildi ve gönderildi. |
| `zerostack:failed` | `{ code }` — `form.invalid` veya `form.unavailable` gibi hata kodu | Gönderim başarısız oldu. |

Kendi arayüzünüz için bunları kullanabilirsiniz. Örneğin başarılı gönderimden sonra formu temizlemek için:

```html
<script>
  document.querySelectorAll('[data-zerostack-form]').forEach(function (form) {
    form.addEventListener('zerostack:sent', function () {
      form.reset()
    })
  })
</script>
```

Yardımcı alanları kendisi temizlemez — ne başarıda ne de hatada. Kendi script'inizi kullanacaksanız yardımcıdan sonra `defer` ile ekleyin veya yukarıdaki gibi olayları dinleyin.

## 3. Kendi stiliniz

Yardımcı bir stil dosyası, satır içi `style` niteliği veya enjekte CSS eklemez. Görünen her öğeyi sayfanız biçimlendirir:

- Giriş alanlarınızı, etiketlerinizi, düğmenizi ve durum metnini her zamanki gibi biçimlendirin.
- Kendiliğinden oluşturulan durum öğesi `[data-zerostack-status]` ile hedeflenebilir; ya da kendi `[data-form-status]` öğenizi kullanın.
- Gönderim sürerken yardımcı formun gönder düğmelerini devre dışı bırakır, sonra geri açar. Düğme tarayıcının kendi `disabled` durumundadır; meşgul stili için `button:disabled` yeterlidir. İstek sırasındaki ikinci tıklama yok sayılır.
- Turnstile açıksa ve siz koymadıysanız yardımcı formun içine bir `<div data-zerostack-turnstile>` kapsayıcısı ekler. Widget'ın nerede görüneceğini seçmek isterseniz formun içine kendi `<div data-zerostack-turnstile></div>` öğenizi koyun.

## 4. İçerik Güvenliği Politikası (CSP)

Yardımcı, sitenin `/_zerostack/form-helper.js` adresinden sunduğu statik bir script'tir. İçinde `eval`, satır içi stil veya `unsafe-inline` gereksinimi yoktur. Şöyle sıkı bir CSP ile çalışır:

```http
Content-Security-Policy: script-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'self'
```

Politikanın izin vermesi gerekenler:

- `script-src 'self'` — yardımcının yüklenmesi.
- `connect-src 'self'` — `/_zerostack/form/token` adresinden token alınması ve mesajın `/_zerostack/form` adresine gönderilmesi.
- `form-action 'self'` — JavaScript kapalıyken kullanılan yerel form gönderimi.

Site Turnstile kullanıyorsa Cloudflare'in script ve çerçevesine de izin verin:

```http
Content-Security-Policy: script-src 'self' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; connect-src 'self'; form-action 'self'; base-uri 'self'
```

Sitede Turnstile anahtarı yoksa yardımcı `challenges.cloudflare.com` adresine hiç istek yapmaz. CSP'niz yardımcıyı veya token isteğini engelliyorsa sayfanın gönderimi JavaScript kapalıymış gibi davranır (ya da yardımcı hata mesajını gösterir) ve mesaj normal bir gönderim olarak ulaşmaz.

## 5. Turnstile

Turnstile, yerleşik sınırların üzerine isteğe bağlı bot koruması ekler. Sitenin form ayarlarında açın:

1. Panelde sitenin form ayarlarını açın ve Turnstile'ı seçin.
2. Bağlı bir Cloudflare hesabı varsa panelin tek tıkla kurulumunu kullanın. Yoksa panelin verdiği bağlantıyı açıp sitenin alan adları için bir Turnstile widget'ı oluşturun ve **site anahtarı** ile **gizli anahtarı** yapıştırın.
3. Kaydedin ve panelin testini kullanın. Gizli anahtar Cloudflare'e sorulur ve panel çalışıp çalışmadığını söyler.

Turnstile açıkken formun davranışı:

- ZeroStack'in token yanıtı site anahtarını içerir. Yardımcı, Cloudflare script'ini (`https://challenges.cloudflare.com/turnstile/v0/api.js`) yalnızca bu durumda yükler ve widget'ı formun içinde gösterir. Anahtar yoksa Cloudflare'e hiç istek yapılmaz.
- Widget'ın yüklenebilmesi gerekir. Reklam engelleyiciler, gizlilik eklentileri veya `challenges.cloudflare.com` adresine izin vermeyen bir CSP doğrulamayı engeller; ziyaretçi hata mesajını görür.
- Widget token'ı tek kullanımlıktır. Yardımcı, başarılı veya başarısız denemeden sonraki gönderimden önce yenisini alır; reddedilen form token'ından sonraki otomatik yeniden deneme de buna dahildir.
- Sunucu token'ı Cloudflare ile doğrular (5 saniye sınırı). Yanlış token `form.challenge` döner; Cloudflare'e ulaşılamazsa mesaj karantinada bekletilir.
- JavaScript olmadan widget çalışamaz; bu yüzden Turnstile açıkken JavaScript'siz bir gönderim doğrulamayı tamamlayamaz.

Turnstile'ı kapatmak saklı anahtarları silmez; yeniden açtığınızda anahtarları yeniden girmeniz gerekmez.

## 6. Verilere ne olur

1. **Gönderim.** Sayfa açıldığında yardımcı `/_zerostack/form/token` adresinden tek kullanımlık bir token ister. Ziyaretçinin tarayıcısı alanları sitenin kendi alan adındaki `/_zerostack/form` adresine `POST` ile yollar; sayfanın şeması kullanılır (site için HTTPS kullanın). Gönderimde yardımcı ayrılmış alanları ekler: token, sayfa yolu (sorgu dizesi olmadan yalnızca yol) ve boş tuzak (honeypot) alanı. Turnstile açıksa widget token'ını da ekler. Sunucu token'ı reddederse (kullanılmış, 24 saatten eski ya da bir yeniden başlatmadan önce alınmışsa) ret yanıtı yeni token'ı da getirir ve yardımcı gönderimi kendiliğinden bir kez yineler; yanıtta token yoksa yardımcı bir token alıp bir kez dener.
2. **Koruma.** Bir şeyi saklamadan önce ZeroStack, diğerlerinin yanında istek kaynağını (Origin), ziyaretçi ve site başına hız sınırlarını, tuzak alanını, token imzasını ve yaşını (en fazla 24 saat) ve token'ın daha önce kullanılıp kullanılmadığını kontrol eder. Token tıklama anında değil sayfa açıldığında alınır (sonraki token da her gönderimden sonra hazırlanır); böylece formu dolduran bir kişi otomatik gönderici sanılmaz. Doldurulmuş tuzak alanı normal başarı yanıtını alır ama hiçbir şey saklanmaz. Çok fazla istek 429 döner; yardımcı hata mesajını gösterir, ziyaretçi daha sonra yeniden deneyebilir. Ayrıntılar [Sınırlar ve karantina](#sınırlar-ve-karantina) bölümünde.
3. **Saklama.** Mesajlar ayrı bir veritabanında (`control/forms.db`) tutulur; panelin veritabanında ve yedeklerde değildir. Mesaj alanları kurulumun gizli anahtarıyla şifrelenir. Ziyaretçinin IP adresi yalnızca sayım ve hız sınırları için kullanılır: her gün değişen bir anahtarla HMAC olarak saklanır, bir kişiyi bulmak için işe yaramaz. Mesaj metni günlüklere, denetim kaydına veya hata mesajlarına hiç yazılmaz.
4. **Gönderme.** Arka plandaki bir döngü sırası gelen mesajları alır ve panelin posta hizmeti (SMTP veya Resend, yedeğiyle) üzerinden gönderir; gönderen panelin kendi adresidir ve site adı görünür. Alıcılar yalnızca sitenin ayarlarından gelir; ziyaretçiye kopya gitmez ve bir alandan üretilen `Reply-To` başlığı yoktur — ziyaretçinin e-posta adresi hiçbir posta başlığına konmaz. Mesaj metni düz metindir ve kaçışlanmış HTML sürümü vardır; bağlantılar metin olarak gösterilir ve karantinadaki mesajlarda tıklanabilir değildir.
5. **Sınırlar.** Bir site 3 mektupluk bir kovayla başlar; bu kova `mails_per_hour` ayarıyla (varsayılan 10, aralık 1–60) dolar. Bekleyen her şey tek bir mektupla birlikte gider, en fazla 20 mesaj veya 100 KB. Böylece bir ani yük en fazla `mails_per_hour` mektuba dönüşür ve kabul edilen hiçbir mesaj kaybolmaz. Tüm siteler için ortak bir sınır vardır (saatte 60 ve günde 500; panelde E-posta altında ayarlanır); %20'si hatırlatmalar ve bildirimler için ayrılır ve onlar her zaman önce gider.
6. **Saklama süresi.** Sitenin `retention_days` ayarı `0`, `7`, `30` veya `90` değerlerini alır (varsayılan 30). `0` ise metin mesaj gönderilir gönderilmez silinir. Aksi halde o kadar gün sonra silinir. Bekleyen ve başarısız mesajlar gönderilebilmeleri için en az 7 gün saklanır. Bir site en fazla 200 mesaj ve 2 MB, tüm kurulum 100 MB tutabilir. Bir sınıra ulaşıldığında önce en eski **gönderilmiş** mesajlar kaldırılır; hâlâ yer yoksa yeni gönderimler reddedilir — ziyaretçi hata mesajını görür, bu yüzden formun yanında bir telefon numarası veya e-posta adresi göstermeyi düşünün.
7. **Deneme sürecindeki güncellemeler.** Bir güncelleme deneme sürecindeyken hiçbir şey gönderilmez; mesajlar bekler ve deneme bittiğinde gider.

### Sınırlar ve karantina

Form dinleyicisi kötüye kullanım altında düşük maliyetli kalacak şekilde tasarlanmıştır. İstekler ziyaretçi adresi başına (aynı anda 20, sonra 10 saniyede 1) ve site başına (aynı anda 60, sonra saniyede 1) sınırlanır; sınır aşılırsa `Retry-After` ile 429 döner. Bir ziyaretçi aynı anda 3 mesaj bırakabilir, sonra 5 dakikada 1 mesaj ve günde en fazla 10 mesaj; bu sınır da aşılırsa 429 döner.

Şüpheli görünen bir mesaj atılmaz ve ziyaretçiye farklı bir yanıt verilmez. **Karantinaya** alınır ve ziyaretçi teslim edilmiş bir mesajdakiyle aynı başarı mesajını görür. Yanıt hangi kontrolün mesajı tuttuğunu hiçbir zaman söylemez. Nedenler şunlardır:

- geçerli token yok (JavaScript kapalı, yardımcı veya token isteği engellenmiş, sayfa sitenin alan adı dışında açılmış ya da token 24 saatten eski);
- token verildikten sonraki 2 saniye içinde gönderilmiş (token sayfa açıldığında verilir);
- 3'ten fazla bağlantı içeriyor;
- aynı metin bir günde üç kez gönderilmiş;
- site bir günde 50'den fazla mesaj almış.

Yalnızca doldurulmuş tuzak alanı sessizce atılır; geri kalan her şey saklanır. Bir sitenin karantinası bir saatte 20 mesaja ulaşırsa panel siteyi işaretler ve yöneticiye günde bir kez haber verilir. Karantinadaki mesajları panelden inceleyin: bağlantıları tıklanabilir değil metindir ve mesajı gönderebilir veya silebilirsiniz.

## 7. Hiçbir şey ulaşmıyorsa

Sırayla şu adımları izleyin:

1. **Panele bakın.** Sitenin form ayarlarını açın ve durum satırını okuyun: `off`, `ready`, `no_mail`, `no_recipient` veya `no_route`. Formlar kapalıysa açın. Alıcı yoksa sitenin sahibinin e-posta adresini girin veya alıcı ekleyin. Posta yapılandırılmamışsa E-posta altından bir posta hizmeti kurun. Sonra **Mesajlar** bölümüne bakın: teslim edilen, bekleyen, teslim edilemeyen ve karantina ayrı listelenir; süzgeçler ve sayfalar vardır. Tüm yolu denemek için **Deneme mesajı gönder**'i kullanın.
2. **Uç noktaları dışarıdan kontrol edin.** Formları açık etkin bir site için şu istekler başarılı olmalıdır:

   ```sh
   curl -i https://example.com/_zerostack/form-helper.js
   curl -i https://example.com/_zerostack/form/token
   ```

   Yardımcı `200` ile JavaScript ve `Cache-Control: public, max-age=3600` döner; token `200` ile `{"token":"v1....","turnstile":"..."}` gibi JSON ve no-store döner. `404`, alan adının formları açık etkin bir siteye bağlı olmadığını veya proxy'nin `/_zerostack/*` isteklerini form dinleyicisine göndermediğini gösterir. `429`, istek hız sınırının etkin olduğu anlamına gelir; birkaç saniye bekleyin.
3. **Mesajı panelde açın.** Bekliyorsa posta kovası veya genel posta sınırı onu tutuyordur; gönderilecektir, birden fazla varsa diğerleriyle birlikte tek mektupta gider. Güncelleme deneme sürecindeyse gönderim deneme bitene kadar bekler. Teslim edilemediyse panelde son hataya bakın; mesajlar 1, 5, 30 dakika, sonra 2, 12 ve 24 saat arayla yeniden denenir, sonra **Yeniden gönder** düğmesiyle başarısız işaretlenir. Mesaj posta hizmetine verildikten sonra zaman aşımına uğrayan sonuç kendiliğinden yinelenmez — **Yeniden gönder**'i kullanmadan önce posta hizmetine sorun.
4. **Karantinadaysa** nedeni [Sınırlar ve karantina](#sınırlar-ve-karantina) bölümüyle karşılaştırın. Sık nedenler: JavaScript kapalı veya engelli; sitenin CSP'si `'self'` script'lerine veya bağlantılarına izin vermiyor; tarayıcı sitenin başka bir alan adındaki kopyasında veya bir dosyadan açılmış; ziyaretçi üçten fazla bağlantı yapıştırmış; ya da aynı metin tekrar tekrar gönderilmiş. Mesaj gerçekse panelden inceleyip gönderin.
5. **Turnstile sorunları.** Panelde site anahtarını ve gizli anahtarı kontrol edin ve testini çalıştırın. `script-src` ve `frame-src` içinde `https://challenges.cloudflare.com` adresine izin verin; doğrulamayı engelleyen izleme engelleyicilerini veya gizlilik eklentilerini kapatıp yeniden deneyin. Cloudflare'e ulaşılamazsa mesajlar kaybolmak yerine karantinaya alınır.
6. **Posta sorunları.** Panelde posta hizmeti bilgilerini ve gönderen alan adını doğrulayın; alıcının spam klasörüne bakın. Alıcı listesi yalnızca sitenin ayarlarından gelir ve ziyaretçiye kopya gitmez; ziyaretçiye yanıt vermek isterseniz mesajı kendiniz iletin. Gönderen adı olarak formdan bir alanın değil site adının kullanıldığına dikkat edin.
7. **Sitenin kendi JavaScript'i olmadan deneyin.** Formu gizli bir pencerede açın veya JavaScript kapalı bir tarayıcıyla gönderin. JavaScript kapalıyken teşekkür sayfasına (veya ZeroStack sayfasına) 303 yönlendirmesi almalı ve mesaj karantinada görünmelidir — hiçbir şey olmuyorsa formun `action="/_zerostack/form"` ve `method="post"` niteliklerini ve proxy yolunu kontrol edin.
