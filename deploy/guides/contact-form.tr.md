# E-posta gönderen iletişim formu

**Kısa yol:** Panelde siteyi açın, *Formlar ve e-posta > Formları bağla* deyin. Hiçbir yere gitmeyen formları bulur,
değişikliği gösterir ve yayınlar. Elle yapmak isterseniz iki ekleme yeter.

## 1. Açın

Panelde sitenin *Formlar ve e-posta* bölümünden formları açın. Mesajlar site sahibine ya da onun yerine
yazacağınız en fazla beş adrese gider. Panelde bir e-posta servisi kurulu olmalı (*Ayarlar > E-posta*).

## 2. Sayfaya iki ekleme

```html
<form data-zerostack-form action="/_zerostack/form" method="post" accept-charset="utf-8">
  <label>Ad <input name="ad" required></label>
  <label>E-posta <input name="email" type="email" required></label>
  <label>Mesaj <textarea name="mesaj" required></textarea></label>
  <button>Gönder</button>
  <p data-form-status></p>
</form>
<script src="/_zerostack/form-helper.js" defer></script>
```

İstediğiniz alanları kullanabilirsiniz. Her alanın bir `name` değeri olmalı; e-postada bu adla görünür. Dosya gönderilemez.

## 3. Deneyin

Panelde *Deneme mesajı gönder* deyin, sonra sitedeki formu doldurun.

## Ziyaretçinin gördüğünü değiştirin

| `<form>` üzerinde | |
|---|---|
| `data-success="Teşekkürler!"` | gönderince çıkan yazı |
| `data-error="Lütfen bizi arayın: …"` | gönderilemeyince çıkan yazı; yazılanlar silinmez |
| `data-redirect="/tesekkurler.html"` | gönderince açılacak sayfa |

Yazı `data-form-status` olan öğede, yoksa formun altında çıkar. Kendi stili yoktur. Önce sitenin kendi denetimleri çalışır.
Kendi betiğiniz için form `zerostack:sent` ve `zerostack:failed` olaylarını bildirir.

## E-posta gelmiyorsa

1. *Formlar ve e-posta > Mesajlar* bütün mesajları gösterir: bekleyen, giden, nedeniyle birlikte gitmeyen ve şüpheli diye
   bekletilen. Bekletilen mesaj kaybolmaz; bakıp gönderebilirsiniz.
2. *Formlar ve e-posta* bölümünün en üst satırı neyin eksik olduğunu söyler: sahibin adresi ya da e-posta servisi gibi.
3. `https://siteniz/_zerostack/form-helper.js` adresinde bir betik görünmeli. Görünmüyorsa formlar kapalıdır ya da web
   sunucunuz `/_zerostack/` yolunu ZeroStack'e vermiyordur.
4. Alıcının istenmeyen posta klasörüne bakın.

## Bilmekte yarar var

- Form JavaScript kapalıyken de çalışır, ama mesajları sizin bakmanız için bekletilir.
- Arka arkaya hızlı gelen mesajlar tek e-postada birlikte gelir.
- Mesajlar gönderilene kadar şifreli saklanır, site için seçtiğiniz süre dolunca silinir. Yedeklere girmezler.
- Content-Security-Policy kullanan sayfada `script-src 'self'; connect-src 'self'; form-action 'self'` gerekir; Turnstile
  açıksa `script-src` ve `frame-src` içine `https://challenges.cloudflare.com` da eklenir.
