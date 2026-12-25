# Troubleshooting

What you see, why it happens and what to do. Quoted panel texts are the English ones; the
[Turkish page](TROUBLESHOOTING.tr.md) quotes the Turkish ones. Run the commands in the folder that has
`compose.yml` and `.env` (after `deploy/install.sh` that is `/opt/zerostack`). They are for Docker Compose; without
Docker see [systemd](systemd/README.md). Everything else about running ZeroStack: [OPERATIONS.md](OPERATIONS.md).

| What you see | |
|---|---|
| Settings > Update says the image is still an older version | [Fix](#image-still-old) |
| No "What's new" after the update from v0.2.0 | [Fix](#whats-new-missing) |
| "The update did not finish." and the old version runs again | [Fix](#update-rolled-back) |
| Settings > Update shows a command instead of an update button | [Fix](#update-shows-command) |
| "Too many attempts." at sign-in | [Fix](#too-many-attempts) |
| Stored passwords and keys "cannot be read" | [Fix](#saved-with-another-key) |
| "There is no SSL certificate for this domain yet." | [Fix](#no-certificate) |
| `curl` on the server gets a Cloudflare challenge page | [Fix](#cloudflare-challenge) |
| "431 Request Header Fields Too Large" | [Fix](#error-431) |
| The panel does not open, the sites do | [Fix](#panel-down) |

<a id="image-still-old"></a>
## The image is still an older version

**Symptom.** After an update from the panel, Settings > Update shows: "The image/base binary is still v0.2.0; the panel
is running v0.2.1 from an in-app update. Update the image too so admin commands such as rollback use the current
release."

**Cause.** This is how updates from the panel work: the new release is installed in the data folder, under
`releases/`, and `ZEROSTACK_IMAGE` in `.env` keeps pointing to the image you installed. The sites are not affected. The
message comes back after every update from the panel, until the image is updated too.

**Fix.** Set `TAG` to the version the panel runs now (Settings > Update > Version), then:

```sh
TAG=vX.Y.Z
digest=$(curl -fsSL --proto '=https' --proto-redir '=https' "https://github.com/badursun/zerostack-hosting-panel/releases/download/$TAG/IMAGE_DIGEST")
case "$digest" in sha256:*) ;; *) echo "invalid IMAGE_DIGEST" >&2; exit 1 ;; esac
hex=${digest#sha256:}
case "$hex" in ""|*[!0-9a-f]*) echo "invalid IMAGE_DIGEST" >&2; exit 1 ;; esac
[ "${#hex}" -eq 64 ] || { echo "invalid IMAGE_DIGEST" >&2; exit 1; }
cp .env .env.bak
sed -i "s|^ZEROSTACK_IMAGE=.*|ZEROSTACK_IMAGE=ghcr.io/badursun/zerostack@$digest|" .env
docker compose pull control origin
docker compose up -d control origin
```

The last command recreates both containers, so the panel and the sites are away for a moment.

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

**Fix.** Nothing has to be repaired. The log says why it failed; the next release is offered as usual.

```sh
docker compose logs --tail 100 control
```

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

**Fix.** Wait, or set a new password. That ends every wait and signs out everyone:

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

**Fix.** If you still have the old key, put it back into `.env` and run:

```sh
docker compose up -d
```

What you entered since then with the other key has to be entered again. If the old key is lost, enter the marked ones
again; Settings > Security lists which ones. To change the key without losing anything, use
[`admin rotate-key`](OPERATIONS.md#changing-the-secret-key).

<a id="no-certificate"></a>
## A domain has no SSL certificate

**Symptom.** In the site's "Domains and SSL": "There is no SSL certificate for this domain yet. This is normal for a
few minutes after DNS starts pointing here."

**Cause.** Most often the domain's DNS does not point to this server yet, or only since a moment ago.

**Fix.** Compare the domain's DNS record with the one the panel shows, wait a few minutes and select "Check now". If
it stays, the log says what went wrong:

```sh
docker compose logs --tail 100 control
```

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
