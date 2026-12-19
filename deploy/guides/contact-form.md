# A contact form that sends e-mail

**The short way:** open the site in the panel, *Forms and e-mail*. *Connect forms* finds the forms that lead nowhere, shows
the change and publishes it. If the pages have no form it can connect, *Add manually* comes first and gives the short code
below to copy. By hand it takes two additions.

## 1. Switch it on

In the panel, *Forms and e-mail* of the site: open *Receive messages* and tick *Send the site's form messages by e-mail*.
Messages go to the owner of the site, or to up to five addresses that you enter instead. The panel needs an e-mail
service (*Settings > E-mail*).

## 2. Two additions to the page

```html
<form data-zerostack-form action="/_zerostack/form" method="post" accept-charset="utf-8">
  <label>Name <input name="name" required></label>
  <label>E-mail <input name="email" type="email" required></label>
  <label>Message <textarea name="message" required></textarea></label>
  <button>Send</button>
  <p data-form-status></p>
</form>
<script src="/_zerostack/form-helper.js" defer></script>
```

Use any fields you like; each needs a `name`, which appears as the label in the e-mail. The first letter is shown in
capitals (`first_name` becomes `First name`; in Turkish `iletisim` becomes `İletisim`). Files cannot be sent.

## 3. Try it

Press *Send a test message* in the panel, then fill in the form on the site.

## Change what the visitor sees

| On the `<form>` | |
|---|---|
| `data-success="Thank you!"` | text after sending |
| `data-error="Please call us: …"` | text when it did not work; what was typed stays |
| `data-redirect="/thanks.html"` | page to open after sending |

The text appears in the element with `data-form-status`, or after the form. It has no style of its own. The site's own checks
run first. For your own script the form fires `zerostack:sent` and `zerostack:failed`.

## When nothing arrives

1. *Forms and e-mail > Messages* shows every message. The *Show* filter above the list has *Sent*, *Waiting*, *Not delivered*
   and *Held back*. Held back does not mean lost: open it, see the reason and send it.
2. The line at the top of *Forms and e-mail* says what is missing, such as the owner's address or an e-mail service.
3. `https://your-site/_zerostack/form-helper.js` must show a script. If it does not, forms are off or your web server does not
   send `/_zerostack/` to ZeroStack.
4. Look into the spam folder of the receiver.

## Good to know

- Without JavaScript the form works too, but its messages show as *Held back* for you to look at.
- Messages that come quickly one after the other arrive together in one e-mail.
- Messages are stored encrypted until they are sent and deleted after the time set for the site. They are not in the backups.
- A page with a Content-Security-Policy needs `script-src 'self'; connect-src 'self'; form-action 'self'`, and with Turnstile also
  `https://challenges.cloudflare.com` in `script-src` and `frame-src`.
