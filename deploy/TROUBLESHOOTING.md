# Troubleshooting

What you see, why it happens and what to do. Quoted panel texts are the English ones; the
[Turkish page](TROUBLESHOOTING.tr.md) quotes the Turkish ones. Most fixes are in the panel. Where
a command is needed, run it in the folder that has `compose.yml` and `.env` (after `deploy/install.sh` that is
`/opt/zerostack`). The commands are for Docker Compose; without Docker see [systemd](systemd/README.md). Everything else about running ZeroStack: [OPERATIONS.md](OPERATIONS.md).

| What you see | |
|---|---|
| No "What's new" after the update from v0.2.0 | [Fix](#whats-new-missing) |
| "The update did not finish." and the old version runs again | [Fix](#update-rolled-back) |
| Settings > Update shows a command instead of an update button | [Fix](#update-shows-command) |
| "Too many attempts." at sign-in | [Fix](#too-many-attempts) |
| Stored passwords and keys "cannot be read" | [Fix](#saved-with-another-key) |
| "There is no SSL certificate for this domain yet." | [Fix](#no-certificate) |
| `curl` on the server gets a Cloudflare challenge page | [Fix](#cloudflare-challenge) |
| "431 Request Header Fields Too Large" | [Fix](#error-431) |
| The panel does not open, the sites do | [Fix](#panel-down) |

<a id="whats-new-missing"></a>
## No "What's new" after the update from v0.2.0

**Symptom.** The update from v0.2.0 finished, but the "What's new" list of the new version does not open.

**Cause.** The browser still runs the panel of v0.2.0, which does not load the new one by itself. Later versions do.

**Fix.** Reload the page once.

<a id="update-rolled-back"></a>
## The update did not finish

**Symptom.** "The update did not finish." and "The previous version v0.2.0 is running again; sites stayed online."
Later Settings > Update says: "Version v0.2.1 did not start before and is not offered again. Wait for a newer release."

**Cause.** The new version did not pass its test of up to two minutes after the restart. ZeroStack went back to the old
version and to the database as it was before the update. Changes made in the panel during the test are lost.

**Fix.** Nothing has to be repaired and there is nothing to run. Wait for the next release; Settings > Update offers it as
usual.

<a id="update-shows-command"></a>
## Settings > Update shows a command instead of an update button

**Symptom.** "This installation updates by changing the pinned image digest and recreating the containers. Run this on
the server:"

**Cause.** `ZEROSTACK_UPDATE_MODE=image` is set in `.env`: the panel only tells you about new versions.

**Fix.** Run the command shown there. To update from the panel instead, set `ZEROSTACK_UPDATE_MODE=in-app` in `.env`,
then:

```sh
docker compose up -d control
```

<a id="too-many-attempts"></a>
## Too many attempts at sign-in

**Symptom.** "Too many attempts. Try again in 60 seconds."

**Cause.** Five wrong passwords came from your address, or twenty from its range. The wait grows up to an hour. When
the panel's address goes through a CDN such as Cloudflare's proxy, all its visitors can count as one address.

**Fix.** Wait until the time shown is over, then sign in. If you forgot the password, set a new one on the server; that
ends every wait and signs out everyone:

```sh
docker compose exec control zerostack admin reset-password
```

Behind a CDN, also add its address ranges to `ZEROSTACK_TRUSTED_PROXIES`; see
[Forgotten password](OPERATIONS.md#forgotten-password).

<a id="saved-with-another-key"></a>
## Stored passwords and keys cannot be read

**Symptom.** On the overview: "3 stored passwords and keys were saved with another key and cannot be read. Enter them
again."

**Cause.** `ZEROSTACK_SECRET_KEY` in `.env` is not the key they were stored with.

**Fix.** Settings > Security lists them; enter each one again where it is set.

If there are many and you still have the old key, put it back into `.env` instead and run the command below. What you
entered with the other key since then has to be entered again.

```sh
docker compose up -d
```

To change the key without losing anything, use [`admin rotate-key`](OPERATIONS.md#changing-the-secret-key).

<a id="no-certificate"></a>
## A domain has no SSL certificate

**Symptom.** In the site's "Domains and SSL": "There is no SSL certificate for this domain yet. This is normal for a
few minutes after DNS starts pointing here."

**Cause.** Most often the domain's DNS does not point to this server yet, or only since a moment ago.

**Fix.** Compare the domain's DNS record with the one the panel shows, wait a few minutes and select "Check now". If
it stays, open Settings > Server > "Open the setup steps": it checks the web server.

<a id="cloudflare-challenge"></a>
## `curl` on the server gets a Cloudflare challenge page

**Symptom.** The site opens in a browser, but `curl https://www.example.com/` on the server itself gets a page titled
"Just a moment...".

**Cause.** The domain goes through Cloudflare's proxy, and its bot protection asks the server's request for a browser
check. The answer comes from Cloudflare, not from ZeroStack.

**Fix.** Ask the web server on this machine directly. `-k` accepts a Cloudflare origin certificate, which only
Cloudflare trusts:

```sh
curl -kI --resolve www.example.com:443:127.0.0.1 https://www.example.com/
```

<a id="error-431"></a>
## 431 Request Header Fields Too Large

**Symptom.** The panel answers "431 Request Header Fields Too Large".

**Cause.** The browser sends too many cookies. A previewed site can set cookies for the whole domain that the panel
and the preview address share.

**Fix.** Delete the cookies of that domain in the browser's site settings and reload. To rule it out, set
`ZEROSTACK_PREVIEW_HOST` in `.env` to a name under another registered domain, with its DNS record and certificate, then:

```sh
docker compose up -d
```

<a id="panel-down"></a>
## The panel does not open, the sites do

**Symptom.** The panel's address does not answer, but the sites stay online.

**Cause.** The sites are served by `origin`, which needs neither the panel nor its database. Only `control` is down.

**Fix.**

```sh
docker compose ps                         # both must be "healthy"
docker compose logs --tail 100 control
docker compose restart control
```

If it does not start after an update, go [back to the version before](OPERATIONS.md#updates).
