# ZeroStack with systemd (without Docker)

Two units run the single `zerostack` binary:

- `zerostack-control.service` — control plane (panel, API, jobs) and the in-app updater.
- `zerostack-origin.service` — static origin for the sites.

### Why a fixed user instead of `DynamicUser=`

Both processes share `/var/lib/zerostack`:

- control writes the database, the content store, pre-update snapshots and the installed
  release binaries under `releases/`, and `state.json` (ADR-0006);
- origin reads the manifest and content and executes the release binary that control marked
  healthy, after its own `--selftest`;
- the operator runs `zerostack admin rollback` (also with the panel down) against the same
  data directory;
- a systemd `DynamicUser=` gets a new UID on every start. Files written by the previous
  run (database, content objects, release binaries, rollback metadata) would change owner
  between restarts and between the two services, and a manual rollback run from a shell
  could not reach them. A fixed system user `zerostack` keeps ownership stable across
  restarts, updates and rollbacks.

Both units still run unprivileged: no capabilities, a read-only root filesystem
(`ProtectSystem=strict`), and origin is given `/var/lib/zerostack` as `ReadOnlyPaths` only.
Control gets write access to `/var/lib/zerostack` through `StateDirectory=`/`ReadWritePaths=`.
The control unit is capped at 1 GiB (`MemoryMax=1G`) including its content workers and uses
`OOMPolicy=continue`, so a worker killed by the kernel does not stop the service.

### Install

Run as root on the server:

```sh
# 1. System user and data directory
useradd --system --user-group --home-dir /var/lib/zerostack --shell /usr/sbin/nologin zerostack
install -d -o zerostack -g zerostack -m 0750 /var/lib/zerostack

# 2. Binary and environment file
install -D -m 0755 zerostack /usr/local/bin/zerostack
install -d -o root -g zerostack -m 0750 /etc/zerostack
install -o root -g zerostack -m 0640 /dev/null /etc/zerostack/zerostack.env
```

Put the settings in `/etc/zerostack/zerostack.env` (same names as `.env.example` and
`deploy/CONFIGURATION.md`). At minimum:

```ini
ZEROSTACK_DATA_DIR=/var/lib/zerostack
ZEROSTACK_PANEL_HOST=panel.example.com
ZEROSTACK_SECRET_KEY=<output of: zerostack admin gen-key>
ZEROSTACK_PROXY=none
```

If `ZEROSTACK_PROXY=caddy`, point `ZEROSTACK_CADDY_ADMIN` at Caddy's admin address on
localhost or a dedicated internal network (not the shared site network). If `ZEROSTACK_PROXY=traefik`, put
`ZEROSTACK_TRAEFIK_DIR` inside `/var/lib/zerostack` (e.g. `/var/lib/zerostack/traefik`) or
add a drop-in with `ReadWritePaths=/path/to/dir`:

```sh
systemctl edit zerostack-control.service
# [Service]
# ReadWritePaths=/etc/traefik/dynamic
```

```sh
# 3. Units
install -m 0644 deploy/systemd/zerostack-control.service deploy/systemd/zerostack-origin.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now zerostack-control.service zerostack-origin.service
systemctl status zerostack-control.service zerostack-origin.service
```

Both services listen on localhost by default (`ZEROSTACK_CONTROL_ADDR=127.0.0.1:8080`,
`ZEROSTACK_ORIGIN_ADDR=127.0.0.1:8081`); control also runs the public contact forms listener on
`127.0.0.1:8082` (`ZEROSTACK_FORMS_ADDR`). Put your reverse proxy in front of them. If you let
ZeroStack manage Caddy or Traefik (`ZEROSTACK_PROXY=caddy|traefik`), it adds the `/_zerostack/*`
path route on every site domain to the forms listener itself (`ZEROSTACK_FORMS_UPSTREAM`, by
default derived from `ZEROSTACK_ORIGIN_UPSTREAM`: origin -> control and 8081 -> 8082). With
`ZEROSTACK_PROXY=none`, add that path route by hand for site hosts only: never for the panel
host or the preview host, and forward the real client address (`X-Forwarded-For` or
`CF-Connecting-IP`) so limits and the daily address salt see the visitor.

### Updates, restarts and rollback

- `Restart=on-failure` together with `RestartForceExitStatus=75` restarts control after an
  in-app update: the updater writes the trial into `releases/state.json` and exits with code
  75. The launcher then starts the new release; if it does not pass its health gate within
  120 seconds, the launcher takes it back and restores the database snapshot.
- Origin switches to a healthy release in place, without restarting the unit. It keeps
  serving the old version when control is stopped or when a trial fails.
- Manual rollback with the panel down: stop both services first, run the rollback as the
  `zerostack` user (so it can write the data directory), then start them again. The command
  refuses while control is running and, like the other admin commands and `restore`, first
  hands over to the newest healthy installed release when it is newer than the binary called.
  The services come back on the binary installed in the package/image when the previous
  release was that binary; if the previous release was an installed release under `releases/`,
  the launcher picks it up.
  ```sh
  sudo systemctl stop zerostack-control.service zerostack-origin.service
  sudo -u zerostack /usr/local/bin/zerostack admin rollback --config /etc/zerostack/zerostack.env
  sudo systemctl start zerostack-control.service zerostack-origin.service
  ```
- Check the units on a Linux machine with `systemd-analyze verify deploy/systemd/*.service`
  (`make systemd-check`).

`CapabilityBoundingSet=` is empty, so the services cannot bind ports below 1024; the reverse
proxy owns 80/443 as usual.
