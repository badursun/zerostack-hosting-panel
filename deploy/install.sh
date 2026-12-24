#!/usr/bin/env bash
# Installs ZeroStack with either a web server of its own (ports 80/443 free) or next to an
# existing Docker-based Traefik or Caddy (ports 80/443 already in use). Other web servers are
# recognised and reported, but not configured automatically in this release.
#
#   curl -fsSL https://raw.githubusercontent.com/badursun/zerostack-hosting-panel/main/deploy/install.sh \
#     | sudo bash
#
# It shows what is needed and what of it is missing, asks for the addresses, says where the
# certificate comes from and what it will do, and asks before it does it (with --domain NAME --yes it asks nothing). It needs Docker with
# Compose, never installs or changes anything else on the machine, and never touches a
# running web server or an installation that exists.
#
# Options, after "bash -s --":
#   --domain NAME         address of the panel; its DNS must point to this machine
#   --dir PATH            where the configuration goes (default /opt/zerostack)
#   --version X.Y.Z[-rc.N] version to install (default: the latest release)
#   --ip ADDRESS          public address of this machine (default: found out locally)
#   --source PATH         take the files from a checkout instead of downloading them
#   --yes                 do not ask
#   --check               only inspect and print the findings and plan; change nothing
#   --proxy MODE          traefik, caddy or standalone (when detection cannot decide)
#   --network NAME        shared Docker network with an existing proxy
#   --dynamic-dir PATH    host directory watched by Traefik's file provider
#   --entrypoint NAME     Traefik entry point that listens on 443
#   --cert-resolver NAME  Traefik certificate resolver (empty string: none)
#   --preview-host NAME   preview host (default one level below the panel host's DNS zone; "off" disables previews)
set -euo pipefail
if ! command -v python3 >/dev/null 2>&1; then
  # The installer itself is written in Python, so this part says what is missing without it.
  get="with the package manager of this system"
  for tool in apt-get dnf yum zypper; do
    if command -v "$tool" >/dev/null 2>&1; then get="$tool install -y python3"; break; fi
  done
  {
    echo "ZeroStack needs:"
    echo "  missing  Python 3        $get"
    if ! command -v docker >/dev/null 2>&1; then
      echo "  missing  Docker          https://docs.docker.com/engine/install/"
    elif ! docker compose version >/dev/null 2>&1; then
      echo "  missing  Docker Compose  https://docs.docker.com/compose/install/"
    else
      echo "  here     Docker and Docker Compose"
    fi
    echo
    echo "Not installed, nothing was changed. Install what is missing and start again."
  } >&2
  exit 1
fi
exec python3 -I - "$@" <<'ZEROSTACK_PY'
import errno
import grp
import hashlib
import ipaddress
import itertools
import json
import os
import platform
import pwd
import re
import shlex
import shutil
import socket
import ssl
import stat
import struct
import subprocess
import sys
import tempfile
import textwrap
from datetime import datetime, timedelta, timezone
import threading
import time
from pathlib import Path
from urllib.parse import quote

REPO = "badursun/zerostack-hosting-panel"
IMAGE_NAME = "ghcr.io/badursun/zerostack"
DOMAIN_RE = re.compile(r"^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$")
NAME_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")
# Same version rule as tools/releasesign (without the leading v).
VERSION_RE = re.compile(r"^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(-rc\.[1-9][0-9]{0,3})?$")
# Installation files are release assets; the installer verifies their SHA-256 against the
# release's SHA256SUMS and pulls the image by the digest named in IMAGE_DIGEST.
RELEASE_ASSETS = {
    "deploy/compose/standalone/compose.yml": "compose-standalone.yml",
    "deploy/compose/caddy/compose.yml": "compose-caddy.yml",
    "deploy/compose/traefik/compose.yml": "compose-traefik.yml",
    "deploy/compose/standalone/Caddyfile": "Caddyfile",
}
RELEASE_SHA256SUMS = "SHA256SUMS"
RELEASE_IMAGE_DIGEST = "IMAGE_DIGEST"
PANEL_ROUTE_ID = "zero-panel"
PANEL_ROUTE_FILE = "zero-panel.yml"
# Saved beside compose.yml when the installer changes the Traefik dynamic directory's owner,
# so the removal guide can put the original owner, group and mode back.
TRAEFIK_OWNER_FILE = "traefik-dir-owner"
# Left in the installation folder until the stack is healthy for the first time, so running the
# same command again continues a failed attempt instead of refusing it as an existing installation.
INCOMPLETE_MARKER = ".zerostack-install-incomplete"


class Fail(Exception):
    pass


class ComposeFailed(Fail):
    """docker compose up did not finish; holds the process result for the report."""

    def __init__(self, result):
        super().__init__("docker compose up failed")
        self.result = result


# --- the screen: colours, a line along the steps and a moving sign at a terminal; plain text in a
# file, a pipe or with NO_COLOR ---------------------------------------------------------------

try:
    sys.stdout.reconfigure(errors="replace")
    sys.stderr.reconfigure(errors="replace")
except AttributeError:
    pass
PRETTY = (sys.stdout.isatty() and os.environ.get("TERM", "dumb") != "dumb" and "NO_COLOR" not in os.environ
          and "utf" in (sys.stdout.encoding or "").lower())
ORANGE, GREEN, YELLOW, RED, DIM, BOLD = "38;5;208", "32", "33", "31", "2", "1"
rail = False  # the line at the left edge, from the first step on


def paint(text, *codes):
    return f"\033[{';'.join(codes)}m{text}\033[0m" if PRETTY and text else text


def edge():
    return paint("│", DIM) + " " if rail else " "


def say(text="", sign=""):
    if not PRETTY:
        print(text)
        return
    indent = len(text) - len(text.lstrip())
    body = text.strip()
    style = []
    if body.startswith("- "):
        body, sign = body[2:], paint("•", ORANGE) + " "
    elif body.startswith("Note:"):
        style = [YELLOW]
    elif body in ("Found:", "Will do:", "Will not touch:", "Needs a change first:", "To keep this server safe:"):
        style = [BOLD]
    width = max(40, shutil.get_terminal_size((90, 24)).columns - indent - 5)
    lines = textwrap.wrap(body, width, break_long_words=False, break_on_hyphens=False) or [""]
    for i, line in enumerate(lines):
        mark = sign if i == 0 else "  " if sign else ""
        print(f"{edge()} {' ' * indent}{mark}{paint(line, *style)}".rstrip())


def done(text):
    """A line for something that is finished or was found."""
    say(text if PRETTY else f"  {text}", paint("✓", GREEN) + " ")


def warn(text):
    """Something to take care of that does not stop the installation."""
    say(text if PRETTY else f"  Note: {text}", paint("!", YELLOW) + " ")


LOGO = (
    ("▀▀▀▀█                 ", "▄▀▀▀▀  █              █"),
    ("  ▄▀  ▄▀▀▀▄ █▄▀▀ ▄▀▀▀▄", "▀▄▄▄  ▀█▀▀  ▀▀▀▄ ▄▀▀▀ █ ▄▀"),
    ("▄▀    █▀▀▀▀ █    █   █", "    █  █   ▄▀▀▀█ █    █▀▄"),
    ("▀▀▀▀▀  ▀▀▀  ▀     ▀▀▀ ", "▀▀▀▀    ▀▀  ▀▀▀▀  ▀▀▀ ▀  ▀"),
)


def banner():
    if not PRETTY:
        return
    print()
    if shutil.get_terminal_size((90, 24)).columns >= 60:
        for zero, stack in LOGO:
            print(f"  {paint(zero, ORANGE)} {stack}")
        print(f"  {paint('Hosting Panel · Installation', DIM)}")
    else:
        print(f"  {paint('Zero', ORANGE, BOLD)}{paint('Stack', BOLD)} Hosting Panel {paint('Installation', DIM)}")


def step(number, title):
    global rail
    if not PRETTY:
        print(f"\nStep {number} of 4 · {title}")
        return
    print(edge().rstrip() if rail else "")
    rail = True
    print(f"{paint('◆', ORANGE)}  {paint(title, BOLD)} {paint(f'{number}/4', DIM)}")


class Working:
    """Shows that something takes its time; a check mark when it went well."""

    def __init__(self, text, after):
        self.text, self.after = text, after
        self.ended = threading.Event()

    def turn(self):
        for sign in itertools.cycle("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"):
            sys.stdout.write(f"\r\033[K{edge()} {paint(sign, ORANGE)} {self.text}…")
            sys.stdout.flush()
            if self.ended.wait(0.1):
                return

    def __enter__(self):
        if PRETTY:
            sys.stdout.write("\033[?25l")
            self.thread = threading.Thread(target=self.turn, daemon=True)
            self.thread.start()
        else:
            print(f"  {self.text}…", flush=True)
        return self

    def __exit__(self, kind, *_):
        if PRETTY:
            self.ended.set()
            self.thread.join()
            result = f"{paint('✗', RED)} {self.text}" if kind else f"{paint('✓', GREEN)} {self.after}"
            sys.stdout.write(f"\r\033[K{edge()} {result}\n\033[?25h")
            sys.stdout.flush()


def box(rows):
    """What has to be seen at the end: (label, value) rows."""
    if not PRETTY:
        return
    wide = max(len(label) for label, _ in rows)
    inner = max(wide + 3 + len(value) for _, value in rows) + 2
    print(paint("  ╭" + "─" * inner + "╮", ORANGE))
    for label, value in rows:
        gap = " " * (inner - wide - 4 - len(value))
        print(paint("  │", ORANGE) + f" {paint(label.ljust(wide), DIM)}   {paint(value, BOLD)}{gap}" + paint("│", ORANGE))
    print(paint("  ╰" + "─" * inner + "╯", ORANGE))


def die(msg):
    sys.stdout.flush()
    if PRETTY and sys.stderr.isatty():
        print(f"\n{paint('✗', RED)}  {paint('Not installed:', BOLD)} {msg}", file=sys.stderr)
    else:
        print("\nNot installed: " + msg, file=sys.stderr)
    raise SystemExit(1)


def ask(prompt):
    # Two streams: a terminal cannot be opened for reading and writing as one text file.
    sys.stdout.flush()
    try:
        with open("/dev/tty", "w") as out, open("/dev/tty") as answers:
            out.write((f"{edge()} {paint('?', ORANGE)} {paint(prompt.strip(), BOLD)}" if PRETTY else prompt) + " ")
            out.flush()
            return answers.readline().strip()
    except OSError:
        die("there is no terminal to ask on; pass --domain and --yes")


def ask_choice(question, choices):
    say(question)
    for i, c in enumerate(choices, 1):
        print(f"{edge()}   {paint(str(i), ORANGE)}  {c}" if PRETTY else f"  {i}) {c}")
    while True:
        ans = ask("Choose [1-%d]:" % len(choices))
        if ans.isdigit() and 1 <= int(ans) <= len(choices):
            return int(ans) - 1
        say("Enter a number between 1 and %d." % len(choices))


def run(cmd, env=None, input_text=None):
    try:
        return subprocess.run(cmd, env=env, text=True, capture_output=True, input=input_text)
    except FileNotFoundError:
        return subprocess.CompletedProcess(cmd, 127, "", f"{cmd[0]} is not installed")


def docker(*args, input_text=None, check=False):
    p = run(["docker", *args], input_text=input_text)
    if check and p.returncode != 0:
        raise Fail((p.stderr or p.stdout or "docker command failed").strip())
    return p


def port_open(port):
    try:
        s = socket.create_connection(("127.0.0.1", int(port)), timeout=0.4)
        s.close()
        return True
    except OSError:
        return False


def port_bind_busy(port, address, family):
    """Tries to bind the wildcard address without SO_REUSEADDR and closes it at once.

    Without SO_REUSEADDR a listener on a single address blocks the wildcard bind (macOS allows
    it when both sides set SO_REUSEADDR, which is why it is not set here). EACCES on a privileged
    port only means this process is not root; that is not proof that the port is taken.
    """
    s = socket.socket(family, socket.SOCK_STREAM)
    try:
        if family == socket.AF_INET6:
            try:
                s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
            except OSError:
                pass
        s.bind((address, int(port)))
        return False
    except OSError as e:
        if e.errno == errno.EADDRINUSE:
            return True
        if port < 1024 and e.errno in (errno.EACCES, errno.EPERM):
            return False
        if e.errno in (errno.EADDRNOTAVAIL, errno.EAFNOSUPPORT, errno.EPROTONOSUPPORT, errno.ENOPROTOOPT):
            return False
        return False
    finally:
        try:
            s.close()
        except OSError:
            pass


def port_bind_busy_any(port):
    if port_bind_busy(port, "0.0.0.0", socket.AF_INET):
        return True
    if socket.has_ipv6:
        try:
            if port_bind_busy(port, "::", socket.AF_INET6):
                return True
        except OSError:
            pass
    return False


def port_proc_listening(port):
    """Linux: LISTEN sockets on the port on any address, by any user. None when /proc is unreadable."""
    readable = False
    for name in ("tcp", "tcp6"):
        path = f"/proc/net/{name}"
        try:
            with open(path, encoding="ascii", errors="replace") as f:
                readable = True
                next(f, None)
                for line in f:
                    fields = line.split()
                    if len(fields) < 4 or fields[3] != "0A":
                        continue
                    try:
                        local_port = int(fields[1].rsplit(":", 1)[1], 16)
                    except (IndexError, ValueError):
                        continue
                    if local_port == int(port):
                        return True
        except OSError:
            continue
    return False if readable else None


def port_ss_listening(port):
    if not shutil.which("ss"):
        return None
    p = run(["ss", "-Hltn", f"sport = :{port}"])
    if p.returncode != 0:
        return None
    return bool((p.stdout or "").strip())


def port_netstat_listening(port):
    """macOS and BSD: LISTEN sockets from netstat. None when netstat is not available."""
    if platform.system() not in ("Darwin", "FreeBSD", "OpenBSD", "NetBSD") or not shutil.which("netstat"):
        return None
    p = run(["netstat", "-anv", "-p", "tcp"])
    if p.returncode != 0:
        return None
    for line in (p.stdout or "").splitlines():
        parts = line.split()
        if len(parts) < 6 or not parts[0].startswith("tcp") or parts[5] != "LISTEN":
            continue
        local = parts[3]
        local_port = None
        for sep in (".", ":"):
            if sep in local and local.rsplit(sep, 1)[1].isdigit():
                local_port = int(local.rsplit(sep, 1)[1])
                break
        if local_port == int(port):
            return True
    return False


def port_listening_os(port):
    """Whether an operating system table shows a LISTEN socket on the port (None if it cannot be read)."""
    if platform.system() == "Darwin":
        probes = (port_proc_listening, port_netstat_listening, port_ss_listening)
    else:
        probes = (port_proc_listening, port_ss_listening, port_netstat_listening)
    for probe in probes:
        result = probe(port)
        if result is not None:
            return result
    return None


def port_busy(port):
    """Whether publishing 0.0.0.0:port would collide with something.

    Connection tests miss listeners that do not answer (for example Tailscale on 443 or a socket
    that never accepts), so the operating system's LISTEN table is checked as well. The real
    wildcard bind is only the fallback when no table can be read: without SO_REUSEADDR it also
    fails on a connection in TIME_WAIT, which is not a listener on the port.
    """
    if port_open(port):
        return True
    listening = port_listening_os(port)
    if listening is not None:
        return listening
    return port_bind_busy_any(port)


# --- the advice at the end: read only, never changes the firewall or SSH ---------------------


def firewall_active():
    """The name of an active host firewall (ufw or firewalld), "" when neither is active, None when unknown."""
    seen = False
    if shutil.which("ufw"):
        seen = True
        p = run(["ufw", "status"])
        if p.returncode == 0 and re.search(r"^Status: active", p.stdout or "", re.M):
            return "ufw"
    if shutil.which("firewall-cmd"):
        seen = True
        p = run(["firewall-cmd", "--state"])
        if (p.stdout or "").strip() == "running":
            return "firewalld"
    return "" if seen or platform.system() == "Linux" else None


def public_listening_ports(ss_output):
    """TCP ports from `ss -Hltn` that listen on a wildcard or public address, not only on loopback or a private one."""
    ports = set()
    for line in ss_output.splitlines():
        parts = line.split()
        if len(parts) < 4 or ":" not in parts[3]:
            continue
        host, port = parts[3].rsplit(":", 1)
        if not port.isdigit():
            continue
        host = host.strip("[]").split("%", 1)[0]
        if host not in ("*", "0.0.0.0", "::"):
            try:
                if not ipaddress.ip_address(host).is_global:
                    continue
            except ValueError:
                continue
        ports.add(int(port))
    return ports


def sshd_settings():
    """The effective sshd settings as lowercase key -> value, or {} when they cannot be read."""
    sshd = shutil.which("sshd") or ("/usr/sbin/sshd" if os.path.exists("/usr/sbin/sshd") else None)
    if not sshd:
        return {}
    p = run([sshd, "-T"])
    if p.returncode != 0:
        return {}
    settings = {}
    for line in (p.stdout or "").splitlines():
        key, _, value = line.strip().partition(" ")
        if key == "port":
            settings.setdefault("port", [])
            settings["port"].append(value.strip())
        elif key:
            settings[key.lower()] = value.strip().lower()
    return settings


READ_HERE = object()  # security_advice: read the machine's state instead of a value given by a test


def security_advice(env_file, panel_ports, firewall=READ_HERE, listening=READ_HERE, sshd=READ_HERE):
    """At most six short lines, only what applies. The tests pass the state; firewall None means unknown."""
    if firewall is READ_HERE:
        firewall = firewall_active()
    if listening is READ_HERE:
        p = run(["ss", "-Hltn"]) if shutil.which("ss") else None
        listening = public_listening_ports(p.stdout or "") if p and p.returncode == 0 else set()
    if sshd is READ_HERE:
        sshd = sshd_settings()
    ssh_ports = [int(x) for x in sshd.get("port", ["22"]) if x.isdigit()] or [22]
    allowed = sorted(set(ssh_ports) | {80, 443})
    extra = sorted(listening - set(allowed) - set(panel_ports))
    allowed_text = ", ".join(map(str, allowed[:-1])) + " and " + str(allowed[-1])
    extra_text = ", ".join(map(str, extra[:6])) + (" and more" if len(extra) > 6 else "")
    listen = "listens" if len(extra) == 1 else "listen"
    tips = []
    if firewall == "" and extra:
        tips.append(f"No firewall (ufw or firewalld) is active and {extra_text} also {listen} publicly. "
                    f"Unless your provider filters traffic, let only {allowed_text} through.")
    elif firewall == "":
        tips.append(f"No firewall (ufw or firewalld) is active. Unless your provider filters traffic, let only {allowed_text} through.")
    elif extra:
        tips.append(f"{extra_text} also {listen} publicly. Check that {firewall or 'the firewall'} lets only {allowed_text} through.")
    if sshd.get("passwordauthentication") == "yes":
        tips.append("SSH accepts passwords. Sign in with a key, then set PasswordAuthentication no in /etc/ssh/sshd_config.")
    tips.append("After creating the administrator, turn on two-factor sign-in in Settings → Security.")
    tips.append(f"Keep a copy of {env_file} in a safe place: stored secrets and the database backup cannot be read without its secret key.")
    tips.append("Connect backup storage in Settings → Backups, so a copy of every site is kept outside this server.")
    tips.append("The panel looks for a new version every night; install it in Settings → Update.")
    return tips[:6]


class Options:
    def __init__(self):
        self.domain = ""
        self.dir = DEFAULT_DIR
        self.version = ""
        self.ip = ""
        self.source = ""
        self.yes = False
        self.check = False
        self.proxy = None          # traefik, caddy, standalone or other explicit name
        self.network = None
        self.dynamic_dir = None
        self.entrypoint = None
        self.cert_resolver = None  # None = detect; "" = no resolver
        self.preview_host = None   # None = default
        self.asset_ref = ""        # tag ref for the compose files; set from the image version label
        self.release_base = ""     # release download URL once a verified release is prepared
        self.release_sums = None   # asset name -> sha256 from the release's SHA256SUMS
        self.release_digest = ""   # image manifest digest from the release's IMAGE_DIGEST
        self.resolved_image = ""   # pinned image ref (tag@sha256:...) for a release install
        self.http_port = int(os.environ.get("ZEROSTACK_HTTP_PORT") or 80)
        self.https_port = int(os.environ.get("ZEROSTACK_HTTPS_PORT") or 443)

    @property
    def project(self):
        return os.environ.get("COMPOSE_PROJECT_NAME") or "zerostack"

    @property
    def image(self):
        if self.resolved_image:
            return self.resolved_image
        return os.environ.get("ZEROSTACK_IMAGE") or f"{IMAGE_NAME}:{self.version or 'latest'}"

    @property
    def ref(self):
        if self.asset_ref:
            return self.asset_ref
        return f"v{self.version}" if self.version else "main"


def parse_args(argv):
    o = Options()
    value_flags = {
        "--domain": "domain", "--dir": "dir", "--version": "version", "--ip": "ip",
        "--source": "source", "--proxy": "proxy", "--network": "network",
        "--dynamic-dir": "dynamic_dir", "--entrypoint": "entrypoint",
        "--cert-resolver": "cert_resolver", "--preview-host": "preview_host",
    }
    i = 0
    while i < len(argv):
        arg = argv[i]
        if arg == "--yes":
            o.yes = True
            i += 1
            continue
        if arg == "--check":
            o.check = True
            i += 1
            continue
        key, val = arg, None
        if arg.startswith("--") and "=" in arg:
            key, val = arg.split("=", 1)
        if key in value_flags:
            if val is None:
                if i + 1 >= len(argv):
                    die(f"{key} needs a value")
                val = argv[i + 1]
                i += 2
            else:
                i += 1
            setattr(o, value_flags[key], val)
            continue
        die(f"unknown option {arg}")
    if o.version:
        if o.version.startswith("v"):
            o.version = o.version[1:]
        if not VERSION_RE.match(o.version):
            die(f'"{o.version}" is not a version')
    if o.proxy:
        o.proxy = o.proxy.lower()
    if o.dynamic_dir:
        if not o.dynamic_dir.startswith("/"):
            die("--dynamic-dir must be an absolute path")
        o.dynamic_dir = os.path.normpath(o.dynamic_dir)
    if o.network is not None and not o.network:
        die("--network needs a value")
    if o.entrypoint is not None:
        for e in o.entrypoint.split(","):
            if not NAME_RE.match(e.strip()):
                die(f'"--entrypoint {o.entrypoint}" is not a valid Traefik entry point name')
    if o.cert_resolver is not None and o.cert_resolver != "" and not NAME_RE.match(o.cert_resolver):
        die(f'"--cert-resolver {o.cert_resolver}" is not a valid certificate resolver name')
    return o


def clean_domain(text):
    """The name in what was typed or pasted, also from an address such as https://panel.example.com/."""
    name = re.sub(r"^https?://", "", text.strip().lower()).split("/", 1)[0].rstrip(".")
    return name if DOMAIN_RE.match(name) else ""


def ask_domain(question):
    while True:
        answer = ask(question)
        if not answer:
            die("no address was given")
        if clean_domain(answer):
            return clean_domain(answer)
        say(f'  "{answer}" is not a domain name. Try again, or press Enter to stop.')


def validate_names(o):
    """What the options say; anything missing is asked later."""
    if o.domain:
        if not clean_domain(o.domain):
            die(f'"{o.domain}" is not a domain name')
        o.domain = clean_domain(o.domain)
    elif o.yes:
        die("--domain NAME is required with --yes (for example --domain panel.example.com)")
    if o.preview_host is not None and o.preview_host.strip().lower() != "off":
        if not clean_domain(o.preview_host):
            die(f'"{o.preview_host}" is not a domain name (or "off")')
        o.preview_host = clean_domain(o.preview_host)
        if o.preview_host == o.domain:
            die("the preview host must differ from the panel domain")
    elif o.preview_host is not None:
        o.preview_host = "off"


def dns_servers():
    servers = []
    try:
        for line in Path("/etc/resolv.conf").read_text(encoding="utf-8", errors="replace").splitlines():
            parts = line.split()
            if len(parts) >= 2 and parts[0] == "nameserver":
                address = parts[1].split("%", 1)[0]
                if address and address not in servers:
                    servers.append(address)
    except OSError:
        pass
    return servers


def skip_dns_name(data, pos):
    while pos < len(data):
        length = data[pos]
        if length == 0:
            return pos + 1
        if length & 0xC0 == 0xC0:
            return pos + 2
        pos += 1 + length
    raise ValueError("truncated DNS name")


def dns_zone_record(name, qtype):
    """Whether the resolver has an NS (2) or SOA (6) answer at name."""
    if not name:
        return False
    qname = b"".join(bytes([len(part)]) + part.encode("ascii") for part in name.rstrip(".").split(".")) + b"\0"
    ident = int.from_bytes(os.urandom(2), "big") or 1
    query = struct.pack("!HHHHHH", ident, 0x0100, 1, 0, 0, 0) + qname + struct.pack("!HH", qtype, 1)
    for server in dns_servers():
        family = socket.AF_INET6 if ":" in server else socket.AF_INET
        sock = socket.socket(family, socket.SOCK_DGRAM)
        sock.settimeout(1.5)
        try:
            sock.sendto(query, (server, 53))
            data, _ = sock.recvfrom(4096)
        except OSError:
            continue
        finally:
            sock.close()
        if len(data) < 12:
            continue
        rid, flags, qdcount, ancount, _, _ = struct.unpack("!HHHHHH", data[:12])
        if rid != ident:
            continue
        rcode = flags & 0x0F
        if rcode == 3:
            return False
        if rcode != 0 or qdcount != 1:
            continue
        try:
            pos = skip_dns_name(data, 12) + 4
            for _ in range(ancount):
                pos = skip_dns_name(data, pos)
                rtype, _, _, rdlength = struct.unpack("!HHIH", data[pos:pos + 10])
                pos += 10
                if rtype == qtype:
                    return True
                pos += rdlength
        except (ValueError, struct.error):
            pass
        return False
    return False


def dns_has_zone_record(name):
    for qtype in (2, 6):  # NS, then SOA
        if dns_zone_record(name, qtype):
            return True
    return False


def zone_for_host(host):
    """The DNS zone of host: the first suffix with NS or SOA records (never a guessed suffix)."""
    h = host.strip().rstrip(".").lower()
    if "." not in h:
        return ""
    try:
        ipaddress.ip_address(h)
        return ""
    except ValueError:
        pass
    labels = h.split(".")
    for i in range(0, len(labels) - 1):
        candidate = ".".join(labels[i:])
        if dns_has_zone_record(candidate):
            return candidate
    return ""


def preview_for(panel, zone):
    """The preview host one label below the DNS zone, or ("", False) when the panel shape
    cannot produce one (other than an exact zone apex, which uses p.<zone>)."""
    p, z = panel.strip().rstrip(".").lower(), zone.strip().rstrip(".").lower()
    if not p or not z or "." not in z:
        return "", False
    if p == z:
        return "p." + z, True
    suffix = "." + z
    if not p.endswith(suffix):
        return "", False
    label = p[:-len(suffix)]
    if not label or "." in label:
        return "", False
    return f"{label}-preview.{z}", True


def preview_covered(preview, zone):
    if not zone:
        return True
    p = preview.strip().rstrip(".").lower()
    return p == zone or preview_for(p, zone)[1]


def preview_settings(o):
    """Pick the default preview host one label below the panel host's DNS zone; when the
    zone cannot be found (or the panel is deeper), keep p.<panel> and warn."""
    if o.preview_host is not None:
        preview = o.preview_host
        if preview == "off":
            return preview, ""
        zone = zone_for_host(o.domain) if o.domain else ""
        p = preview.strip().rstrip(".").lower()
        if zone and p.endswith("." + zone) and not preview_covered(p, zone):
            return preview, (f"the preview host {preview} is below {zone} by more than one level; if Cloudflare is in front, "
                             "its free certificate reaches one level only. Use a name one level below the zone, or --preview-host off.")
        return preview, ""
    zone = zone_for_host(o.domain) if o.domain else ""
    if zone:
        suggestion, ok = preview_for(o.domain, zone)
        if ok:
            return suggestion, ""
        preview = "p." + o.domain
        return preview, (f"the panel host {o.domain} is below its DNS zone {zone} by more than one level; the default preview "
                         f"host {preview} is below the zone by more than one level too. If Cloudflare is in front, its free "
                         "certificate reaches one level only. Use --preview-host NAME one level below the zone, or --preview-host off.")
    preview = "p." + o.domain
    return preview, (f"could not find the DNS zone for {o.domain} (SOA/NS); the default preview host {preview} may be below "
                     "the zone by more than one level. If Cloudflare is in front, its free certificate reaches one level only. "
                     "Use --preview-host NAME one level below the zone, or --preview-host off.")


def public_ip():
    p = run(["ip", "-4", "route", "get", "203.0.113.1"])
    ip = ""
    m = re.search(r"\bsrc\s+([0-9.]+)", p.stdout)
    if m:
        ip = m.group(1)
    try:
        return ip if ipaddress.ip_address(ip).is_global else ""
    except ValueError:
        return ""


# --- read-only inspection ----------------------------------------------------------------


def containers_running():
    p = docker("ps", "-q")
    ids = [x.strip() for x in p.stdout.splitlines() if x.strip()]
    if not ids:
        return []
    # A container that ended since the list was made is an error for docker, but not for us: the
    # others are in the answer.
    p = docker("inspect", *ids)
    try:
        return json.loads(p.stdout)
    except json.JSONDecodeError:
        raise Fail((p.stderr or "could not read docker inspect output").strip())


def container_name(c):
    return (c.get("Name") or "").lstrip("/")


def inspect_container(ref):
    p = docker("inspect", ref)
    if p.returncode != 0:
        return None
    try:
        data = json.loads(p.stdout)
        return data[0] if data else None
    except json.JSONDecodeError:
        return None


def port_owners(containers, port):
    owners = []
    want = str(port)
    for c in containers:
        matched = False
        ports = (c.get("NetworkSettings") or {}).get("Ports") or {}
        for _cport, binds in ports.items():
            for b in binds or []:
                if str(b.get("HostPort", "")) == want:
                    matched = True
                    break
            if matched:
                break
        if not matched:
            bindings = (c.get("HostConfig") or {}).get("PortBindings") or {}
            for _cport, binds in bindings.items():
                for b in binds or []:
                    if str(b.get("HostPort", "")) == want:
                        matched = True
                        break
                if matched:
                    break
        if matched:
            owners.append(c)
    return owners


def published_container_ports(c, host_port):
    """Container port numbers published on host_port."""
    out = []
    ports = (c.get("NetworkSettings") or {}).get("Ports") or {}
    for cport, binds in ports.items():
        for b in binds or []:
            if str(b.get("HostPort", "")) == str(host_port):
                out.append(cport.split("/")[0])
    if not out:
        bindings = (c.get("HostConfig") or {}).get("PortBindings") or {}
        for cport, binds in bindings.items():
            for b in binds or []:
                if str(b.get("HostPort", "")) == str(host_port):
                    out.append(cport.split("/")[0])
    seen = []
    for x in out:
        if x not in seen:
            seen.append(x)
    return seen


def host_process_names(port):
    names = []
    if shutil.which("ss"):
        p = run(["ss", "-Hltnp", f"sport = :{port}"])
        for m in re.finditer(r'\("([^"]+)"', p.stdout):
            names.append(m.group(1))
    if not names and shutil.which("lsof"):
        p = run(["lsof", "-nP", f"-iTCP:{port}", "-sTCP:LISTEN", "-Fpc"])
        cmd = None
        for line in p.stdout.splitlines():
            if line.startswith("c"):
                cmd = line[1:]
            elif line.startswith("p") and cmd:
                names.append(cmd)
                cmd = None
    if not names and platform.system() == "Darwin" and shutil.which("netstat"):
        # lsof hides sockets of other users; netstat still names them (for example io.tailscale.ipn).
        p = run(["netstat", "-anv", "-p", "tcp"])
        for line in p.stdout.splitlines():
            parts = line.split()
            if len(parts) < 11 or not parts[0].startswith("tcp") or parts[5] != "LISTEN":
                continue
            if not parts[3].endswith(f".{port}"):
                continue
            proc = parts[10].rsplit(":", 1)[0] if ":" in parts[10] else parts[10]
            if proc and proc not in names:
                names.append(proc)
    out = []
    for n in names:
        if n and n not in out:
            out.append(n)
    return out


def classify_container(c):
    image = ((c.get("Config") or {}).get("Image") or "").lower()
    name = container_name(c).lower()
    hay = image + " " + name
    if "traefik" in hay:
        return "traefik"
    if "caddy" in hay:
        return "caddy"
    return "other"


def user_networks(c):
    nets = ((c.get("NetworkSettings") or {}).get("Networks") or {})
    return [n for n in nets.keys() if n not in ("bridge", "host", "none")]


def choose_network(c, o, role, exclude=()):
    nets = [n for n in user_networks(c) if n not in exclude]
    if o.network:
        if o.network not in nets:
            raise Fail(f'network "{o.network}" is not connected to the {role} container "{container_name(c)}" '
                       f"(its networks: {', '.join(nets) or 'none'}). Nothing was changed.")
        return o.network
    if len(nets) == 1:
        return nets[0]
    if not nets:
        raise Fail(f'the {role} container "{container_name(c)}" is not on a user-defined Docker network; '
                   "pass --network NAME after connecting both to the same network. Nothing was changed.")
    if o.yes:
        raise Fail(f'the {role} container "{container_name(c)}" is on several networks ({", ".join(nets)}); '
                   "pass --network NAME. Nothing was changed.")
    nets_sorted = sorted(nets)
    return nets_sorted[ask_choice(f'The {role} container "{container_name(c)}" is on several networks. '
                                  "Which network should ZeroStack share?", nets_sorted)]


def network_subnets(network):
    p = docker("network", "inspect", network)
    if p.returncode != 0:
        raise Fail(f'network "{network}" was not found: {(p.stderr or "").strip()}')
    try:
        data = json.loads(p.stdout)[0]
    except (json.JSONDecodeError, IndexError):
        raise Fail(f'could not inspect network "{network}"')
    out = []
    for cfg in ((data.get("IPAM") or {}).get("Config") or []):
        sn = cfg.get("Subnet")
        if sn and sn not in out:
            out.append(sn)
    if not out:
        raise Fail(f'network "{network}" has no IPAM subnet')
    return out


def bind_mounts(c):
    return [m for m in (c.get("Mounts") or []) if m.get("Type") == "bind" and m.get("Source") and m.get("Destination")]


def host_path_for(c, container_path):
    """Map a path inside the container through its bind mounts, or None."""
    mounts = bind_mounts(c)
    best = None
    cpath = os.path.normpath(container_path)
    for m in mounts:
        dest = os.path.normpath(m["Destination"])
        if cpath == dest or cpath.startswith(dest.rstrip("/") + "/"):
            if best is None or len(dest) > len(best[0]):
                best = (dest, m["Source"])
    if best is None:
        return None
    dest, src = best
    rel = os.path.relpath(cpath, dest)
    if rel == ".":
        return os.path.normpath(src)
    return os.path.normpath(os.path.join(src, rel))


def container_config_tokens(c):
    """All command/entrypoint tokens, keeping order and dropping duplicates."""
    tokens = []
    cfg = c.get("Config") or {}
    candidates = []
    if c.get("Path"):
        candidates.append(c["Path"])
    for key in ("Args", "Entrypoint", "Cmd"):
        val = c.get(key) if key == "Args" else cfg.get(key)
        if isinstance(val, str):
            candidates.append(val)
        elif isinstance(val, list):
            candidates.extend(val)
    for t in candidates:
        if t and t not in tokens:
            tokens.append(t)
    return tokens


def strip_yaml_comment(line):
    out = []
    quote = None
    for ch in line:
        if quote:
            out.append(ch)
            if ch == quote:
                quote = None
        elif ch in ("'", '"'):
            quote = ch
            out.append(ch)
        elif ch == "#":
            break
        else:
            out.append(ch)
    return "".join(out)


def unquote(v):
    v = v.strip()
    if len(v) >= 2 and ((v[0] == v[-1] == '"') or (v[0] == v[-1] == "'")):
        return v[1:-1]
    return v


def parse_yaml_subset(text):
    root = {}
    stack = [(-1, root)]
    for raw in text.splitlines():
        line = strip_yaml_comment(raw).rstrip()
        if not line.strip():
            continue
        if line.lstrip().startswith("- "):
            continue
        indent = len(line) - len(line.lstrip(" "))
        while stack and indent <= stack[-1][0]:
            stack.pop()
        parent = stack[-1][1]
        content = line.strip()
        m = re.match(r'^("[^"]+"|\'[^\']+\'|[^:]+):(?:\s+(.*))?$', content)
        if not m:
            continue
        key = unquote(m.group(1).strip())
        val = (m.group(2) or "").strip()
        if val == "" or val in ("|", ">"):
            node = {}
            parent[key] = node
            stack.append((indent, node))
        else:
            parent[key] = unquote(val)
    return root


def parse_config_file(path):
    text = Path(path).read_text(encoding="utf-8", errors="replace")
    stripped = text.lstrip()
    if stripped.startswith("{"):
        try:
            return json.loads(text)
        except json.JSONDecodeError:
            pass
    if path.lower().endswith(".toml"):
        try:
            import tomllib
            return tomllib.loads(text)
        except Exception:
            pass
        # Minimal TOML fallback for older Python versions.
        root = {}
        current = root
        for raw in text.splitlines():
            line = raw.split("#", 1)[0].strip()
            if not line:
                continue
            if line.startswith("[") and line.endswith("]"):
                current = root
                for part in line[1:-1].split("."):
                    current = current.setdefault(part.strip().lower(), {})
                continue
            if "=" in line:
                k, v = line.split("=", 1)
                current[k.strip().lower()] = unquote(v.strip())
        return root
    return parse_yaml_subset(text)


def ci_get(d, key):
    if not isinstance(d, dict):
        return None
    lk = key.lower()
    for k, v in d.items():
        if str(k).lower() == lk:
            return v
    return None


def normalize_bool(v):
    if isinstance(v, bool):
        return v
    s = str(v).strip().lower()
    if s in ("true", "yes", "on", "1"):
        return True
    if s in ("false", "no", "off", "0"):
        return False
    return None


def port_from_address(addr):
    s = str(addr).strip()
    s = re.sub(r"/(tcp|udp)$", "", s, flags=re.I)
    m = re.search(r":(\d+)$", s)
    if m:
        return m.group(1)
    if s.isdigit():
        return s
    return None


def traefik_env(c):
    env = {}
    for item in (c.get("Config") or {}).get("Env") or []:
        if "=" in item:
            k, v = item.split("=", 1)
            env[k] = v
    return env


def env_get(env, name):
    for k, v in env.items():
        if k.lower() == name.lower():
            return v
    return None


def traefik_workdir(c):
    wd = (c.get("Config") or {}).get("WorkingDir") or "/"
    if not isinstance(wd, str) or not wd.strip():
        wd = "/"
    if not wd.startswith("/"):
        wd = "/" + wd
    return os.path.normpath(wd)


def traefik_static_candidates(c, config_arg, env):
    """Traefik's own static config search: /etc/traefik, $XDG_CONFIG_HOME, $HOME/.config
    and the working directory (default /), traefik.{toml,yaml,yml} in that order."""
    if config_arg:
        path = config_arg
        if not path.startswith("/"):
            path = os.path.normpath(os.path.join(traefik_workdir(c), path))
        return [path]
    dirs = ["/etc/traefik"]
    xdg = env_get(env, "XDG_CONFIG_HOME")
    if xdg:
        dirs.append(xdg)
    home = env_get(env, "HOME")
    if home:
        dirs.append(os.path.join(home, ".config"))
    dirs.append(traefik_workdir(c))
    out = []
    for d in dirs:
        base = os.path.normpath(os.path.join(d, "traefik"))
        for ext in ("toml", "yaml", "yml"):
            candidate = base + "." + ext
            if candidate not in out:
                out.append(candidate)
    return out


def mounted_dynamic_candidates(c):
    """Host bind-mount sources that look like a Traefik dynamic directory."""
    out = []
    for m in bind_mounts(c):
        src = os.path.normpath(m["Source"])
        dest = os.path.normpath(m["Destination"])
        dest_parts = [part.lower() for part in dest.split("/") if part]
        if os.path.isdir(src):
            if os.path.basename(src).lower() == "dynamic" or "dynamic" in dest_parts:
                if src not in out:
                    out.append(src)
            nested = os.path.join(src, "dynamic")
            if os.path.isdir(nested) and nested not in out:
                out.append(nested)
        elif os.path.isfile(src):
            parent = os.path.dirname(src)
            if (os.path.basename(parent).lower() == "dynamic" or "dynamic" in dest_parts) and os.path.isdir(parent) and parent not in out:
                out.append(parent)
    return out


def traefik_missing_config_message(c):
    candidates = mounted_dynamic_candidates(c)
    lines = [
        "Traefik's static configuration file was not found in its container (looked for "
        "traefik.toml, traefik.yaml and traefik.yml in /etc/traefik, $XDG_CONFIG_HOME, "
        "$HOME/.config and its working directory).",
        "Leave Traefik's own configuration untouched. Tell ZeroStack the host directory its file "
        "provider watches and the HTTPS entry point name:",
        "    --dynamic-dir <host directory> --entrypoint <entry point name>",
    ]
    if candidates:
        lines.append("Host directory candidates from Traefik's bind mounts:")
        for candidate in candidates:
            lines.append(f"    --dynamic-dir {shlex.quote(candidate)} --entrypoint <entry point name>")
        lines.append("Add the HTTPS entry point name from Traefik's configuration, for example --entrypoint websecure.")
    return "\n".join(lines)


def traefik_config(c):
    """Merge Traefik static config from its mounted file, env and command flags. Values that might
    be secrets (ACME credentials, emails, ...) are never kept or printed."""
    cfg = {"directory": None, "filename": None, "watch": None,
           "entrypoints": {}, "resolvers": [], "config_file": None, "parse_error": None,
           "config_missing": False, "searched": []}
    tokens = container_config_tokens(c)
    flags = []
    i = 0
    config_arg = None
    while i < len(tokens):
        t = tokens[i]
        if t.startswith("--"):
            body = t[2:]
            if "=" in body:
                key, val = body.split("=", 1)
                i += 1
            else:
                key = body
                if i + 1 < len(tokens) and not tokens[i + 1].startswith("-"):
                    val = tokens[i + 1]
                    i += 2
                else:
                    val = "true"
                    i += 1
            flags.append((key, val))
        else:
            # Some traefik images pass configFile after --configFile=; files as bare args are ignored.
            i += 1
    for key, val in flags:
        if key.lower() in ("configfile", "config-file"):
            config_arg = val

    env = traefik_env(c)
    if not config_arg:
        config_arg = env_get(env, "TRAEFIK_CONFIGFILE") or ""

    candidates = traefik_static_candidates(c, config_arg, env)
    cfg["searched"] = candidates
    data = None
    found = False
    for cp in candidates:
        hp = host_path_for(c, cp)
        if hp and os.path.isfile(hp):
            found = True
            cfg["config_file"] = hp
            try:
                data = parse_config_file(hp)
            except Exception as e:
                cfg["parse_error"] = f"{hp}: {e}"
            break
    if not found:
        cfg["config_missing"] = True
        if config_arg:
            cp = candidates[0]
            hp = host_path_for(c, cp)
            if not hp:
                cfg["parse_error"] = f"{cp}: not found inside a host bind mount of Traefik"
            else:
                cfg["parse_error"] = f"{cp}: not found on the host ({hp})"

    def apply_data(d):
        if not isinstance(d, dict):
            return
        prov = ci_get(d, "providers")
        file_prov = ci_get(prov, "file") if isinstance(prov, dict) else None
        if isinstance(file_prov, dict):
            v = ci_get(file_prov, "directory")
            if isinstance(v, str):
                cfg["directory"] = v
            v = ci_get(file_prov, "filename")
            if isinstance(v, str):
                cfg["filename"] = v
            v = ci_get(file_prov, "watch")
            if v is not None:
                b = normalize_bool(v)
                if b is not None:
                    cfg["watch"] = b
        eps = ci_get(d, "entrypoints")
        if isinstance(eps, dict):
            for name, ecfg in eps.items():
                if isinstance(ecfg, dict):
                    addr = ci_get(ecfg, "address")
                    if addr is not None:
                        cfg["entrypoints"].setdefault(str(name), {})["address"] = str(addr)
                else:
                    cfg["entrypoints"].setdefault(str(name), {})
        crs = ci_get(d, "certificatesresolvers")
        if isinstance(crs, dict):
            for name in crs.keys():
                if str(name) not in cfg["resolvers"]:
                    cfg["resolvers"].append(str(name))

    apply_data(data)

    for k, v in env.items():
        kl = k.lower()
        if kl == "traefik_providers_file_directory":
            cfg["directory"] = v
        elif kl == "traefik_providers_file_filename":
            cfg["filename"] = v
        elif kl == "traefik_providers_file_watch":
            b = normalize_bool(v)
            if b is not None:
                cfg["watch"] = b
        elif kl.startswith("traefik_entrypoints_"):
            rest = k[len("TRAEFIK_ENTRYPOINTS_"):]
            if rest.lower().endswith("_address"):
                name = rest[:-len("_address")].lower()
                cfg["entrypoints"].setdefault(name, {})["address"] = v
        elif kl.startswith("traefik_certificatesresolvers_"):
            rest = k[len("TRAEFIK_CERTIFICATESRESOLVERS_"):]
            name = rest.split("_", 1)[0].lower()
            if name and name not in cfg["resolvers"]:
                cfg["resolvers"].append(name)

    for written, val in flags:
        key = written.lower()  # options in any case; the names in them as they were written
        if key == "providers.file.directory":
            cfg["directory"] = val
        elif key == "providers.file.filename":
            cfg["filename"] = val
        elif key == "providers.file.watch":
            b = normalize_bool(val)
            if b is not None:
                cfg["watch"] = b
        elif key.startswith("entrypoints."):
            name, dot, attr = written[len("entrypoints."):].partition(".")
            if dot and attr.lower() == "address":
                cfg["entrypoints"].setdefault(name, {})["address"] = val
        elif key.startswith("certificatesresolvers."):
            name = written[len("certificatesresolvers."):].split(".", 1)[0]
            if name and name not in cfg["resolvers"]:
                cfg["resolvers"].append(name)
    return cfg


def config_location(c, default_path):
    tokens = container_config_tokens(c)
    cpath = default_path
    for i, t in enumerate(tokens):
        if t in ("--config", "-c") and i + 1 < len(tokens):
            cpath = tokens[i + 1]
        elif t.startswith("--config="):
            cpath = t.split("=", 1)[1]
    hp = host_path_for(c, cpath)
    return hp if hp else cpath


def writable_by_uid_65532(path):
    try:
        st = os.stat(path)
    except OSError:
        return False
    if not stat.S_ISDIR(st.st_mode):
        return False
    if st.st_uid == 65532 and (st.st_mode & stat.S_IWUSR) and (st.st_mode & stat.S_IXUSR):
        return True
    if st.st_gid == 65532 and (st.st_mode & stat.S_IWGRP) and (st.st_mode & stat.S_IXGRP):
        return True
    if (st.st_mode & stat.S_IWOTH) and (st.st_mode & stat.S_IXOTH):
        return True
    return False


def uid_label(uid):
    try:
        return f"{uid} ({pwd.getpwuid(uid).pw_name})"
    except (KeyError, OverflowError):
        return str(uid)


def gid_label(gid):
    try:
        return f"{gid} ({grp.getgrgid(gid).gr_name})"
    except (KeyError, OverflowError):
        return str(gid)


def has_posix_acl(path):
    try:
        names = os.listxattr(path)
    except (AttributeError, OSError):
        return False
    return any(name.startswith("system.posix_acl_") for name in names)


def write_access_notes(path, st):
    """What changing only the owner to UID 65532 does to other writers.

    The group is kept, so group/other write access survives; a non-root owner who is not
    protected by group/other write can lose owner access, and a POSIX ACL needs checking.
    """
    mode = st.st_mode
    group_write = bool(mode & stat.S_IWGRP and mode & stat.S_IXGRP)
    other_write = bool(mode & stat.S_IWOTH and mode & stat.S_IXOTH)
    notes = []
    if group_write and st.st_gid != 65532:
        notes.append(f"the directory is writable by group {gid_label(st.st_gid)}; only its owner changes to UID 65532, "
                     "the group stays, so members of that group keep write access.")
    if st.st_uid not in (0, 65532) and (mode & stat.S_IWUSR) and not group_write and not other_write:
        notes.append(f"UID {uid_label(st.st_uid)} currently owns and writes to it; after the owner changes to UID 65532 "
                     "that user loses write access unless it is root or gets access through a group or ACL.")
    if has_posix_acl(path):
        notes.append(f"{path} has a POSIX ACL; check with getfacl that UID 65532 and other writers keep access after the owner change.")
    return notes


def write_traefik_owner_file(owner_file, path, st):
    lines = [
        "# Written by deploy/install.sh so the removal guide can restore this directory's",
        "# original owner, group and mode after ZeroStack changed its owner to UID 65532.",
        f"path={shlex.quote(path)}",
        f"uid={st.st_uid}",
        f"gid={st.st_gid}",
        f"mode={stat.S_IMODE(st.st_mode):04o}",
    ]
    fd = os.open(owner_file, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    os.chmod(owner_file, 0o600)


def host_rules(text, domain):
    """Whether a Traefik rule names the domain."""
    for m in re.finditer(r"Host(?:SNI)?\s*\(([^)]*)\)", text, flags=re.I):
        for host in re.findall(r"[`'\"]([^`'\"]+)[`'\"]", m.group(1)):
            if host.strip().lower() == domain:
                return True
    return False


def label_conflicts(containers, domain):
    """Rules that other containers give to Traefik with labels."""
    out = []
    for c in containers:
        for key, value in ((c.get("Config") or {}).get("Labels") or {}).items():
            if re.match(r"traefik\.(http|tcp)\.routers\..+\.rule$", key, flags=re.I) and host_rules(str(value), domain):
                out.append((f'container "{container_name(c)}", label {key}', 0, str(value)[:200]))
    return out


def traefik_conflicts(dyn_dir, domain):
    conflicts = []
    own = os.path.join(dyn_dir, PANEL_ROUTE_FILE)
    if os.path.exists(own):
        conflicts.append((own, 0, f"{PANEL_ROUTE_FILE} already exists"))
    if not os.path.isdir(dyn_dir):
        return conflicts
    for root, dirs, files in os.walk(dyn_dir):
        dirs[:] = sorted(d for d in dirs if d not in (".git", "__pycache__"))
        for fn in sorted(files):
            path = os.path.join(root, fn)
            if path == own:
                continue
            try:
                if os.path.getsize(path) > 4 << 20:
                    continue
                text = Path(path).read_text(encoding="utf-8", errors="replace")
            except OSError:
                continue
            for lineno, line in enumerate(text.splitlines(), 1):
                if host_rules(line, domain):
                    conflicts.append((path, lineno, line.strip()[:200]))
    return conflicts


def find_traefik_entrypoint(cfg, c, o):
    if o.entrypoint:
        return o.entrypoint
    target_ports = published_container_ports(c, o.https_port) or ["443"]
    eps = cfg["entrypoints"]
    matches = []
    for name, e in eps.items():
        port = port_from_address(e.get("address", ""))
        if port and port in target_ports:
            matches.append(name)
    if len(matches) == 1:
        return matches[0]
    if not eps:
        raise Fail("could not find Traefik's HTTPS entry point in its static configuration; "
                   "pass --entrypoint NAME. Nothing was changed.")
    choices = sorted(set(matches) if matches else set(eps.keys()))
    if len(choices) == 1 and matches:
        return choices[0]
    if o.yes:
        raise Fail("could not tell which Traefik entry point serves port %d (candidates: %s); "
                   "pass --entrypoint NAME. Nothing was changed." % (o.https_port, ", ".join(choices)))
    return choices[ask_choice("Which Traefik entry point listens on port %d?" % o.https_port, choices)]


def find_traefik_resolver(cfg, o):
    if o.cert_resolver is not None:
        return o.cert_resolver
    resolvers = sorted(set(cfg["resolvers"]))
    if not resolvers:
        return ""
    if len(resolvers) == 1:
        return resolvers[0]
    if o.yes:
        raise Fail("Traefik defines several certificate resolvers (%s); pass --cert-resolver NAME "
                   "(or --cert-resolver '' for certificates from files). Nothing was changed." % ", ".join(resolvers))
    choices = resolvers + ["(none: certificates come from files)"]
    idx = ask_choice("Which certificate resolver should ZeroStack routes use?", choices)
    return "" if idx == len(resolvers) else resolvers[idx]


def detect_traefik(c, o, containers):
    name = container_name(c)
    image = (c.get("Config") or {}).get("Image") or "?"
    cfg = traefik_config(c)
    blockers = []
    findings = []
    findings.append(f'Existing web server: Docker container "{name}" (image {image}) holds port {o.https_port if published_container_ports(c, o.https_port) else o.http_port}')
    network = choose_network(c, o, "Traefik")
    subnets = network_subnets(network)

    config_file = cfg.get("config_file")
    if cfg.get("parse_error"):
        findings.append(f"Traefik static configuration could not be read ({cfg['parse_error']})")
    if cfg.get("watch") is False:
        where = config_file or "Traefik static configuration"
        blockers.append(
            "Traefik's file provider is not watching its directory (watch: false).\n"
            f"In {where}, under providers.file set:\n"
            "    providers:\n"
            "      file:\n"
            "        directory: <the watched directory>\n"
            "        watch: true\n"
            "(or add the flag --providers.file.watch=true). Traefik must be restarted after a static\n"
            "configuration change.")

    directory = cfg.get("directory")
    filename = cfg.get("filename")
    if filename and not directory:
        where = config_file or "Traefik static configuration"
        suggested = cfg["filename"].rsplit("/", 1)[0] if cfg["filename"].startswith("/") and "/" in cfg["filename"][1:] else "/etc/traefik/dynamic"
        blockers.append(
            f"Traefik's file provider uses a single file (filename: {filename}), not a directory.\n"
            "ZeroStack writes one file per site into a directory and needs Traefik to watch it.\n"
            f"In {where}, replace filename: with:\n"
            "    providers:\n"
            "      file:\n"
            f"        directory: {suggested}\n"
            "        watch: true\n"
            "Traefik must be restarted after a static configuration change.")

    host_dir = None
    if o.dynamic_dir:
        host_dir = o.dynamic_dir
    elif directory:
        host_dir = host_path_for(c, directory)
        if not host_dir:
            blockers.append(
                f"Traefik's file provider watches {directory} inside the container, but that directory is\n"
                "not a host bind mount, so ZeroStack's containers cannot share it.\n"
                "Mount a host directory into Traefik, for example:\n"
                f"    -v /srv/traefik-dynamic:{directory}\n"
                f"and configure providers.file.directory: {directory}.")
    elif filename:
        pass  # blocker already added
    elif cfg.get("config_missing"):
        blockers.append(traefik_missing_config_message(c))
    elif cfg.get("parse_error"):
        blockers.append(
            f"Could not read Traefik's static configuration ({cfg['parse_error']}); ZeroStack cannot find\n"
            "the file provider directory. Fix the configuration, or pass --dynamic-dir /host/path")
    else:
        where = config_file or "Traefik static configuration"
        blockers.append(
            "Traefik has no file provider directory configured.\n"
            f"In {where}, add:\n"
            "    providers:\n"
            "      file:\n"
            "        directory: /etc/traefik/dynamic\n"
            "        watch: true\n"
            "and mount that directory from the host (or use a path you prefer). Traefik must be\n"
            "restarted after a static configuration change.")

    if host_dir:
        if not os.path.isdir(host_dir):
            blockers.append(f"The Traefik dynamic directory {host_dir} does not exist on this host.")
        else:
            findings.append(f"Traefik file provider: directory {directory or host_dir} (host {host_dir}), watch: {'false' if cfg.get('watch') is False else 'true'}")
    if directory and not host_dir:
        findings.append(f"Traefik file provider: directory {directory} (not mapped to a host bind mount)")

    try:
        entrypoint = find_traefik_entrypoint(cfg, c, o)
        findings.append(f"HTTPS entry point: {entrypoint}")
    except Fail as e:
        blockers.append(str(e))
        entrypoint = o.entrypoint or ""

    try:
        resolver = find_traefik_resolver(cfg, o)
        findings.append("Certificate resolver: " + (resolver if resolver else "none (certificates come from files)"))
    except Fail as e:
        blockers.append(str(e))
        resolver = ""

    target_ports = published_container_ports(c, o.https_port) or ["443"]
    probe_addr = f"{name}:{target_ports[0]}"
    findings.append(f"Shared network: {network} (subnet {', '.join(subnets)})")
    findings.append(f"Trusted proxy: container \"{name}\" (its addresses are followed when it restarts)")

    chown_dir = host_dir if host_dir and os.path.isdir(host_dir) and not writable_by_uid_65532(host_dir) else None
    chown_info, chown_notes = None, []
    if chown_dir:
        st = os.stat(chown_dir)
        chown_info = {"uid": st.st_uid, "gid": st.st_gid, "mode": stat.S_IMODE(st.st_mode)}
        chown_notes = write_access_notes(chown_dir, st)
    return {
        "mode": "traefik",
        "container": c,
        "container_name": name,
        "network": network,
        "trusted_proxies": name,
        "dynamic_dir": host_dir,
        "dynamic_dir_container": directory,
        "containers": containers,
        "entrypoint": entrypoint,
        "cert_resolver": resolver,
        "probe_addr": probe_addr,
        "findings": findings,
        "blockers": blockers,
        "chown_dir": chown_dir,
        "chown_info": chown_info,
        "chown_notes": chown_notes,
        "owner_file": os.path.join(o.dir, TRAEFIK_OWNER_FILE),
        "panel_route_file": os.path.join(host_dir, PANEL_ROUTE_FILE) if host_dir else None,
    }


# --- Docker Caddy -------------------------------------------------------------------------


def caddy_request(image, network, url, method="GET", body=None):
    cmd = ["docker", "run", "--rm", "-i", "--network", network, "--entrypoint", "/usr/bin/curl", image,
           "-sS", "--max-time", "5", "-X", method, "-w", "\n%{http_code}"]
    if body is not None:
        cmd += ["-H", "Content-Type: application/json", "--data-binary", "@-"]
    cmd.append(url)
    p = run(cmd, input_text=body)
    if p.returncode in (125, 126, 127):
        raise Fail(f"the Caddy image {image} has no /usr/bin/curl, which the installer uses to ask Caddy's admin API. "
                   "Set it up by hand: deploy/compose/caddy/README.md. Nothing was changed.")
    if p.returncode != 0:
        return None, None
    text = p.stdout
    if "\n" not in text:
        return None, None
    resp, code = text.rsplit("\n", 1)
    try:
        return int(code), resp
    except ValueError:
        return None, None


def caddy_candidates(c, network):
    net = ((c.get("NetworkSettings") or {}).get("Networks") or {}).get(network) or {}
    aliases = list(net.get("Aliases") or [])
    cname = container_name(c)
    out = []
    for h in aliases + [cname, "caddy"]:
        if h and h not in out:
            out.append(h)
    return out


def caddy_route_conflicts(routes, domain, path=""):
    out = []
    if not isinstance(routes, list):
        return out
    for idx, route in enumerate(routes):
        if not isinstance(route, dict):
            continue
        rid = route.get("@id", "")
        if rid == PANEL_ROUTE_ID:
            out.append(f"{path}/{idx} (@id {PANEL_ROUTE_ID})")
        for m in route.get("match") or []:
            if not isinstance(m, dict):
                continue
            hosts = m.get("host")
            if isinstance(hosts, list):
                for h in hosts:
                    hl = str(h).lower()
                    if hl == domain or (hl.startswith("*.") and domain.endswith(hl[1:])):
                        out.append(f"{path}/{idx}" + (f" (@id {rid})" if rid else "") + f" rule host {h}")
        if isinstance(route.get("routes"), list):
            out.extend(caddy_route_conflicts(route["routes"], domain, f"{path}/{idx}/routes"))
    return out


def caddy_pick_server(servers, c, o):
    target_ports = published_container_ports(c, o.https_port) or ["443"]
    matching = []
    for name, cfg in servers.items():
        if not isinstance(cfg, dict):
            continue
        listen = cfg.get("listen") or []
        if isinstance(listen, str):
            listen = [listen]
        ports = [port_from_address(a) for a in listen]
        if any(p in target_ports for p in ports):
            matching.append(name)
    if len(matching) == 1:
        return matching[0]
    if "srv0" in matching:
        return "srv0"
    if len(servers) == 1:
        return next(iter(servers))
    if "srv0" in servers and not matching:
        return "srv0"
    choices = sorted(matching if matching else servers.keys())
    if o.yes:
        raise Fail(f"could not tell which Caddy HTTP server serves port {o.https_port} "
                   f"(candidates: {', '.join(choices)}). Nothing was changed.")
    return choices[ask_choice(f"Which Caddy HTTP server serves port {o.https_port}?", choices)]


def detect_caddy(c, o):
    name = container_name(c)
    image = (c.get("Config") or {}).get("Image") or "?"
    admin_network = f"{o.project}-caddy-admin"
    network = choose_network(c, o, "Caddy", exclude=(admin_network,))
    subnets = network_subnets(network)
    findings = [f'Existing web server: Docker container "{name}" (image {image}) holds port {o.https_port if published_container_ports(c, o.https_port) else o.http_port}']
    findings.append(f"Shared network: {network} (subnet {', '.join(subnets)})")
    findings.append(f"Trusted proxy: container \"{name}\" (its addresses are followed when it restarts)")
    blockers = []
    candidates = caddy_candidates(c, network)
    caddyfile = config_location(c, "/etc/caddy/Caddyfile")
    # Any answer on the shared network means the admin API is reachable by every container
    # there, regardless of what works on the private admin network.
    exposed = ""
    for cand in candidates:
        code, _ = caddy_request(image, network, f"http://{cand}:2019/config/")
        if code is not None:
            exposed = cand
            break
    admin_url = "http://caddy-admin:2019"
    servers = None
    internal_problem = ""
    net_inspect = docker("network", "inspect", admin_network)
    if net_inspect.returncode == 0:
        net_is_internal = False
        try:
            net_meta = json.loads(net_inspect.stdout)[0]
            net_is_internal = bool(net_meta.get("Internal"))
        except (json.JSONDecodeError, IndexError, TypeError):
            net_is_internal = False
        if not net_is_internal:
            internal_problem = (f"Docker network \"{admin_network}\" is not internal; recreate it with `docker network create --internal {admin_network}`.")
        else:
            code, body = caddy_request(image, admin_network, admin_url + "/config/apps/http/servers/")
            if code == 200 and body:
                try:
                    parsed = json.loads(body)
                except json.JSONDecodeError:
                    parsed = None
                if isinstance(parsed, dict):
                    servers = parsed
            if servers is None:
                internal_problem = (f"Caddy's admin API is not reachable on the internal admin network \"{admin_network}\" at {admin_url}.")
    else:
        internal_problem = f"The dedicated internal admin network \"{admin_network}\" does not exist."
    if exposed or servers is None:
        lines = []
        if exposed:
            lines.append(f"Caddy's admin API is reachable from the shared network \"{network}\" (via {exposed}:2019); it must listen only on the internal admin network.")
        if internal_problem:
            lines.append(internal_problem)
        lines += [
            "Isolate Caddy's admin API on a dedicated internal network. Add it permanently to Caddy's own Compose file (or docker run definition); `docker network connect` alone is temporary and is lost when Caddy is recreated.",
            "Create the internal network once:",
            f"    docker network create --internal {admin_network}",
            "Add it to Caddy's own Compose file, keeping its existing networks and adding the alias caddy-admin (example service name caddy):",
            "    services:",
            "      caddy:",
            "        networks:",
            f"          {admin_network}:",
            "            aliases: [caddy-admin]",
            "    networks:",
            f"      {admin_network}:",
            "        external: true",
            f"Apply with `docker compose up -d` in Caddy's project; for a `docker run` Caddy, keep its existing network and add the internal one with its own alias every time it starts:",
            f"    docker run ... --network {network} --network name={admin_network},alias=caddy-admin ...",
            f"In {caddyfile}, replace the admin address with:",
            "    {",
            "        admin caddy-admin:2019 {",
            "            origins caddy-admin:2019",
            "        }",
            "    }",
            "Caddy must be restarted for the changed admin address to take effect; then run the installer again.",
        ]
        blockers.append("\n".join(lines))
        return {
            "mode": "caddy", "container": c, "container_name": name, "network": network,
            "admin_network": admin_network, "trusted_proxies": name, "findings": findings,
            "blockers": blockers, "admin_url": None, "server": None, "probe_addr": None, "chown_dir": None,
        }
    findings.append(f"Caddy admin network: {admin_network} (internal, separate from {network})")
    findings.append(f"Caddy admin API: {admin_url} (only on network {admin_network})")
    try:
        server = caddy_pick_server(servers, c, o)
        findings.append(f"Caddy HTTP server: {server}")
    except Fail as e:
        blockers.append(str(e))
        server = ""
    routes_code, routes_body = caddy_request(image, admin_network, f"{admin_url}/config/apps/http/servers/{server}/routes") if server else (None, None)
    routes = []
    if routes_code == 200 and routes_body:
        try:
            routes = json.loads(routes_body)
        except json.JSONDecodeError:
            pass
    target_ports = published_container_ports(c, o.https_port) or ["443"]
    probe_addr = f"{name}:{target_ports[0]}"
    return {
        "mode": "caddy",
        "container": c,
        "container_name": name,
        "network": network,
        "admin_network": admin_network,
        "trusted_proxies": name,
        "findings": findings,
        "blockers": blockers,
        "admin_url": admin_url,
        "server": server,
        "routes": routes,
        "probe_addr": probe_addr,
        "chown_dir": None,
        "caddyfile": caddyfile,
    }

# --- environment detection and plan -------------------------------------------------------


def address_conflicts(d, domain):
    """Where the existing web server already uses the name."""
    if d["mode"] == "traefik":
        found = traefik_conflicts(d["dynamic_dir"], domain) + label_conflicts(d["containers"], domain)
        return [f"{path}:{line}: {rule}" if line else f"{path}: {rule}" for path, line, rule in found]
    if d["mode"] == "caddy":
        return caddy_route_conflicts(d["routes"], domain)
    return []


def host_unsupported(findings, port, names):
    low = " ".join(names).lower()
    if "traefik" in low:
        kind = "Traefik running directly on the host"
    elif "caddy" in low:
        kind = "Caddy running directly on the host"
    elif any(n in low for n in ("nginx", "apache", "httpd", "openresty", "haproxy", "lighttpd")):
        kind = names[0] if names else "another web server"
    else:
        kind = "another program" + (f" ({', '.join(names)})" if names else "")
    msg = (
        f"Port {port} is in use by {kind}.\n"
        "ZeroStack's installer can set itself up next to a Docker-based Traefik or Caddy in this\n"
        "release; a web server running directly on the host is only recognised, not configured.\n"
        "Follow deploy/compose/caddy/README.md, deploy/compose/traefik/README.md or\n"
        "deploy/systemd/README.md, or stop that server and run the installer again.\n"
        "Nothing was installed and nothing was changed."
    )
    return {"mode": "unsupported", "findings": findings, "message": msg}


def detect_environment(o):
    containers = containers_running()
    http_owners = port_owners(containers, o.http_port)
    https_owners = port_owners(containers, o.https_port)
    owner_map = {}
    for c in https_owners + http_owners:
        owner_map[c.get("Id")] = c
    owners = list(owner_map.values())
    busy_ports = [p for p in (o.http_port, o.https_port)
                  if port_busy(p) or (p == o.http_port and http_owners) or (p == o.https_port and https_owners)]
    if not owners:
        if not busy_ports:
            return {"mode": "standalone"}
        # A process on the host owns a port; possibly a Docker container in host network mode.
        names = []
        for p in busy_ports:
            for n in host_process_names(p):
                if n not in names:
                    names.append(n)
        findings = ["Found:", f"  Port {busy_ports[0]} is in use" + (f" by {', '.join(names)}." if names else ".")]
        d = host_unsupported(findings, busy_ports[0], names)
        return d
    if o.proxy == "standalone":
        raise Fail(f"port {busy_ports[0]} is in use; a standalone installation needs ports {o.http_port} and {o.https_port} free")
    if o.proxy and o.proxy not in ("traefik", "caddy"):
        return host_unsupported(
            ["Found:", f'  Existing web server on port {busy_ports[0] if busy_ports else o.https_port}.'],
            busy_ports[0] if busy_ports else o.https_port, [o.proxy, owners[0].get("Config", {}).get("Image", "")])
    if o.proxy:
        selected = [c for c in owners if classify_container(c) == o.proxy]
        if not selected:
            kinds = ", ".join(sorted(set(classify_container(c) for c in owners)))
            raise Fail(f"--proxy {o.proxy} was given, but the port is held by {kinds} container(s), not {o.proxy}. Nothing was changed.")
    else:
        selected = owners
    if len(selected) > 1:
        names = [f'{classify_container(c)}: {container_name(c)}' for c in selected]
        if o.yes:
            raise Fail(f'several Docker containers hold ports {o.http_port}/{o.https_port} ({"; ".join(names)}); '
                       "stop all but one or pass --proxy traefik|caddy. Nothing was changed.")
        idx = ask_choice(f"Several containers hold ports {o.http_port}/{o.https_port}. Which one is the web server?", names)
        selected = [selected[idx]]
    c = selected[0]
    kind = classify_container(c)
    if kind == "other":
        image = (c.get("Config") or {}).get("Image") or "unknown"
        findings = ["Found:", f'  Docker container "{container_name(c)}" (image {image}) holds port {busy_ports[0] if busy_ports else o.https_port}.',
                    f"  ZeroStack cannot configure this web server automatically."]
        msg = (
            f'Port {busy_ports[0] if busy_ports else o.https_port} is in use by Docker container '
            f'"{container_name(c)}" (image {image}).\n'
            "ZeroStack's installer can set itself up next to a Docker-based Traefik or Caddy in this\n"
            "release; this server is only recognised, not configured automatically.\n"
            "See deploy/compose/caddy/README.md or deploy/compose/traefik/README.md, or stop that\n"
            "container and run the installer again. Nothing was installed and nothing was changed."
        )
        return {"mode": "unsupported", "findings": findings, "message": msg}
    if kind == "traefik":
        return detect_traefik(c, o, containers)
    return detect_caddy(c, o)


def build_plan(d, o, preview, preview_note):
    mode = d["mode"]
    continuing = incomplete_install(o.dir)
    findings = list(d.get("findings") or [])
    plan = []
    not_touch = []
    if mode == "standalone":
        findings = ["Found:", f"  Ports {o.http_port} and {o.https_port} are free: no existing web server."]
        plan = [
            "Will do:",
            (f"  - Continue the unfinished installation in {o.dir} (compose.yml, Caddyfile and .env refreshed; secret key and volumes kept)" if continuing
             else f"  - Create {o.dir} with compose.yml, Caddyfile and .env (mode 0600)"),
            f"  - Start ZeroStack with its own Caddy on ports {o.http_port} and {o.https_port}",
            f"  - Image: {o.image}",
            f"  - Data: Docker volumes {o.project}_*",
        ]
        not_touch = [
            "Will not touch:",
            "  - Anything outside the new directory, its containers, volumes and network",
        ]
    else:
        role = "Traefik" if mode == "traefik" else "Caddy"
        findings = ["Found:"] + ["  " + f for f in findings]
        plan = ["Will do:"]
        if mode == "traefik":
            if d.get("chown_dir"):
                info = d.get("chown_info") or {}
                uid, gid = info.get("uid", 0), info.get("gid", 0)
                plan.append(f"  - Change the owner of {d['chown_dir']} from owner {uid_label(uid)}, group {gid_label(gid)}, "
                            f"mode {info.get('mode', 0):04o}, to UID 65532: chown 65532 {d['chown_dir']}")
                plan.append(f"    (the group {gid_label(gid)} stays, so its members keep access; the directory only, not the files in it; Traefik needs no restart)")
                plan.append(f"    Original owner, group and mode are saved in {d['owner_file']} and restored by the removal guide.")
                for note in d.get("chown_notes") or []:
                    plan.append("  Note: " + note)
            plan.append(f"  - Write the panel route file {d['panel_route_file']} (new file, router/service zero-panel)")
        else:
            plan.append(f"  - Add the panel route (id zero-panel) to Caddy HTTP server \"{d['server']}\" through its admin API")
        plan += [
            (f"  - Continue the unfinished installation in {o.dir} (compose.yml and .env refreshed; secret key and volumes kept)" if continuing
             else f"  - Create {o.dir} with compose.yml and .env (mode 0600)"),
            f"  - Start ZeroStack containers on network \"{d['network']}\" as {o.project}-control-1 and {o.project}-origin-1",
            f"  - Image: {o.image}",
            f"  - Data: Docker volumes {o.project}_*",
        ]
        not_touch = [
            "Will not touch:",
            f"  - The existing {role} container \"{d['container_name']}\" and its configuration; it is not stopped or restarted",
        ]
        if mode == "traefik":
            not_touch.append(f"  - Other files in {d['dynamic_dir']}")
        else:
            not_touch.append("  - Caddy's Caddyfile and its existing routes")
        not_touch.append("  - Other containers, volumes or networks")
        if mode == "caddy":
            plan.append("  Note: Caddy forgets what its admin API was told when its Caddyfile is loaded again. The")
            plan.append("  installer ends with the lines for your Caddyfile that keep the panel reachable.")
    if preview_note:
        plan.append("  Note: " + preview_note)
    return findings, plan, not_touch


# --- installation -------------------------------------------------------------------------


def compose(dir_path, *args):
    return subprocess.run(["docker", "compose", *args], cwd=dir_path, text=True, capture_output=True)


def valid_release_ref(ref):
    """A version tag that can identify a GitHub release (vX.Y.Z or vX.Y.Z-rc.N)."""
    return ref.startswith("v") and VERSION_RE.match(ref[1:]) is not None


def latest_tag_from_url(effective_url):
    """Return the tag an effective GitHub releases/latest URL points to; never a pre-release."""
    if not effective_url:
        return ""
    tag = effective_url.rstrip("/").rsplit("/", 1)[-1]
    if not valid_release_ref(tag) or "-rc." in tag:
        return ""
    return tag


def resolve_latest_tag():
    url = f"https://github.com/{REPO}/releases/latest"
    p = run(["curl", "-fsSL", "--proto", "=https", "--proto-redir", "=https", "-o", "/dev/null",
             "-w", "%{url_effective}", url])
    tag = latest_tag_from_url((p.stdout or "").strip()) if p.returncode == 0 else ""
    if not tag:
        raise Fail("could not find the latest stable release. Is the server online? "
                   "Pass --version X.Y.Z, or use --source for a local checkout. Nothing was changed.")
    return tag


def parse_release_sums(text):
    sums = {}
    for line in text.splitlines():
        line = line.strip()
        if not line:
            continue
        parts = line.split(None, 1)
        if len(parts) != 2 or not re.fullmatch(r"[0-9a-f]{64}", parts[0]):
            raise Fail("the release's SHA256SUMS has an invalid line")
        name = parts[1].strip().lstrip("*")
        if not name or name in (".", "..") or "/" in name or "\\" in name:
            raise Fail(f"the release's SHA256SUMS has an invalid file name: {name!r}")
        sums[name] = parts[0]
    return sums


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def download_release_asset(o, asset, dest):
    url = f"{o.release_base}/{asset}"
    p = run(["curl", "-fsSL", "--proto", "=https", "--proto-redir", "=https", "--max-time", "120", url, "-o", dest])
    if p.returncode != 0:
        raise Fail(f"could not download {asset} for release {o.asset_ref}")


def fetch_release_sums(o):
    fd, tmp = tempfile.mkstemp(prefix="zs-release-sums-")
    os.close(fd)
    try:
        download_release_asset(o, RELEASE_SHA256SUMS, tmp)
        with open(tmp, encoding="utf-8") as f:
            return parse_release_sums(f.read())
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass


def fetch_release_text(o, asset):
    expected = (o.release_sums or {}).get(asset)
    if not expected:
        raise Fail(f"release {o.asset_ref} has no SHA256SUMS entry for {asset}")
    fd, tmp = tempfile.mkstemp(prefix="zs-release-file-")
    os.close(fd)
    try:
        download_release_asset(o, asset, tmp)
        if sha256_file(tmp) != expected:
            raise Fail(f"checksum mismatch for {asset} in release {o.asset_ref}")
        with open(tmp, encoding="utf-8") as f:
            return f.read()
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass


def fetch_release_verified(o, asset, dest):
    expected = (o.release_sums or {}).get(asset)
    if not expected:
        raise Fail(f"release {o.asset_ref} has no SHA256SUMS entry for {asset}")
    part = dest + ".part"
    try:
        download_release_asset(o, asset, part)
        if sha256_file(part) != expected:
            raise Fail(f"checksum mismatch for {asset} in release {o.asset_ref}")
        os.replace(part, dest)
    finally:
        try:
            os.unlink(part)
        except OSError:
            pass


def prepare_release(o, continuing, dir_path):
    """Pin a normal install to a verified release tag, checksums and image digest.

    --source and ZEROSTACK_IMAGE are local/development paths and keep their old behaviour.
    """
    if o.source or os.environ.get("ZEROSTACK_IMAGE"):
        o.asset_ref = resolve_asset_ref(o, continuing)
        return
    ref = marker_ref(dir_path) if continuing else ""
    if ref == "main":
        o.asset_ref = "main"
        return
    if ref and not valid_release_ref(ref):
        ref = ""
    if not ref:
        if o.version:
            ref = f"v{o.version}"
        else:
            ref = resolve_latest_tag()
    if not valid_release_ref(ref):
        raise Fail(f"release tag {ref!r} is not valid")
    o.asset_ref = ref
    o.release_base = f"https://github.com/{REPO}/releases/download/{ref}"
    o.release_sums = fetch_release_sums(o)
    required = [RELEASE_IMAGE_DIGEST, *RELEASE_ASSETS.values()]
    missing = [name for name in required if name not in o.release_sums]
    if missing:
        raise Fail(f"release {ref}'s SHA256SUMS is missing: {', '.join(missing)}")
    digest = fetch_release_text(o, RELEASE_IMAGE_DIGEST).strip()
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise Fail(f"release {ref} has an invalid IMAGE_DIGEST")
    o.release_digest = digest
    o.resolved_image = f"{IMAGE_NAME}:{ref[1:]}@{digest}"


def verify_release_image(o):
    if not o.release_digest:
        return
    p = docker("image", "inspect", "--format", "{{json .RepoDigests}}", o.image)
    try:
        digests = json.loads((p.stdout or "").strip() or "[]") if p.returncode == 0 else []
    except json.JSONDecodeError:
        digests = []
    wanted = "@" + o.release_digest
    if not any(isinstance(d, str) and d.endswith(wanted) for d in digests):
        raise Fail(f"the downloaded image does not match the release digest {o.release_digest}; nothing was changed")


def fetch_asset(rel, o, dest):
    if o.source:
        src = os.path.join(o.source, rel)
        if not os.path.isfile(src):
            raise Fail(f"{rel} was not found in --source {o.source}")
        shutil.copyfile(src, dest)
    elif o.release_base:
        asset = RELEASE_ASSETS.get(rel)
        if not asset:
            raise Fail(f"{rel} is not a release installer file")
        fetch_release_verified(o, asset, dest)
    else:
        url = f"https://raw.githubusercontent.com/{REPO}/{o.ref}/{rel}"
        p = run(["curl", "-fsSL", "--proto", "=https", url, "-o", dest])
        if p.returncode != 0:
            raise Fail(f"could not download {rel} ({o.ref})")


def marker_ref(dir_path):
    try:
        with open(os.path.join(dir_path, INCOMPLETE_MARKER), encoding="utf-8") as f:
            for line in f:
                key, sep, value = line.strip().partition("=")
                if sep and key == "ref":
                    return value
    except OSError:
        pass
    return ""


def image_version_ref(o):
    """Tag ref of the installed image's org.opencontainers.image.version label; "" when not a version."""
    p = docker("image", "inspect", "--format", '{{ index .Config.Labels "org.opencontainers.image.version" }}', o.image)
    if p.returncode != 0:
        return ""
    value = (p.stdout or "").strip()
    if value.startswith("v"):
        value = value[1:]
    if not VERSION_RE.match(value):
        return ""
    return "v" + value


def valid_asset_ref(ref):
    if ref == "main":
        return True
    return ref.startswith("v") and VERSION_RE.match(ref[1:]) is not None


def resolve_asset_ref(o, continuing):
    if continuing:
        stored = marker_ref(o.dir)
        if stored and valid_asset_ref(stored):
            return stored
    if o.version:
        return f"v{o.version}"
    return image_version_ref(o) or "main"


def write_env_file(path, lines):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    os.chmod(path, 0o600)


def traefik_panel_route(d, o):
    eps = [e.strip() for e in d["entrypoint"].split(",") if e.strip()]
    ep_list = "[" + ", ".join(eps) + "]"
    tls = "{}" if not d["cert_resolver"] else "{certResolver: " + d["cert_resolver"] + "}"
    return (
        "http:\n"
        "  routers:\n"
        f"    {PANEL_ROUTE_ID}:\n"
        f"      rule: Host(`{o.domain}`)\n"
        f"      entryPoints: {ep_list}\n"
        f"      service: {PANEL_ROUTE_ID}\n"
        f"      tls: {tls}\n"
        "  services:\n"
        f"    {PANEL_ROUTE_ID}:\n"
        "      loadBalancer:\n"
        "        servers:\n"
        "          - url: \"http://zerostack-control:8080\"\n"
    )


def write_traefik_panel_route(d, o):
    path = d["panel_route_file"]
    if os.path.exists(path):
        raise Fail(f"{path} already exists; ZeroStack will not overwrite it. Nothing was installed.")
    data = traefik_panel_route(d, o).encode()
    tmp = ""
    try:
        fd, tmp = tempfile.mkstemp(prefix="." + os.path.basename(path) + ".", suffix=".tmp", dir=os.path.dirname(path) or ".")
        with os.fdopen(fd, "wb") as f:
            f.write(data)
        os.chmod(tmp, 0o644)
        os.replace(tmp, path)
    except OSError as e:
        if tmp:
            try:
                os.unlink(tmp)
            except OSError:
                pass
        raise Fail(f"could not write {path}: {e}")


def caddy_add_panel_route(d, o):
    route = {
        "@id": PANEL_ROUTE_ID,
        "match": [{"host": [o.domain]}],
        "handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "zerostack-control:8080"}]}],
        "terminal": True,
    }
    image = (d["container"].get("Config") or {}).get("Image") or ""
    network = d["admin_network"]
    base = f"{d['admin_url']}/config/apps/http/servers/{quote(d['server'], safe='')}"
    body = json.dumps(route)
    code, resp = caddy_request(image, network, base + "/routes/0", "PUT", body)
    if not code or not (200 <= code < 300):
        code, resp = caddy_request(image, network, base + "/routes", "PUT", json.dumps([route]))
    if not code or not (200 <= code < 300):
        raise Fail(f"Caddy refused the panel route (HTTP {code}). Nothing was installed.")


def caddy_remove_panel_route(d):
    if not d.get("admin_url"):
        return
    image = (d["container"].get("Config") or {}).get("Image") or ""
    caddy_request(image, d["admin_network"], f"{d['admin_url']}/id/{PANEL_ROUTE_ID}", "DELETE")


def parse_setup_details(text, now=None):
    """The one-time code and its expiry from control's log line, as "HH:MM UTC"."""
    code = ""
    matches = re.findall(r'"setup_code":"([^"]+)"', text)
    if matches:
        code = matches[-1]
    else:
        matches = re.findall(r'setup_code[=:]\s*"?([A-Za-z0-9_-]+)"?', text)
        if matches:
            code = matches[-1]
    expires = ""
    if code:
        matches = re.findall(r'"setup_expires":"([^"]+)"', text)
        if matches:
            try:
                expires = datetime.fromisoformat(matches[-1].replace("Z", "+00:00")).astimezone(timezone.utc).strftime("%H:%M UTC")
            except ValueError:
                pass
        if not expires:
            matches = re.findall(r"valid until (\d{2}:\d{2} UTC)", text)
            if matches:
                expires = matches[-1]
        if not expires:
            expires = ((now or datetime.now(timezone.utc)) + timedelta(minutes=30)).strftime("%H:%M UTC")
    return code, expires


def setup_details_from_logs(dir_path):
    p = compose(dir_path, "logs", "--no-log-prefix", "control")
    text = (p.stdout or "") + (p.stderr or "")
    return parse_setup_details(text)


def setup_code_from_logs(dir_path):
    return setup_details_from_logs(dir_path)[0]


def compose_up(dir_path):
    return compose(dir_path, "up", "-d", "--wait", "--wait-timeout", "180")


def existing_env_value(dir_path, key):
    try:
        with open(os.path.join(dir_path, ".env"), encoding="utf-8") as f:
            for line in f:
                name, sep, value = line.strip().partition("=")
                if sep and name == key:
                    return value.strip()
    except OSError:
        pass
    return ""


def secret_env_values(env_lines):
    """Values of secret-looking .env keys; ports, hosts and image names stay readable in errors."""
    values = []
    for line in env_lines:
        if line.startswith("#") or "=" not in line:
            continue
        name, value = line.split("=", 1)
        if any(word in name.upper() for word in ("SECRET", "KEY", "TOKEN", "PASSWORD", "PASSWD")) and value:
            values.append(value)
    return values


def mask_secret_text(text, values):
    """Masks setup codes, secret values and long tokens in text shown to the user."""
    text = re.sub(r"(?i)(setup[_ ]?code[\"'\s:=]+)[A-Za-z0-9_-]{4,}", r"\1***", text)
    for value in sorted({v for v in values if v}, key=len, reverse=True):
        pattern = r"(?<![A-Za-z0-9_])" + re.escape(value) + r"(?![A-Za-z0-9_])"
        text = re.sub(pattern, "***", text)
    text = re.sub(r"(?<![A-Za-z0-9_-])[A-Za-z0-9_-]{28,}={0,2}(?![A-Za-z0-9_-])", "***", text)
    return text


def compose_error_details(result, values):
    raw = "\n".join(part for part in (result.stderr or "", result.stdout or "") if part and part.strip())
    raw = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", raw)
    lines = []
    for raw_line in raw.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        if re.fullmatch(r"(?:Container|Network|Volume) \S+ (?:Starting|Waiting|Created|Running|Stopping|Removing|Stopped|Removed|Healthy|Unhealthy)", line):
            continue
        masked = mask_secret_text(line, values)
        if not lines or lines[-1] != masked:
            lines.append(masked)
    return lines[-6:]


def compose_failure_kind(result):
    output = ((result.stderr or "") + "\n" + (result.stdout or "")).lower()
    if re.search(r"unhealthy|dependency failed to start|did not become healthy|wait-timeout|health check|healthcheck", output):
        return "unhealthy"
    return "start"


def report_compose_failure(dir_path, result, env_values):
    kind = compose_failure_kind(result)
    lines = compose_error_details(result, env_values)
    say("")
    if kind == "unhealthy":
        say("The containers started but did not become healthy in time.")
    else:
        say("Docker could not start the containers.")
    if lines:
        say("Docker said:")
        for line in lines:
            say(f"  {line}")
    down = compose(dir_path, "down", "--remove-orphans")
    if down.returncode != 0:
        say("The containers could not be stopped cleanly; the next run will try again.")
    say(f"The folder {dir_path} and its volumes are kept (no data was deleted); fix the cause above and run the same command again to continue.")


def install(o, d, preview):
    say("")
    os.umask(0o077)
    dir_path = o.dir
    continuing = incomplete_install(dir_path)
    undo = []  # what brings back the state before, last thing first; empty once containers start
    try:
        if continuing:
            say(f"Continuing the unfinished installation in {dir_path}.")
            os.makedirs(dir_path, mode=0o700, exist_ok=True)
        else:
            os.makedirs(dir_path, mode=0o700, exist_ok=False)
            undo.append(lambda: shutil.rmtree(dir_path, ignore_errors=True))
        if not os.environ.get("ZEROSTACK_IMAGE"):
            if not o.source:
                prepare_release(o, continuing, dir_path)
            with Working("Getting the image", "Image is here"):
                p = docker("pull", "-q", o.image)
                if p.returncode != 0:
                    raise Fail(f"could not get {o.image}")
                verify_release_image(o)
            if o.source:
                o.asset_ref = resolve_asset_ref(o, continuing)
        else:
            o.asset_ref = resolve_asset_ref(o, continuing)
        if d["mode"] == "standalone":
            fetch_asset("deploy/compose/standalone/compose.yml", o, os.path.join(dir_path, "compose.yml"))
            fetch_asset("deploy/compose/standalone/Caddyfile", o, os.path.join(dir_path, "Caddyfile"))
            os.chmod(os.path.join(dir_path, "Caddyfile"), 0o644)
        elif d["mode"] == "traefik":
            fetch_asset("deploy/compose/traefik/compose.yml", o, os.path.join(dir_path, "compose.yml"))
        elif d["mode"] == "caddy":
            fetch_asset("deploy/compose/caddy/compose.yml", o, os.path.join(dir_path, "compose.yml"))
        os.chmod(os.path.join(dir_path, "compose.yml"), 0o644)

        key = existing_env_value(dir_path, "ZEROSTACK_SECRET_KEY") if continuing else ""
        if len(key) < 40:
            with Working("Making the secret key", "Secret key made"):
                p = docker("run", "--rm", "--network", "none", o.image, "admin", "gen-key")
                key = (p.stdout or "").strip()
                if p.returncode != 0 or len(key) < 40:
                    raise Fail("could not create the secret key")

        env_lines = [
            "# Keep an offline copy of this file: without the secret key, stored secrets and the database backup cannot be read.",
            f"ZEROSTACK_SECRET_KEY={key}",
            f"ZEROSTACK_PANEL_HOST={o.domain}",
            "# Public addresses of this machine, separated by commas; used to tell whether a site's DNS points here.",
            f"ZEROSTACK_PUBLIC_IPS={o.ip}",
            f"ZEROSTACK_IMAGE={o.image}",
            f"ZEROSTACK_PREVIEW_HOST={preview}",
        ]
        if d["mode"] == "standalone":
            env_lines += [
                f"ZEROSTACK_HTTP_PORT={o.http_port}",
                f"ZEROSTACK_HTTPS_PORT={o.https_port}",
                f"ZEROSTACK_CADDY_OPTION={os.environ.get('ZEROSTACK_CADDY_OPTION', '')}",
            ]
        elif d["mode"] == "traefik":
            env_lines += [
                f"ZEROSTACK_PROXY_NETWORK={d['network']}",
                f"TRAEFIK_DYNAMIC_DIR={d['dynamic_dir']}",
                f"ZEROSTACK_TRAEFIK_ENTRYPOINTS={d['entrypoint']}",
                f"ZEROSTACK_TRAEFIK_CERT_RESOLVER={d['cert_resolver']}",
                f"ZEROSTACK_PROBE_ADDR={d['probe_addr']}",
                f"ZEROSTACK_TRUSTED_PROXIES={d['trusted_proxies']}",
            ]
        elif d["mode"] == "caddy":
            env_lines += [
                f"ZEROSTACK_PROXY_NETWORK={d['network']}",
                f"ZEROSTACK_CADDY_ADMIN_NETWORK={d['admin_network']}",
                f"ZEROSTACK_CADDY_ADMIN={d['admin_url']}",
                f"ZEROSTACK_CADDY_SERVER={d['server']}",
                f"ZEROSTACK_PROBE_ADDR={d['probe_addr']}",
                f"ZEROSTACK_TRUSTED_PROXIES={d['trusted_proxies']}",
            ]
        env_lines.append(f"# Every other setting: https://github.com/{REPO}/blob/main/deploy/CONFIGURATION.md")
        write_env_file(os.path.join(dir_path, ".env"), env_lines)
        secret_values = secret_env_values(env_lines)

        if d["mode"] == "traefik":
            if d.get("chown_dir") and not continuing:
                before = os.stat(d["chown_dir"])
                for note in write_access_notes(d["chown_dir"], before):
                    warn(note)
                os.chown(d["chown_dir"], 65532, -1)
                undo.append(lambda: os.chown(d["chown_dir"], before.st_uid, before.st_gid))
                owner_file = d["owner_file"]
                write_traefik_owner_file(owner_file, d["chown_dir"], before)
                undo.append(lambda: os.unlink(owner_file) if os.path.exists(owner_file) else None)
                if not writable_by_uid_65532(d["chown_dir"]):
                    raise Fail(f"{d['chown_dir']} is not writable for its owner; run `chmod u+rwx {d['chown_dir']}` first")
            if not (continuing and os.path.exists(d["panel_route_file"])):
                write_traefik_panel_route(d, o)
                undo.append(lambda: os.unlink(d["panel_route_file"]))
        elif d["mode"] == "caddy":
            if not continuing:
                caddy_add_panel_route(d, o)
                undo.append(lambda: caddy_remove_panel_route(d))

        if d["mode"] != "standalone":
            done(f"Panel address added to {d['mode'].capitalize()}")
        marker = os.path.join(dir_path, INCOMPLETE_MARKER)
        with open(marker, "w", encoding="utf-8") as f:
            f.write(f"project={o.project}\nmode={d['mode']}\nref={o.ref}\n")
        os.chmod(marker, 0o600)
        undo.clear()
        try:
            with Working("Starting, this can take a minute or two", "Panel and site server started"):
                up = compose_up(dir_path)
                if up.returncode != 0:
                    raise ComposeFailed(up)
        except ComposeFailed as e:
            report_compose_failure(dir_path, e.result, secret_values)
            raise SystemExit(1)
        try:
            os.unlink(marker)
        except OSError as e:
            warn(f"could not remove {marker}: {e}; the next run would continue this installation")
        code, code_expires = setup_details_from_logs(dir_path)
        compose_file = shlex.quote(os.path.join(dir_path, "compose.yml"))
        say("")
        global rail
        if PRETTY:
            rail = False
            print(f"{paint('◆', GREEN)}  {paint('ZeroStack is running', BOLD)}\n")
            box([("Panel", f"https://{o.domain}"), ("One-time code", code or "see the log of control"), ("Settings", f"{dir_path}/.env")])
            say("")
        else:
            say("ZeroStack is running.")
        if d["mode"] in ("traefik", "caddy"):
            say(f"  The existing {d['mode'].capitalize()} was not restarted.")
        say(f"  1. Point {o.domain} to {o.ip or 'this machine'} (DNS A record), if it does not yet.")
        if preview != "off":
            say(f"     The same for {preview}, the address for previews.")
        say(f"  2. Open https://{o.domain}")
        if PRETTY and code:
            say("  3. Create the administrator with the one-time code above")
        else:
            say(f"  3. Create the administrator with this one-time code: {code or 'see: cd ' + dir_path + ' && docker compose logs control'}")
        if code and code_expires:
            say(f"     The one-time code is valid until {code_expires}.")
        say(f"     If it expires, create the administrator now: docker compose -f {compose_file} exec control zerostack admin create")
        say(f"     or get a new code: docker compose -f {compose_file} restart control, then docker compose -f {compose_file} logs control | grep setup_code")
        if d["mode"] == "caddy":
            say("")
            say(f"Add this to your Caddyfile ({d['caddyfile']}), or the panel is gone when Caddy loads it again:")
            say(f"  {o.domain} {{")
            say("      reverse_proxy zerostack-control:8080")
            say("  }")
            say("The sites' routes come back by themselves.")
        say("")
        say("To keep this server safe:")
        for tip in security_advice(f"{dir_path}/.env", (o.http_port, o.https_port)):
            say(f"  - {tip}")
    except BaseException:
        for step in reversed(undo):
            try:
                step()
            except (Fail, OSError) as e:
                print(f"could not be undone: {e}", file=sys.stderr)
        raise


# --- step 1: what is needed -----------------------------------------------------------------


def package_hint(package):
    for tool in ("apt-get", "dnf", "yum", "zypper"):
        if shutil.which(tool):
            return f"{tool} install -y {package}"
    return f"install {package} with the package manager of this system"


DEFAULT_DIR = "/opt/zerostack"
SYSTEMD_SIGNS = ("/etc/systemd/system/zerostack-control.service", "/etc/zerostack/zerostack.env")


def incomplete_install(dir_path):
    return os.path.isfile(os.path.join(dir_path, INCOMPLETE_MARKER))


def existing_installation(containers, ignore_dir=""):
    """Where ZeroStack is on this server already, as lines to show; empty when it is not.

    One server has one ZeroStack: two on the same web server remove each other's routes. Stopped containers
    count too. They are told by the image's own setting and the command, so neither another image name nor
    another project name hides them. Containers of an unfinished attempt in ignore_dir do not count."""
    ignore_real = os.path.realpath(ignore_dir) if ignore_dir and incomplete_install(ignore_dir) else ""
    for c in containers:
        conf = c.get("Config") or {}
        env = dict(e.partition("=")[::2] for e in conf.get("Env") or [])
        if "ZEROSTACK_DATA_DIR" not in env or (conf.get("Cmd") or [""])[0] not in ("control", "origin"):
            continue
        labels = conf.get("Labels") or {}
        working_dir = labels.get("com.docker.compose.project.working_dir")
        if ignore_real and working_dir and os.path.realpath(working_dir) == ignore_real:
            continue
        lines = [f"Docker container {container_name(c)}" + ("" if (c.get("State") or {}).get("Running") else " (stopped)")]
        if working_dir:
            lines.append(f"Folder: {working_dir}")
        if env.get("ZEROSTACK_PANEL_HOST"):
            lines.append(f"Panel: https://{env['ZEROSTACK_PANEL_HOST']}")
        return lines
    for path in SYSTEMD_SIGNS:
        if os.path.exists(path):
            return [f"Installed with systemd: {path}"]
    if not (ignore_real and os.path.realpath(DEFAULT_DIR) == ignore_real):
        if all(os.path.exists(os.path.join(DEFAULT_DIR, f)) for f in ("compose.yml", ".env")):
            return [f"Folder: {DEFAULT_DIR}"]
    return []


def all_containers():
    ids = docker("ps", "-aq").stdout.split()
    if not ids:
        return []
    p = docker("inspect", *ids)  # one that ended since is an error for docker; the others are in the answer
    try:
        return json.loads(p.stdout)
    except json.JSONDecodeError:
        raise Fail((p.stderr or "could not read docker inspect output").strip())


def refuse_second(usable, ignore_dir=""):
    try:
        found = existing_installation(all_containers() if usable else [], ignore_dir)
    except Fail as e:
        die(str(e))
    if found:
        die("ZeroStack is already on this server, and a server can have only one.\n"
            + "".join(f"  {line}\n" for line in found)
            + "One panel manages all sites. Updates are in the panel under Settings.\n"
            "Nothing was changed.")


def basics(o):
    """Everything but the web server: (ok | note | missing, what, how to get it) rows, and whether Docker can be used."""
    rows = []
    add = lambda state, what, how="": rows.append((state, what, how))
    machine = platform.machine().lower()
    if machine in ("x86_64", "amd64", "aarch64", "arm64"):
        add("ok", f"{platform.system()}, {machine}")
    else:
        add("missing", f"A 64-bit processor (x86-64 or ARM64); this one is {machine}", "ZeroStack has no version for it.")
    add("ok", f"Python {platform.python_version()}")
    usable = False
    if not shutil.which("docker"):
        add("missing", "Docker", "https://docs.docker.com/engine/install/")
    else:
        info = docker("info", "--format", "{{.ServerVersion}}|{{.DockerRootDir}}")
        version, _, root = info.stdout.strip().partition("|")
        if info.returncode != 0 or not version:
            add("missing", "Docker is installed but does not answer", "Start it (systemctl start docker), or start this with sudo.")
        else:
            usable = True
            add("ok", f"Docker {version}")
        if docker("compose", "version").returncode == 0:
            add("ok", "Docker Compose")
        else:
            usable = False
            add("missing", "Docker Compose", "https://docs.docker.com/compose/install/")
        if usable:
            place = root if os.path.isdir(root) else "/"
            free = shutil.disk_usage(place).free / 1e9
            if free < 0.5:
                add("missing", f"Room on the disk: {free:.1f} GB free", f"At least 0.5 GB in {place}, better more than 2 GB.")
            else:
                add("note" if free < 2 else "ok", f"Room on the disk: {free:.0f} GB free" if free >= 2 else f"Little room on the disk: {free:.1f} GB free")
    if not o.source and not shutil.which("curl"):
        add("missing", "curl", package_hint("curl"))
    parent = os.path.dirname(os.path.normpath(o.dir))
    while not os.path.isdir(parent):
        parent = os.path.dirname(parent)
    if not os.access(parent, os.W_OK):
        add("missing", f"The right to write to {parent}", "Start this with sudo.")
    continuing = incomplete_install(o.dir)
    if os.path.exists(o.dir):
        if continuing:
            add("note", f"{o.dir} holds an unfinished installation; running the same command continues it")
        else:
            add("missing", f"{o.dir} exists already", "Nothing was changed there. Move it away, or choose another folder with --dir.")
    if usable:
        if docker("volume", "inspect", f"{o.project}_control").returncode == 0:
            if continuing:
                add("note", f"The data volumes of the unfinished installation ({o.project}_*) are kept")
            else:
                add("missing", f"The data of an earlier installation is still there (Docker volume {o.project}_control)", "It was not touched.")
        if not os.environ.get("ZEROSTACK_IMAGE"):
            if docker("manifest", "inspect", o.image).returncode == 0:
                add("ok", f"{o.image} can be downloaded")
            else:
                add("missing", f"{o.image} cannot be downloaded", "Is the server online, and does this version exist?")
    return rows, usable


def check_requirements(o):
    """Shows everything that is needed at once, before any question. Returns the web server to work with."""
    say("Nothing is changed while looking.")
    with Working("Looking", "Looked at this server"):
        rows, usable = basics(o)
    refuse_second(usable, o.dir if incomplete_install(o.dir) else "")
    for state, what, how in rows:
        if state == "ok":
            done(what)
        elif state == "note":
            warn(what)
        else:
            say(f"{what}" if PRETTY else f"  missing: {what}", paint("✗", RED) + " ")
            if how:
                say(f"    {how}")
    missing = [what for state, what, _ in rows if state == "missing"]
    say("")
    say("Web server: receives the visitors and brings the certificates. Caddy or Traefik.")
    d = None
    if usable:
        try:
            d = detect_environment(o)
        except Fail as e:
            die(str(e))
    else:
        busy = [p for p in (o.http_port, o.https_port) if port_busy(p)]
        names = [n for p in busy for n in host_process_names(p)]
        if busy:
            warn(f"Port {busy[0]} is in use" + (f" by {', '.join(dict.fromkeys(names))}" if names else "") + "; more about it once Docker works")
        else:
            done(f"Ports {o.http_port} and {o.https_port} are free: ZeroStack brings its own Caddy")
    if d and d["mode"] == "unsupported":
        for line in (d.get("findings") or [])[1:]:
            say(line.strip() if PRETTY else line, paint("✗", RED) + " ")
        die(d["message"])
    if d:
        found = d.get("findings") or [f"Ports {o.http_port} and {o.https_port} are free: ZeroStack brings its own Caddy"]
        if not PRETTY:
            say("Found:")
        for line in found:
            done(line)
        if d.get("blockers"):
            say("")
            say("Needs a change first:")
            for b in d["blockers"]:
                for line in b.splitlines():
                    print(f"{edge()}   {line}" if PRETTY else "  " + line)
    if missing:
        die("missing: " + "; ".join(missing) + ".\nNothing was changed. Put that right and start again.")
    if d.get("blockers"):
        say("")
        say("Nothing was installed and nothing was changed.")
        raise SystemExit(1)
    if d.get("chown_dir") and o.yes and not o.check:
        die(f"UID 65532 cannot write to {d['chown_dir']}; run `chown 65532 {d['chown_dir']}` (the owner only; the group stays) "
            "and start again (without --yes the installer asks and does it). Nothing was changed.")
    return d


# --- step 2: addresses ------------------------------------------------------------------------

CLOUDFLARE = [ipaddress.ip_network(n) for n in (
    "173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",  # scan-private:allow (Cloudflare published ranges)
    "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",  # scan-private:allow (Cloudflare published ranges)
    "162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22")]  # scan-private:allow (Cloudflare published ranges)


def dns_state(name, ip):
    """none | here | cloudflare | elsewhere | unknown, and the addresses."""
    found = []

    def look():
        try:
            found.extend(sorted({a[4][0] for a in socket.getaddrinfo(name, 443, socket.AF_INET, socket.SOCK_STREAM)}))
        except OSError:
            pass

    t = threading.Thread(target=look, daemon=True)
    t.start()
    t.join(6)
    if not found:
        return "none", []
    if any(ipaddress.ip_address(a) in net for a in found for net in CLOUDFLARE):
        return "cloudflare", found
    if not ip:
        return "unknown", found
    return ("here" if set(found) & set(ip.split(",")) else "elsewhere"), found


def show_address(label, name, o):
    state, found = dns_state(name, o.ip)
    here = o.ip or "this server"
    done(f"{label}: {name}" + {"here": " points to this server", "cloudflare": " goes through Cloudflare"}.get(state, ""))
    if state == "none":
        warn(f"{name} has no DNS record yet. Add an A record for {name} pointing to {here}; you can do that after the installation.")
    elif state == "elsewhere":
        warn(f"{name} points to {', '.join(found)} and not to {here}. Change the DNS record, or it will not open.")
    elif state == "unknown":
        warn(f"{name} points to {', '.join(found)}. Make sure that is this server.")
    return state


def ask_addresses(d, o):
    """The address of the panel and the one of the previews, each shown with the state of its DNS."""
    asked = not o.domain
    while True:
        if not o.domain:
            o.domain = ask_domain("  Address of the panel, for example panel.example.com:")
        conflicts = address_conflicts(d, o.domain)
        if not conflicts:
            break
        say(f"{d['mode'].capitalize()} already has a host rule for {o.domain}:")
        for line in conflicts[:5]:
            say("  " + line)
        if not asked:
            say("Move or remove that rule, or use another --domain.")
            say("")
            say("Nothing was installed and nothing was changed.")
            raise SystemExit(1)
        say("Take another address, or press Enter to stop and remove that rule first.")
        o.domain = ""
    dns = show_address("Panel", o.domain, o)
    preview, note = preview_settings(o)
    if o.preview_host is None and not o.yes and not o.check:
        best = preview
        fallback_note = note
        say("")
        say("Previews show a site before its own domain points here. They need a second address with a DNS record.")
        while True:
            answer = ask(f"  Address for previews; Enter for {best}, another name, or off:").strip().lower()
            name = "off" if answer == "off" else clean_domain(answer) if answer else best
            if not name:
                say(f'  "{answer}" is not a domain name.')
            elif name == o.domain:
                say("  It must differ from the address of the panel.")
            elif name != "off" and address_conflicts(d, name):
                say(f"  {name} is already used on this server.")
            else:
                break
        o.preview_host = name
        preview, note = preview_settings(o)
        if name == best and fallback_note:
            note = fallback_note
    if preview == "off":
        done("Previews: off")
    else:
        show_address("Previews", preview, o)
    return dns, preview, note


# --- step 3: the certificate --------------------------------------------------------------------


def certificate_covers(port, domain):
    """Whether the web server already shows a certificate with the name; None when that cannot be told."""
    if not shutil.which("openssl"):
        return None
    context = ssl.create_default_context()
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=4) as plain:
            with context.wrap_socket(plain, server_hostname=domain) as s:
                pem = ssl.DER_cert_to_PEM_cert(s.getpeercert(True))
    except OSError:
        return None
    text = run(["openssl", "x509", "-noout", "-text"], input_text=pem).stdout
    names = [n.lower() for n in re.findall(r"DNS:([^,\s]+)", text)]
    return domain in names or "*." + domain.split(".", 1)[1] in names


def explain_certificate(d, o, dns):
    proxied = dns == "cloudflare"
    later = "" if dns in ("here", "cloudflare") else " as soon as its DNS points here"
    automatic = True
    if d["mode"] == "standalone":
        done(f"ZeroStack's Caddy gets a free certificate from Let's Encrypt{later} and renews it.")
    elif d["mode"] == "caddy":
        done(f"Your Caddy gets the certificate{later} and renews it.")
    elif d["cert_resolver"]:
        done(f"Your Traefik gets the certificate through its resolver {d['cert_resolver']}{later} and renews it.")
    else:
        automatic = False
        covered = certificate_covers(o.https_port, o.domain)
        if covered:
            done(f"Your Traefik already has a certificate for {o.domain}.")
        elif proxied:
            warn(f"Your Traefik has no certificate for {o.domain}. Behind Cloudflare that works with the SSL mode Full; "
                 "Full (strict) needs a Cloudflare origin certificate for it in Traefik.")
        else:
            warn(f"Your Traefik has no certificate for {o.domain}, so browsers will warn. Add one to Traefik, give it a "
                 "certificate resolver, or put Cloudflare in front.")
    if proxied:
        done("Visitors get the certificate of Cloudflare. Set its SSL mode to Full or Full (strict), never to Flexible.")
        if automatic:
            warn("If the panel does not open: switch the proxy (orange cloud) of the record off until it has opened once, "
                 "so that the certificate can be made.")


def main():
    o = parse_args(sys.argv[1:])
    if not o.dir.startswith("/"):
        die("--dir must be an absolute path")
    if o.ip and not re.match(r"^[0-9a-fA-F.:,]*$", o.ip):
        die(f'"{o.ip}" is not an address')
    validate_names(o)
    if not o.ip:
        o.ip = public_ip()
    banner()
    step(1, "What ZeroStack needs")
    d = check_requirements(o)
    if o.check and not o.domain:
        say("")
        say("This server is ready. With --domain NAME the check also shows the addresses, the certificate and the plan.")
        say("Check only: nothing was changed.")
        return

    step(2, "Addresses")
    dns, preview, preview_note = ask_addresses(d, o)
    step(3, "Certificate")
    explain_certificate(d, o, dns)
    step(4, "Plan")
    _, plan, not_touch = build_plan(d, o, preview, preview_note)
    for line in plan:
        say(line)
    say("")
    for line in not_touch:
        say(line)
    if o.check:
        say("")
        say("Check only: nothing was changed.")
        return
    if not o.yes:
        ans = ask("Install? [y/N]")
        if ans.lower() not in ("y", "yes"):
            die("you did not confirm")
    try:
        install(o, d, preview)
    except (Fail, OSError) as e:
        die(str(e))
    except KeyboardInterrupt:
        die("stopped")


if __name__ == "__main__":
    main()
ZEROSTACK_PY
