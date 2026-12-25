# Running ZeroStack

Commands for the day-to-day care of an installation. They are written for Docker Compose and run in the
folder that has `compose.yml` and `.env` (after `deploy/install.sh` that is `/opt/zerostack`). Without
Docker, see [systemd](systemd/README.md) and run `zerostack …` as the user `zerostack` with
`--config /etc/zerostack/zerostack.env`.

## Installed next to an existing web server

When `deploy/install.sh` ran next to a Docker-based Traefik or Caddy, the installation folder
(`/opt/zerostack` by default) and the Compose commands on this page are the same; the services are
still `control` and `origin`; their container names are `zerostack-control-1` and `zerostack-origin-1`
(`<project>-control-1` when `COMPOSE_PROJECT_NAME` is set). On the shared network they are reachable
as `zerostack-control` and `zerostack-origin` (service aliases), so another project's `control` or
`origin` container does not clash with them.

The origin's internal health and metrics listener is private: in Docker it listens on the private network (the stack's own network in standalone), and under systemd on localhost; never publish it or attach it to a shared network.

The existing proxy is not restarted or reconfigured by ZeroStack. Behind Traefik, the installer
writes the panel route to its own file `zero-panel.yml` in the watched dynamic directory; do not
rename it to start with `zerostack-` (ZeroStack manages that prefix for site routes and certificates
and removes files there that it does not own). Behind Caddy, the panel route (ID `zero-panel`) is
added through Caddy's Admin API; add the panel to your Caddyfile too, as the installer says at its end, or
the route is gone when Caddy loads that file again. `docker compose logs control`, backups, updates and rollbacks work as described below.

## What to keep in a safe place

| What | Why |
|---|---|
| `ZEROSTACK_SECRET_KEY` from `.env` | Stored secrets and the database backup can only be read with it. Nobody can recover it. |
| Address, bucket and keys of the backup storage | A new server needs them to get the backups. |

Without `ZEROSTACK_SECRET_KEY` a backup cannot be fully restored. The panel asks for a copy after the setup
(Settings > Security > Secret key) and reminds you on the overview until you confirm it.
`docker compose exec control zerostack admin key-id` prints a short ID of the key, to compare a copy
without showing the key itself.

### Changing the secret key

Do not just replace the key in `.env`: what was stored with the old one could not be read any more. Change it
with `admin rotate-key`, which encrypts every stored secret (mail, Cloudflare, backup storage, Git and Turnstile
keys, webhook secrets) and the stored form messages again under the new key:

```sh
docker compose run --rm --no-deps -T control admin gen-key > new.key   # keep this file until the end
docker compose stop control origin
docker compose run --rm --no-deps -T control admin rotate-key --dry-run < new.key
docker compose run --rm --no-deps -T control admin rotate-key < new.key
```

Then put the content of `new.key` into `.env` as `ZEROSTACK_SECRET_KEY`, start with `docker compose up -d`, copy
the new key to a safe place, confirm it in the panel and delete `new.key`. The command refuses while control is
running. It ends every session and records the change in the audit log with the IDs of both keys. If it stops
half-way, run the same command with the same new key again: what is already under the new key is skipped.

**Backups.** Restore points and archived audit months made before the change stay in the storage and open only with
the old key, whichever release wrote them (each file's own key is derived from `ZEROSTACK_SECRET_KEY`); the panel
marks them as taken with a different key, and retention removes them once three new ones exist. Take a backup right
after the change. Keep the old key as long as you may need an older restore point: on a new server it is recovered
with the old key (see **After losing the server**), and the key can be changed again afterwards.

### If the key is lost

- **The server is still there.** Sites, settings and backups in the storage stay as they are. Put a new key into
  `.env` (`admin gen-key`) and start again: the panel cannot read what was stored with the old key, so enter the
  stored passwords and keys again (mail, Cloudflare, backup storage, Git accounts, Turnstile). The overview says how many,
  Settings > Security lists them, and each affected setting is marked; the log of control names them once at start. Form messages that
  were waiting cannot be read any more. Restore points made with the old key cannot be used; take a new backup.
- **The server is gone too.** The database in the backups cannot be read without the key, so the full `restore`
  cannot bring the installation back. The site files are stored unencrypted, and the sites come back with them:
  install ZeroStack on the new server as usual (with a new key), put the storage into `.env` as in **After losing
  the server**, then run

  ```sh
  docker compose stop control origin
  docker compose run --rm --no-deps control restore --sites-only --dry-run
  docker compose run --rm --no-deps control restore --sites-only --trust-storage
  docker compose up -d
  ```

  The first command lists the sites of the newest restore point (`--snapshot ID` picks another) and changes
  nothing. Without the old key the restore point cannot be verified, so the second command needs
  `--trust-storage`: use it only with your own storage. Every site comes back with its files, name, domains, dates,
  redirects and form settings; each archive is checked against its checksum, and a site that fails does not stop
  the others (run the command again for it). Settings, the mail, Cloudflare and backup storage connections, Git
  accounts and deploy keys, Turnstile keys, form messages and the audit log are lost; set them up again in the
  panel.

## Securing the server

At its end the installer prints a few recommendations, only those that apply. It reads the firewall
(`ufw status`, `firewall-cmd --state`), the public listeners (`ss -ltn`) and the SSH settings (`sshd -T`), and
changes none of them:

- **Firewall.** Only SSH, 80 and 443 need to be reachable. With ufw: `ufw allow OpenSSH`, `ufw allow 80,443/tcp`,
  `ufw enable`. Ports that Docker publishes go around ufw's rules, so close a container's port in its own
  Compose file, or filter at your provider. Let SSH through before you turn a firewall on.
- **SSH.** Sign in with a key, then set `PasswordAuthentication no` in `/etc/ssh/sshd_config` and reload sshd.
  Keep the current session open until a new one with the key works.
- **In the panel.** Turn on two-factor sign-in (Settings → Security), copy the secret key (see above), connect
  backup storage (Settings → Backups) and install updates when the panel shows one (Settings → Update).

The panel's first steps list the same items; the panel itself cannot see the firewall or SSH from its container.

## Updates

The release installer and its `SHA256SUMS` come from the GitHub release; that GitHub release is the trust anchor for Docker installs, while the release signing key protects `release.json` for the in-app updater.

**From the panel.** Settings > Update shows a new version, what changed in it, and what will happen. It asks
for your password. ZeroStack then

1. checks the signature and the checksum of the download,
2. copies the database,
3. restarts the panel with the new version and tests it for up to two minutes.

When the new version does not work, the old one comes back by itself, with the database as it was, and the
failed version is not offered again. Changes made in the panel during that test are lost in this case.
Sites stay online all the time.

**With the image.** Set `ZEROSTACK_UPDATE_MODE=image` to be told about new versions only. The installer pins
`ZEROSTACK_IMAGE` in `.env` to the release digest, so `docker compose pull` alone does not change the image.
Update it to a release with:

```sh
TAG=v0.2.1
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

The digest is the release's `IMAGE_DIGEST` asset, over the same HTTPS release trust anchor as the installer.
`docker compose up -d` recreates the changed containers. `ZEROSTACK_UPDATE_MODE=off` makes no requests for
updates at all.

An in-app update installs a newer release under `releases/` while the container image stays as it was. Nothing
needs to be done on the server: `docker compose run control admin …` and `restore` hand over to the newest
installed release, so they run the same release as the panel. Updating the image as above is optional, for example
before moving the installation to a new server.

**Back to the version before**, also when the panel does not start. Run the commands in this order:

```sh
docker compose stop control origin
docker compose run --rm --no-deps control admin rollback
docker compose up -d
```

`docker compose up -d` alone does not restart a container that is already running, and `admin rollback` refuses
while control is still running, so stop control and origin first. The command checks both the data-directory lock
and the activity lease control refreshes in the database; `restore` refuses a running control the same way. This
undoes an update made from the panel and records the rollback in the audit log; the rolled-back version is offered
again, while a version blocked by a failed trial stays blocked. When the new version changed the structure of the
database, the command says so and needs `--restore-database`, which loses what was changed since the update.

**Images from before v0.1.0-rc.4:** `docker compose run … control admin …` starts the binary embedded in the
image. From v0.1.0-rc.4 on, `admin` and `restore` switch to the active installed release when it is newer. An image
from v0.1.0-rc.3 or earlier contains an old binary that knows neither the lock nor the activity lease and can modify
the database while control is running. On such an installation update the image first (see **With the image**), or
do not run its admin or restore commands against a running control.

## Backups

Connect the storage in Settings > Backups (Cloudflare R2, Amazon S3, MinIO and others). A backup is made every
night; the newest three restore points are kept. Single sites are restored in the panel.

**What is encrypted in the bucket.** Keep these storage details and `ZEROSTACK_SECRET_KEY` in a safe place outside
this server. Site files and the site list are stored unencrypted in backups (the site list includes the site owners'
e-mail addresses). Secrets (passwords and keys in settings) and the database backup are encrypted; they cannot be
read without `ZEROSTACK_SECRET_KEY`. Keep the bucket to yourself.

**Messages from contact forms are not in the backups.** They are personal and are deleted after the time set for the
site, which a copy elsewhere would undo. Those already sent are in the mailbox of the receiver; those still waiting or
held back are lost with the server. The settings of the forms are in the backups.

### After losing the server

Prepare the installation folder on the new server without starting it: put `compose.yml` (and `Caddyfile`
when ZeroStack has its own web server) from the matching folder in `deploy/compose/` into `/opt/zerostack`
as in [By hand](compose/standalone/README.md#by-hand). Do not run `deploy/install.sh` yet: it creates a new
key and starts control at once, so its data is no longer empty. Before the first start put the **old**
`ZEROSTACK_SECRET_KEY` and the storage into `.env`. The storage is needed there even if it was connected in
the panel before:

```ini
ZEROSTACK_PANEL_HOST=<panel address>
ZEROSTACK_PUBLIC_IPS=<the server's public address>
ZEROSTACK_SECRET_KEY=<the old key>
ZEROSTACK_S3_ENDPOINT=https://<account>.r2.cloudflarestorage.com
ZEROSTACK_S3_BUCKET=<bucket>
ZEROSTACK_S3_ACCESS_KEY=<key id>
ZEROSTACK_S3_SECRET_KEY=<secret>
```

For an existing Traefik or Caddy also keep the proxy variables of that compose example in `.env`. Then:

```sh
docker compose run --rm --no-deps control restore --list
docker compose run --rm --no-deps control restore --snapshot latest
docker compose up -d
```

The data must still be empty: `restore` refuses to overwrite a database, so if control has already been
started in this folder (for example by `deploy/install.sh`), prepare an empty installation instead. With a
key that does not belong to the restore points the command stops with `backup.wrong_key` and writes nothing;
put the old key in `.env` and run it again. The administrator, the
settings and all sites come back; then point the DNS records to the new server. Moving to another server
works the same way: make a backup in the panel first, and stop the old installation.

## Bringing many sites in at once

In the panel, pick or drop several ZIPs on **New site** (with their `.site.json` files, if the export tool made
them). Each ZIP gets a row with its name and domain filled in; taken and repeated domains are marked. **Import**
creates the sites two at a time, each with its redirects, and the panel stays running. The command below does the
same for a folder on the server, which is handier for very many or very large ZIPs.

Put one ZIP per site in a folder: either the output of the site export tool (`tools/siteexport`, a ZIP and its
`.site.json` with name, domain and the redirects from the old addresses), or ZIPs named after their domain
(`example.com.zip`). Then, with control stopped:

```sh
docker compose stop control origin
docker compose run --rm --no-deps -v "$PWD/exports:/exports:ro" control admin import-sites --dry-run /exports
docker compose run --rm --no-deps -v "$PWD/exports:/exports:ro" control admin import-sites /exports
docker compose up -d
```

Each ZIP becomes a site, published like a new site in the panel, with its redirects and an end date one year
from today. A domain that is already a site is skipped, so the command can run again after fixing a failed one.
A site whose redirects are refused (a loop, a repeated old address) is not created, the same as in the panel.
A single ZIP that holds the ZIPs works too. Control checks the domains and makes the routes when it starts.

## Forgotten password

```sh
docker compose exec control zerostack admin reset-password
```

It asks for the new password and signs out everyone. The panel can stay open meanwhile.

**Too many wrong passwords.** After five wrong passwords from one address (IPv6: one /64) that address waits,
first a minute, then longer up to an hour; after twenty from one range (IPv4 /24, IPv6 /48) the whole range waits,
except an address that signed in successfully during the last day. `reset-password` ends every wait.

**Panel behind a CDN.** When the panel's address goes through a CDN such as Cloudflare's proxy, every request
arrives from the CDN's servers. Add the CDN's address ranges to `ZEROSTACK_TRUSTED_PROXIES` (beside the local
proxy), so the limits above count the visitor's address from `X-Forwarded-For` and not the CDN's. Without this,
anyone using the same CDN servers shares your limits.

## Lost authenticator app

When two-factor sign-in is on, a recovery code (saved when it was turned on) signs in instead of the
app's code; each code works once. If the phone and the recovery codes are both lost:

```sh
docker compose exec control zerostack admin disable-2fa
```

It turns two-factor sign-in off, forgets its key and recovery codes and signs out everyone; the password
stays. Turn it on again in Settings → Security. The app's key is stored encrypted under
`ZEROSTACK_SECRET_KEY` and moves with `admin rotate-key`; after restoring with another key only a recovery
code or this command gets in.

## When something is wrong

Known symptoms and their fixes: [Troubleshooting](TROUBLESHOOTING.md) ([Türkçe](TROUBLESHOOTING.tr.md)). First look:

```sh
docker compose ps                         # both must be "healthy"
docker compose logs --tail 100 control    # panel, jobs, backups, updates
docker compose logs --tail 100 origin     # the sites
```

- **The panel is down, the sites work:** that is by design. `origin` serves what was published last and needs
  neither the panel nor the database. `docker compose restart control`.
- **The one-time code for the first sign-in:** `docker compose logs control | grep setup_code` (valid for 30
  minutes; the log line says until when). If it has expired, create the administrator directly with
  `docker compose -f /opt/zerostack/compose.yml exec control zerostack admin create`, or make a new code with
  `docker compose -f /opt/zerostack/compose.yml restart control` and read it from the logs again. A restart
  makes a new code until there is an administrator.
- **A domain has no certificate:** the site's "Domains and SSL" says what is missing. Most often its DNS does
  not point to this server yet.
- **The panel answers "431 Request Header Fields Too Large":** the browser sends too many cookies. A previewed
  site can set cookies for the whole domain (`example.com`) that the panel and the preview host share, and the
  browser then sends them to the panel too. Delete the cookies of that domain in the browser's site settings and
  reload. To rule it out, put previews under a domain of their own: set `ZEROSTACK_PREVIEW_HOST` to a name of
  another registered domain (for example `preview.example.net`, with its DNS record and certificate) and restart.
- **Everything else:** Settings > Server > "Open the setup steps" checks storage, web server, DNS and
  certificate of the panel.

## Removing ZeroStack

**Before you start.** Make sure you have a recent backup in your storage and keep `.env` (its `ZEROSTACK_SECRET_KEY`)
if you may restore. Messages from contact forms are not in the backups; messages still waiting or held back live in
the `control` volume and are lost when the volumes are deleted.

While `control` runs it writes ZeroStack's routes back. Stop it first, remove only the routes ZeroStack wrote, then
run `docker compose down`. Plain `docker compose down` keeps all data in Docker volumes. Deleting the volumes is
optional, comes last and is **irreversible**: it deletes every site, form setting and the panel, leaving only the
backups in your storage. To delete the data too, use `docker compose down -v` instead of `docker compose down` as the
last command.

The commands below run in the installation folder (`/opt/zerostack` after `deploy/install.sh`).

### On a server of its own (standalone)

ZeroStack's own Caddy runs in the same Compose project. `docker compose down` stops it together with the panel and
the sites; there is no separate proxy and no route file left behind:

```sh
docker compose down
```

### Next to an existing Traefik

```sh
docker compose stop control
docker compose run --rm --no-deps control admin remove-routes
docker compose down
```

`admin remove-routes` lists first and asks before removing; add `--yes` when there is no terminal (for example in a
script). It removes only ZeroStack's files in the watched dynamic directory (`TRAEFIK_DYNAMIC_DIR` in `.env`,
`/traefik` inside the container): `zero-panel.yml` written by `deploy/install.sh`, `zerostack-origin.yml`,
`zerostack-s_<site>.yml` and `zerostack-cert-s_<site>.yml`. Every file's router/service names and upstream are checked
before it is removed; symbolic links are not followed, paths outside the directory are never touched, and a file that
does not look like ZeroStack's is skipped and named. If control answers on its health address the command stops
without deleting and tells you to stop it; if it cannot check (for example in a one-off container) it says so—make
sure `control` is stopped first. Running the command again after an interruption is safe.

If `deploy/install.sh` changed the owner of the dynamic directory to UID 65532, it saved the original owner, group and
mode in `/opt/zerostack/traefik-dir-owner` (it keeps the original group when it changes the owner). Restore them after
`docker compose down`:
```sh
sudo sh -c 'if [ -f /opt/zerostack/traefik-dir-owner ]; then . /opt/zerostack/traefik-dir-owner && chown "$uid:$gid" "$path" && chmod "$mode" "$path"; fi'
```
Adjust the path if you installed to another folder with `--dir`.

### Next to an existing Caddy

```sh
docker compose stop control
docker compose run --rm --no-deps control admin remove-routes
docker compose down
```

`admin remove-routes` uses Caddy's Admin API and removes only ZeroStack's IDs: routes `zero-panel` and
`zerostack-site-*` (the preview route is `zerostack-site-s_preview`), and certificates `zerostack-cert-*`. It deletes
by `@id`, so the order of routes does not matter; an already missing ID (404) is not an error, and other routes and
certificates are left alone. Caddy saves the change in its own configuration, so the removed routes do not come back
on restart. If you added the panel block to your Caddyfile as the installer asked, remove that block too and reload
or restart Caddy; the Admin API route is separate from the Caddyfile.

### Putting routes back (undo)

`admin remove-routes` does not touch the database, and the volumes stay until you delete them. If you stopped or
removed the routes by mistake, start ZeroStack again:

```sh
docker compose up -d
```

Restarting control writes the site, preview and certificate routes again from the database; nothing has to be
published again. The panel route is the one exception: `deploy/install.sh` wrote it once and control does not store
it. If `admin remove-routes` removed it (the command warns before doing so), put it back as shown in
[the Traefik README](compose/traefik/README.md) (`zero-panel.yml`, router and service `zero-panel` to
`http://zerostack-control:8080`) or in [the Caddy README](compose/caddy/README.md) (the panel block in your
Caddyfile, then reload Caddy), and open the panel again.
