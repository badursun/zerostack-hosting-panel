# Contact forms

ZeroStack can receive messages from a contact form on a site and send them by e-mail to the site's recipients. This guide shows how to add a form, change its options and styling, turn on Turnstile, and what happens to the data.

## Before you start

- The site is active and its host is served through ZeroStack.
- Forms are switched on for the site in the panel, and at least one recipient is set. By default the recipient is the site owner's e-mail address; up to five recipients can be added.
- A mail service is configured in the panel, and the site's forms show **ready**. When forms are off for the site, or the host belongs to no active site, every `/_zerostack/*` address returns 404.
- The proxy in front of the site sends `/_zerostack/*` to the ZeroStack forms listener. The installer and the update procedure set this up; if you use a proxy of your own, route `/_zerostack/*` the same way as the site's other paths.

## 1. Copy and paste

Put this form on any page of the site:

```html
<form data-zerostack-form action="/_zerostack/form" method="post">
  <label for="name">Name</label>
  <input id="name" name="name" autocomplete="name" required>

  <label for="email">E-mail</label>
  <input id="email" name="email" type="email" autocomplete="email" required>

  <label for="message">Message</label>
  <textarea id="message" name="message" rows="5" required></textarea>

  <button type="submit">Send message</button>
  <p data-form-status></p>
</form>

<script src="/_zerostack/form-helper.js" defer></script>
```

- `data-zerostack-form` marks the form the helper should handle. You can put several marked forms on one page; one script tag is enough.
- `action="/_zerostack/form"` and `method="post"` are the fallback for visitors without JavaScript. With JavaScript, the helper takes over the submit and sends the form without reloading the page.
- Give every field a `name`. Fields are sent as ordinary form fields; files are not accepted, so do not add `<input type="file">` to this form.
- Do not use the names `_zs_token`, `_zs_trap`, `_zs_page` or `cf-turnstile-response` for your own fields. The helper and the server use them.
- The form's own HTML validation (for example `required` and `type="email"`) and any site validation run first. The helper stops when the site has already cancelled the submit.

### Without JavaScript

The browser posts the form fields directly to `/_zerostack/form`. The server answers with a 303 redirect to the site's thank-you page (`thanks_path` in the forms settings), or to a small ZeroStack page in the language of the site when no page is set. Set `thanks_path` to a page that exists on the site.

A submission without JavaScript carries no token. The server accepts it but holds it in **quarantine** for review instead of sending it immediately; see [What happens to the data](#6-what-happens-to-the-data). If you need messages to go out without review, ask visitors to enable JavaScript. If Turnstile is on, a browser without JavaScript cannot complete the challenge.

## 2. Options

Options are attributes on the `<form data-zerostack-form>` element:

| Attribute | Default | Meaning |
| --- | --- | --- |
| `data-success` | Text from the page language | Message shown after a successful send. |
| `data-error` | Text from the page language | Message shown when sending fails. The typed text stays in the fields. |
| `data-redirect` | none | URL to open after a successful send, for example `/thanks/`. When empty or absent, the success message stays on the page. |

Message target:

- If the form, its parent or the document contains an element with `data-form-status`, the helper writes the message into the first such element. Add `role="status"` yourself or let the helper add it if missing.
- If no such element exists, the helper inserts `<p data-zerostack-status="" role="status"></p>` right after the form and writes the message there. You can style this element with CSS.

Default texts are selected by the page language (`<html lang="...">`):

| Language | Success | Failure |
| --- | --- | --- |
| English (default) | Thank you. Your message has been sent. | Your message could not be sent. Please try again. |
| Turkish (`lang="tr"` or `lang="tr-..."`) | Teşekkürler. Mesajınız gönderildi. | Mesajınız gönderilemedi. Lütfen yeniden deneyin. |

### Events

The helper fires bubbling events on the form:

| Event | `event.detail` | When |
| --- | --- | --- |
| `zerostack:sent` | `{ response }` — the server's JSON answer | The message was accepted and sent. |
| `zerostack:failed` | `{ code }` — an error code such as `form.invalid` or `form.unavailable` | Sending failed. |

Use them for your own interface. For example, clear the form after a successful send:

```html
<script>
  document.querySelectorAll('[data-zerostack-form]').forEach(function (form) {
    form.addEventListener('zerostack:sent', function () {
      form.reset()
    })
  })
</script>
```

The helper does not clear fields by itself — on success or on failure. If you use your own script, add it with `defer` after the helper or listen for the events as above.

## 3. Own styling

The helper adds no stylesheet, no inline `style` attribute and no injected CSS. Your page styles every visible element:

- Style your inputs, labels, button and status text as usual.
- The auto-created status element can be targeted with `[data-zerostack-status]`, or use your own `[data-form-status]` element.
- While a send is in flight, the helper disables the form's submit buttons and sets them back afterwards. The button has the native `disabled` state, so `button:disabled` is enough for a busy style. A second click during the request is ignored.
- If Turnstile is on, the helper adds a container `<div data-zerostack-turnstile>` inside the form when you do not provide one. Put your own `<div data-zerostack-turnstile></div>` in the form if you want to choose where the widget appears.

## 4. Content Security Policy

The helper is a static script served by the site at `/_zerostack/form-helper.js`. It contains no `eval`, no inline styles and no `unsafe-inline` requirement. It works under a strict CSP such as:

```http
Content-Security-Policy: script-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'self'
```

What the policy needs to allow:

- `script-src 'self'` — loading the helper.
- `connect-src 'self'` — fetching the token from `/_zerostack/form/token` and posting the message to `/_zerostack/form`.
- `form-action 'self'` — the native form post used when JavaScript is off.

If the site uses Turnstile, allow Cloudflare's script and frame as well:

```http
Content-Security-Policy: script-src 'self' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; connect-src 'self'; form-action 'self'; base-uri 'self'
```

When the site has no Turnstile key, the helper makes no request to `challenges.cloudflare.com`. If your CSP blocks the helper or the token request, the page's submit behaves as if JavaScript were off (or the helper shows its failure message), and the message does not arrive as a normal send.

## 5. Turnstile

Turnstile is optional bot protection on top of the built-in limits. Turn it on in the site's forms settings:

1. Open the site's forms settings in the panel and choose Turnstile.
2. With a connected Cloudflare account, use the panel's one-click setup. Otherwise open the link shown by the panel, create a Turnstile widget for the site's host names, and paste the **site key** and **secret key**.
3. Save and use the panel's test. The secret is checked with Cloudflare and the panel says whether it works.

How the form behaves when Turnstile is on:

- The token answer from ZeroStack contains the site key. Only then does the helper load `https://challenges.cloudflare.com/turnstile/v0/api.js` and show the widget inside the form. With no key, no Cloudflare request is made at all.
- The widget must be able to load. Ad blockers, privacy extensions or a CSP that does not allow `challenges.cloudflare.com` prevent the challenge, and the visitor sees the error message.
- The widget token is single-use. The helper gets a fresh one before the next send after a successful or failed attempt, including the automatic retry after a refused form token.
- The server checks the token with Cloudflare (5 second limit). A wrong token returns `form.challenge`; if Cloudflare cannot be reached, the message is held in quarantine.
- Without JavaScript the widget cannot run, so a submission cannot complete Turnstile.

Switching Turnstile off keeps the stored keys, so you can turn it back on without entering them again.

## 6. What happens to the data

1. **Send.** When the page opens, the helper asks for a single-use token from `/_zerostack/form/token`. The visitor's browser sends the fields with `POST` to `/_zerostack/form` on the site's own host, over the same scheme as the page (use HTTPS for the site). On submit the helper adds the reserved fields: the token, the page path (only the path, without the query string) and an empty honeypot field. If Turnstile is on, it adds the widget token too. If the server refuses the token (it was used, is older than 24 hours or predates a restart), the refusal answer carries the next token and the helper retries the send once on its own; if the answer has no token, the helper fetches one and tries once.
2. **Protection.** Before storing anything, ZeroStack checks, among other things, the request origin, rate limits per visitor and per site, the honeypot field, token signature and age (at most 24 hours) and whether the token was already used. A token is fetched when the page opens (and the next one is prepared after each send), not at the moment of the click, so a person filling in the form is not mistaken for an automated sender. A filled honeypot gets the normal success answer but nothing is stored. Too many requests answer 429; the helper shows the error message, and the visitor can try again later. Details are in [Limits and quarantine](#limits-and-quarantine).
3. **Storage.** Messages live in a separate database (`control/forms.db`), not in the panel's database and not in backups. The message fields are encrypted with the installation's secret key. The visitor's IP address is used only for counting and rate limits: it is stored as an HMAC with a key that changes every day, which is useless for finding a person. Message text is never written to logs, the audit log or error messages.
4. **Sending.** A background loop takes due messages and sends them through the panel's mail service (SMTP or Resend, with the fallback), from the panel's own address with the site's name. Recipients come only from the site's settings; the visitor gets no copy, and there is no `Reply-To` header made from a field — the visitor's e-mail address is never put into a mail header. The message text is plain text, with an escaped HTML version; links are shown as text and are not clickable in quarantined messages.
5. **Limits.** A site starts with a bucket of 3 mails, refilled by its `mails_per_hour` setting (default 10, range 1–60). Everything that waits goes out together in one mail, up to 20 messages or 100 KB. A burst therefore turns into at most `mails_per_hour` mails, and no accepted message is lost. Across all sites there is a global limit (60 an hour and 500 a day, configured under E-mail in the panel); 20 % stays reserved for reminders and notices, which always go first.
6. **Retention.** The site's `retention_days` setting is `0`, `7`, `30` or `90` (default 30). With `0`, the text is deleted as soon as the message is sent. Otherwise it is deleted after that many days. Waiting and failed messages are kept for at least 7 days so they can still be sent. A site can hold at most 200 messages and 2 MB; the whole installation can hold 100 MB. When a limit is reached, the oldest **sent** messages are removed first, and if there is still no room, new submissions are refused — the visitor sees the error message, so consider showing a phone number or e-mail address next to the form.
7. **Updates on trial.** While an update is on trial, nothing is sent; messages wait and go out after the trial ends.

### Limits and quarantine

The forms listener is meant to stay cheap under abuse. Requests are limited per visitor address (20 at once, then 1 every 10 seconds) and per site (60 at once, then 1 a second); over the limit the answer is 429 with `Retry-After`. A visitor can leave 3 messages at once, then 1 every 5 minutes and at most 10 a day; over that limit the answer is also 429.

A message that looks suspicious is not thrown away and does not get a different answer. It goes to **quarantine**, and the visitor sees the same success message as for a delivered message. The answer never says which check held it back. The reasons are:

- no valid token (JavaScript is off, the helper or token request is blocked, the page is opened without the site's host, or the token is older than 24 hours);
- it was sent within 2 seconds after the token was handed out (the token is handed out when the page opens);
- it contains more than 3 links;
- the same text was sent three times in one day;
- the site received more than 50 messages in one day.

Only a filled honeypot field is discarded silently; everything else is stored. When a site's quarantine gets 20 messages in an hour, the panel marks the site and the administrator is told once a day. Review quarantined messages in the panel: their links are text, not clickable, and you can send a quarantined message or delete it.

## 7. When nothing arrives

Work through these steps in order:

1. **Check the panel.** Open the site's forms settings and read the state line: `off`, `ready`, `no_mail`, `no_recipient` or `no_route`. If forms are off, turn them on. If there is no recipient, set the owner's e-mail address or add recipients. If mail is not configured, set up a mail service under E-mail. Then look at **Messages**: delivered, waiting, not delivered and quarantine are listed separately, with filters and pages. Use **Send a test message** to check the whole way.
2. **Check the endpoints from outside.** These requests should succeed for an active site with forms on:

   ```sh
   curl -i https://example.com/_zerostack/form-helper.js
   curl -i https://example.com/_zerostack/form/token
   ```

   The helper answers `200` with JavaScript and `Cache-Control: public, max-age=3600`; the token answers `200` with JSON like `{"token":"v1....","turnstile":"..."}` and no-store. A `404` means the host is not mapped to an active site with forms on, or the proxy does not send `/_zerostack/*` to the forms listener. A `429` means the request rate limit is active; wait a few seconds.
3. **Open the message in the panel.** If it is waiting, the mail bucket or the global mail limit is holding it; it will go out, together with other messages if there are several. If the update is on trial, sending waits until the trial ends. If it is not delivered, check the last error in the panel; messages are retried after 1, 5, 30 minutes, then 2, 12 and 24 hours, and then marked failed with a **Send again** action. An outcome that timed out after the message was handed to the mail service is not retried by itself — check with the mail service before using **Send again**.
4. **If it is in quarantine,** match the reason in [Limits and quarantine](#limits-and-quarantine). Common causes: JavaScript is off or blocked; the site's CSP does not allow `'self'` scripts or connections; the browser is on a copy of the site under another host or opened from a file; the visitor pasted more than three links; or the same text was sent repeatedly. Review the message and send it from the panel if it is genuine.
5. **Turnstile problems.** Check the site key and secret in the panel and run its test. Allow `https://challenges.cloudflare.com` in `script-src` and `frame-src`; disable tracking blockers or privacy extensions that block the challenge and try again. If Cloudflare is unreachable, messages are quarantined rather than lost.
6. **Mail problems.** Confirm the mail service credentials and sender domain in the panel, and check the recipient's spam folder. The recipient list comes only from the site's settings, and the visitor gets no copy, so forward the message yourself if you want to reply to them. Look for the site's sender name (the site name is used, not a field from the form).
7. **Test without the site's own JavaScript.** Open the form in a private window, or submit the form with JavaScript disabled. With JavaScript off you should get a 303 redirect to the thanks page (or the ZeroStack page) and the message should show in quarantine — if nothing happens at all, check the form's `action="/_zerostack/form"` and `method="post"` attributes and the proxy route.
