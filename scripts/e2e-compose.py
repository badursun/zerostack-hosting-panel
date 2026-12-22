#!/usr/bin/env python3
"""Panel writing paths against the real Compose image, called by scripts/e2e-compose.sh."""

import base64
import gzip
import hashlib
import hmac
import http.client
import io
import json
import os
import secrets
import shutil
import socket
import sqlite3
import ssl
import struct
import zlib
import subprocess
import sys
import time
import urllib.parse
import zipfile
from pathlib import Path

COMPOSE_DIR = os.environ["COMPOSE_DIR"]
PROJECT = os.environ["PROJECT"]
PANEL_HOST = os.environ["PANEL_HOST"]
HTTPS_PORT = int(os.environ["HTTPS_PORT"])
CA_CERT = os.environ["CA_CERT"]
SETUP_CODE = os.environ["SETUP_CODE"]
ADMIN_USER = os.environ["ADMIN_USER"]
ADMIN_PASSWORD = os.environ["ADMIN_PASSWORD"]
PROJECT_NET = os.environ["PROJECT_NET"]
CONTROL_VOLUME = os.environ["CONTROL_VOLUME"]
MINIO_IMAGE = os.environ["MINIO_IMAGE"]
MINIO_PORT = int(os.environ["MINIO_PORT"])
S3_REGION = os.environ["S3_REGION"]
BUCKET = os.environ["BUCKET"]
S3_PREFIX = os.environ["S3_PREFIX"]
S3_ACCESS = os.environ["S3_ACCESS"]
S3_SECRET = os.environ["S3_SECRET"]
TMP = Path(os.environ["TMP"])

SITE_HOST = "writes.example.com"
CERT_HOST = "cert.example.com"

COOKIE = ""
CSRF = ""


class Fail(Exception):
    pass


def check(cond, msg):
    if not cond:
        raise Fail(msg)


def log(msg):
    print(f"== {msg}", flush=True)


def ok(msg):
    print(f"ok  {msg}", flush=True)


class LocalHTTPS(http.client.HTTPSConnection):
    """Connects to 127.0.0.1 and verifies the certificate for the requested host."""

    def connect(self):
        raw = socket.create_connection(("127.0.0.1", self.port), self.timeout)
        self.sock = self._context.wrap_socket(raw, server_hostname=self.host)


def request(host, method, path, body=None, headers=None, timeout=60):
    hdrs = dict(headers or {})
    hdrs.setdefault("Host", host)
    if isinstance(body, str):
        body = body.encode("utf-8")
    if body is not None:
        hdrs.setdefault("Content-Length", str(len(body)))
    ctx = ssl.create_default_context(cafile=CA_CERT)
    conn = LocalHTTPS(host, HTTPS_PORT, context=ctx, timeout=timeout)
    try:
        conn.request(method, path, body=body, headers=hdrs)
        res = conn.getresponse()
        data = res.read()
        return res.status, data, res.headers
    finally:
        conn.close()


def panel_request(method, path, body=None, json_body=None, headers=None):
    global COOKIE, CSRF
    hdrs = dict(headers or {})
    hdrs["Origin"] = f"https://{PANEL_HOST}"
    if COOKIE:
        hdrs["Cookie"] = COOKIE
    if CSRF:
        hdrs["X-CSRF-Token"] = CSRF
    if json_body is not None:
        body = json.dumps(json_body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    status, data, res_headers = request(PANEL_HOST, method, path, body=body, headers=hdrs)
    for value in res_headers.get_all("Set-Cookie") or []:
        pair = value.split(";", 1)[0]
        if pair:
            COOKIE = pair
    return status, data, res_headers


def api(method, path, json_body=None, want=200):
    status, data, _ = panel_request(method, path, json_body=json_body)
    if want is not None and status != want:
        raise Fail(f"{method} {path}: HTTP {status}, want {want}: {data[:600]!r}")
    return data


def api_json(method, path, json_body=None, want=200):
    data = api(method, path, json_body=json_body, want=want)
    return json.loads(data) if data else {}


def version_of(view, *keys):
    """Reads a version string from a GET view; older releases have none and return ""."""
    value = view
    for key in keys or ("version",):
        if not isinstance(value, dict):
            return ""
        value = value.get(key)
    return value if isinstance(value, str) else ""


def with_version(body, version, field="version"):
    out = dict(body)
    if version:
        out[field] = version
    return out


def versioned_save(method, path, body, get_path=None, *, keys=("version",), field="version", want=200, version=None):
    """Writes a whole-state object with the current version read from its GET endpoint."""
    if version is None:
        version = version_of(api_json("GET", get_path), *keys)
    return api_json(method, path, with_version(body, version, field), want=want)


def wait(desc, timeout, fn, interval=0.3):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            value = fn()
            if value:
                return value
        except Fail:
            raise
        except Exception as exc:  # connection during startup or restart
            last = exc
        time.sleep(interval)
    raise Fail(f"timed out waiting for {desc}" + (f" ({last})" if last else ""))


def site_request(host, path="/", method="GET", headers=None, body=None):
    return request(host, method, path, body=body, headers=headers, timeout=30)


def site_ok(host, path="/", marker=None):
    try:
        status, data, _ = site_request(host, path)
    except Exception:
        return False
    if status != 200:
        return False
    return marker is None or marker.encode() in data


def multipart(fields, files):
    boundary = "----zerostack" + secrets.token_hex(12)
    out = bytearray()
    for key, value in fields.items():
        out += f"--{boundary}\r\nContent-Disposition: form-data; name=\"{key}\"\r\n\r\n{value}\r\n".encode()
    for field, filename, content, content_type in files:
        out += (f"--{boundary}\r\nContent-Disposition: form-data; name=\"{field}\"; filename=\"{filename}\"\r\n"
                f"Content-Type: {content_type}\r\n\r\n").encode()
        out += content
        out += b"\r\n"
    out += f"--{boundary}--\r\n".encode()
    return f"multipart/form-data; boundary={boundary}", bytes(out)


def panel_multipart(path, fields, files, want=200):
    content_type, body = multipart(fields, files)
    status, data, _ = panel_request("POST", path, body=body, headers={"Content-Type": content_type})
    if status != want:
        raise Fail(f"POST {path}: HTTP {status}, want {want}: {data[:600]!r}")
    return json.loads(data) if data else {}


def make_zip(files):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as zf:
        for name, data in files.items():
            if isinstance(data, str):
                data = data.encode("utf-8")
            info = zipfile.ZipInfo(name, date_time=(2025, 1, 2, 3, 4, 6))
            info.compress_type = zipfile.ZIP_DEFLATED
            zf.writestr(info, data)
    return buf.getvalue()


def create_bucket():
    host = f"127.0.0.1:{MINIO_PORT}"
    now = time.gmtime()
    amzdate = time.strftime("%Y%m%dT%H%M%SZ", now)
    datestamp = time.strftime("%Y%m%d", now)
    payload = hashlib.sha256(b"").hexdigest()
    headers = f"host:{host}\nx-amz-content-sha256:{payload}\nx-amz-date:{amzdate}\n"
    signed = "host;x-amz-content-sha256;x-amz-date"
    canonical = f"PUT\n/{BUCKET}\n\n{headers}\n{signed}\n{payload}"
    scope = f"{datestamp}/{S3_REGION}/s3/aws4_request"
    to_sign = f"AWS4-HMAC-SHA256\n{amzdate}\n{scope}\n{hashlib.sha256(canonical.encode()).hexdigest()}"

    def sign(key, msg):
        return hmac.new(key, msg.encode(), hashlib.sha256).digest()

    key = sign(("AWS4" + S3_SECRET).encode(), datestamp)
    key = sign(key, S3_REGION)
    key = sign(key, "s3")
    key = sign(key, "aws4_request")
    sig = hmac.new(key, to_sign.encode(), hashlib.sha256).hexdigest()
    auth = f"AWS4-HMAC-SHA256 Credential={S3_ACCESS}/{scope}, SignedHeaders={signed}, Signature={sig}"
    conn = http.client.HTTPConnection("127.0.0.1", MINIO_PORT, timeout=15)
    try:
        conn.request("PUT", f"/{BUCKET}", body=b"", headers={
            "Host": host, "x-amz-date": amzdate, "x-amz-content-sha256": payload, "Authorization": auth,
        })
        res = conn.getresponse()
        data = res.read()
        status = res.status
    finally:
        conn.close()
    check(status in (200, 409), f"MinIO bucket create: HTTP {status} {data[:200]!r}")


def wait_health(timeout=120):
    wait("panel /api/health", timeout, lambda: request(PANEL_HOST, "GET", "/api/health")[0] == 200, 0.5)


def login():
    global COOKIE, CSRF
    COOKIE, CSRF = "", ""
    res = api_json("POST", "/api/session", {"username": ADMIN_USER, "password": ADMIN_PASSWORD})
    check(bool(res.get("csrf_token")), f"login response has no csrf_token: {res}")
    CSRF = res["csrf_token"]


def setup():
    global CSRF
    res = api_json("POST", "/api/setup", {"token": SETUP_CODE, "username": ADMIN_USER, "password": ADMIN_PASSWORD})
    check(bool(res.get("csrf_token")), f"setup response has no csrf_token: {res}")
    CSRF = res["csrf_token"]


def seed_old_audit():
    """Backdates audit rows so the retention job archives a month and the download runs."""
    env = dict(os.environ)
    subprocess.run(["docker", "compose", "-p", PROJECT, "stop", "control"], cwd=COMPOSE_DIR, env=env, check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    seed = TMP / "dbseed"
    shutil.rmtree(seed, ignore_errors=True)
    seed.mkdir(parents=True, mode=0o755)
    os.chmod(seed, 0o755)
    base = ["docker", "run", "--rm", "--user", "root", "--entrypoint", "/bin/sh", "-v", f"{CONTROL_VOLUME}:/vol", "-v", f"{seed}:/out",
            "-e", f"HOST_UID={os.getuid()}", "-e", f"HOST_GID={os.getgid()}", MINIO_IMAGE, "-c"]
    # The compose file mounts this volume directly at the control data directory.
    subprocess.run(base + ["set -e; for f in zerostack.db zerostack.db-wal zerostack.db-shm; do "
                           "if [ -f /vol/$f ]; then cp -a /vol/$f /out/$f; fi; done; "
                           "chown -R \"$HOST_UID:$HOST_GID\" /out"], check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    db = seed / "zerostack.db"
    check(db.exists(), "control database was not copied out of the Compose volume")
    con = sqlite3.connect(str(db))
    try:
        con.execute("PRAGMA wal_checkpoint(TRUNCATE)")
        con.execute("UPDATE audit_log SET at = ?", (1579082400000,))  # 2020-01-15 10:00 UTC
        count = con.execute("SELECT count(*) FROM audit_log").fetchone()[0]
        con.commit()
        con.execute("PRAGMA wal_checkpoint(TRUNCATE)")
    finally:
        con.close()
    check(count > 0, "no audit rows to archive")
    for suffix in ("-wal", "-shm", "-journal"):
        p = Path(str(db) + suffix)
        if p.exists():
            p.unlink()
    subprocess.run(base + ["set -e; rm -f /vol/zerostack.db /vol/zerostack.db-wal /vol/zerostack.db-shm; "
                           "cp -a /out/zerostack.db /vol/zerostack.db; "
                           "chown 65532:65532 /vol/zerostack.db"], check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["docker", "compose", "-p", PROJECT, "start", "control"], cwd=COMPOSE_DIR, env=env, check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    wait_health(120)
    login()


def run():
    create_bucket()
    setup()
    ok("administrator created through the setup token over HTTPS")

    # --- site creation by ZIP upload -----------------------------------------------------
    log("creating a site by ZIP upload, editing files and its Git source")
    hero = base64.b64decode("".join(HERO_JPEG_B64.split()))
    html = (
        '<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><title>  Writes  </title>\n'
        '<link rel="stylesheet" href="css/site.css" />\n<!-- a comment that minify drops -->\n</head><body>\n'
        "<h1>writes-compose-marker</h1>\n<p>Hello <span>from</span> the upload path.</p>\n"
        '<img src="img/hero.jpg" alt="hero">\n<script src="js/app.js"></script>\n'
        + "      <!-- filler comment that the minifier can drop -->\n" * 40
        + "</body></html>\n"
    )
    css = "/* stylesheet comment */\n" + "/* rule comment */\n.hero > .title {\n  margin: 0px;\n  padding: 0px;\n" \
        "  color: #ff0000;\n  font-weight: bold;\n}\n" * 70
    js = "// app comment that does not need to ship\nfunction topLevelName(message) {\n" \
         "  const localValue = 40 + 2;\n  return message + localValue;\n}\n" \
         + "console.log(topLevelName('hello from the app'), 'padding line that stays in the code');\n" * 60
    site_zip = make_zip({
        "index.html": html,
        "css/site.css": css,
        "js/app.js": js,
        "img/hero.jpg": hero,
    })
    created = panel_multipart("/api/sites", {
        "name": "Writes", "domain": SITE_HOST, "expires_on": "2030-01-01",
        "owner_email": "owner@example.com", "owner_notice": "1",
    }, [("file", "site.zip", site_zip, "application/zip")], want=201)
    site_id = created["site"]["id"]
    wait(f"origin serves {SITE_HOST} through Caddy", 90, lambda: site_ok(SITE_HOST, "/", "writes-compose-marker"))
    ok("site ZIP was uploaded, published and routed through Caddy")

    uploaded = panel_multipart(f"/api/sites/{site_id}/files/upload", {},
                               [("files", "extra.html", b"<h1>extra uploaded</h1>", "text/html")], want=200)
    check(uploaded.get("files") and uploaded["files"][0]["path"] == "/extra.html", f"upload response: {uploaded}")
    wait("origin serves uploaded file", 30, lambda: site_ok(SITE_HOST, "/extra.html", "extra uploaded"))
    text = api_json("GET", f"/api/sites/{site_id}/files/text?path=%2Fextra.html")
    etag = text["file"]["etag"]
    edited = api_json("PUT", f"/api/sites/{site_id}/files/text?path=%2Fextra.html",
                      {"content": "<h1>extra edited</h1>", "etag": etag})
    check(edited["file"]["size"] == len("<h1>extra edited</h1>"), f"edit response: {edited}")
    wait("origin serves edited file", 30, lambda: site_ok(SITE_HOST, "/extra.html", "extra edited"))
    api_json("POST", f"/api/sites/{site_id}/files/mkdir", {"path": "/assets"})
    panel_multipart(f"/api/sites/{site_id}/files/upload?dir=%2Fassets", {},
                    [("files", "note.txt", b"note in assets", "text/plain")], want=200)
    api_json("POST", f"/api/sites/{site_id}/files/rename", {"from": "/assets/note.txt", "to": "/assets/moved.txt"})
    api_json("DELETE", f"/api/sites/{site_id}/files?path=%2Fassets%2Fmoved.txt")
    listed = api_json("GET", f"/api/sites/{site_id}/files")
    check(any(f["path"] == "/extra.html" for f in listed["files"]), "edited file missing from listing")
    check(not any(f["path"] == "/assets/moved.txt" for f in listed["files"]), "deleted file still listed")
    ok("file upload, edit, mkdir, rename and delete worked in the container's writable data directory")

    # --- git source: configuration, deploy key, webhook secret and a signed ping ---------
    source = versioned_save("PUT", f"/api/sites/{site_id}/source",
                            {"repo": "https://github.com/acme/site.git", "branch": "main", "subdir": "public", "auto_deploy": True},
                            f"/api/sites/{site_id}/source")
    check(source.get("configured") is True and source.get("repo") == "https://github.com/acme/site.git", f"source: {source}")
    deploy_key = api_json("POST", f"/api/sites/{site_id}/source/key", {})
    check(deploy_key.get("public_key", "").startswith("ssh-ed25519 "), f"deploy key: {deploy_key}")
    hook = api_json("POST", f"/api/sites/{site_id}/source/webhook", {})
    check(len(hook.get("secret", "")) >= 32 and hook.get("webhook_url"), f"webhook: {hook}")
    push_body = b'{"ref":"refs/heads/main","zen":"keep it simple"}'
    digest = hmac.new(hook["secret"].encode(), push_body, hashlib.sha256).hexdigest()
    status, data, _ = panel_request("POST", f"/hooks/git/{site_id}", body=push_body, headers={
        "X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha256=" + digest,
    })
    check(status == 200 and b"pong" in data, f"webhook ping: {status} {data!r}")
    bad_status, _, _ = panel_request("POST", f"/hooks/git/{site_id}", body=push_body, headers={
        "X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha256=" + "0" * 64,
    })
    check(bad_status == 403, f"webhook accepted a bad signature: {bad_status}")
    ok("Git source, deploy key and webhook secret saved; signed ping accepted and bad signature refused")

    # --- WebP conversion -----------------------------------------------------------------
    log("converting images to WebP and minifying code")
    images_plan = api_json("GET", f"/api/sites/{site_id}/images/plan")
    check(any(i["path"] == "/img/hero.jpg" for i in images_plan.get("images", [])), f"images plan: {images_plan}")
    versioned_save("POST", f"/api/sites/{site_id}/images",
                   {"generation": images_plan["generation"], "keep_images": [], "keep_files": []},
                   want=202, version=version_of(images_plan))
    images_result = wait("WebP conversion job", 90, lambda: perf_ready(site_id, "images"), 0.5)
    check(images_result["converted"] >= 1, f"images result: {images_result}")
    wait("WebP image served", 30, lambda: origin_content(site_id, "/img/hero.webp")[0] == 200)
    status, body, headers = site_request(SITE_HOST, "/img/hero.webp")
    check(status == 200 and headers.get("Content-Type") == "image/webp", f"WebP headers: {status} {headers}")
    status, body, _ = site_request(SITE_HOST, "/")
    check(status == 200 and b"hero.webp" in body, "page was not rewritten for WebP")
    ok("WebP conversion wrote files and rewrote the page inside the container")

    # --- minify --------------------------------------------------------------------------
    minify_plan = api_json("GET", f"/api/sites/{site_id}/minify/plan")
    check(minify_plan.get("files") and minify_plan.get("before", 0) > minify_plan.get("after", 0),
          f"minify plan: {minify_plan}")
    versioned_save("PUT", f"/api/sites/{site_id}/minify",
                   {"generation": minify_plan["generation"], "enabled": True, "keep_files": []},
                   want=202, version=version_of(minify_plan))
    wait("minify job", 60, lambda: perf_ready(site_id, "minify"), 0.5)
    wait("minified script served", 30, lambda: b"app comment" not in site_request(SITE_HOST, "/js/app.js")[1], 0.4)
    status, served, _ = site_request(SITE_HOST, "/js/app.js")
    check(status == 200 and b"topLevelName" in served and b"app comment" not in served, "minified JS not served")
    source_text = api_json("GET", f"/api/sites/{site_id}/files/text?path=%2Fjs%2Fapp.js")["content"]
    check("app comment" in source_text, "editor source was replaced by the minified copy")
    ok("minify wrote served copies and left source files untouched")

    # --- analyze and optimize ------------------------------------------------------------
    api_json("POST", f"/api/sites/{site_id}/analyze", {}, want=202)
    wait("analyze job", 60, lambda: perf_ready(site_id, "analyze"), 0.5)
    api_json("POST", f"/api/sites/{site_id}/optimize", {}, want=202)
    optimize = wait("optimize job", 60, lambda: perf_ready(site_id, "optimize"), 0.5)
    check(optimize.get("files", 0) >= 1, f"optimize result: {optimize}")
    status, _, headers = site_request(SITE_HOST, "/js/app.js", headers={"Accept-Encoding": "br"})
    check(status == 200 and headers.get("Content-Encoding") == "br", f"optimized brotli response: {status} {headers}")
    ok("analyze and optimize ran as jobs and wrote their results")

    # --- settings, redirects, maintenance page, mail and forms --------------------------
    log("writing settings, redirects, a maintenance page with a logo, mail and forms configuration")
    versioned_save("PUT", f"/api/sites/{site_id}/redirects",
                   {"redirects": [{"from": "/old", "to": "/", "code": 301}]},
                   f"/api/sites/{site_id}/redirects")
    wait("origin serves the redirect", 30, lambda: site_request(SITE_HOST, "/old")[0] == 301, 0.4)
    versioned_save("PATCH", f"/api/sites/{site_id}",
                   {"owner_email": "new-owner@example.com", "owner_notice": True, "opens_on": "2025-02-01", "expires_on": "2031-01-01"},
                   f"/api/sites/{site_id}", keys=("site", "details_version"), field="details_version")
    owner = api_json("GET", f"/api/sites/{site_id}")["site"]
    check(owner.get("owner_email") == "new-owner@example.com" and owner.get("expires_on") == "2031-01-01",
          f"site details update: {owner}")

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)

    logo_png = (b"\x89PNG\r\n\x1a\n" +
                chunk(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)) +
                chunk(b"IDAT", zlib.compress(b"\x00\xff\xff\xff")) + chunk(b"IEND", b""))
    logo = panel_multipart("/api/holding/logo", {}, [("file", "logo.png", logo_png, "image/png")], want=200)["logo"]
    versioned_save("PUT", "/api/settings", {
        "public_pages_language": "tr",
        "holding_page": {"template": "logo", "title": "Bakım", "text": "Kısa bir bakım.", "logo": logo},
        "contact_details": {"name": "Destek", "email": "help@example.com"},
    }, "/api/settings")
    versioned_save("PUT", f"/api/sites/{site_id}/holding", {
        "use_default": False,
        "page": {"template": "plain", "title": "Özel bakım", "text": "Geri dönüyoruz."},
    }, f"/api/sites/{site_id}/holding", keys=("holding", "version"))
    api_json("POST", f"/api/sites/{site_id}/state", {"state": "maintenance", "maintenance_until": "2030-01-01T00:00:00Z"})
    def maintenance_served():
        status, data, headers = site_request(SITE_HOST, "/")
        return (status == 503 and "Özel bakım".encode() in data and headers.get("Cache-Control") == "no-store")
    wait("maintenance page served", 30, maintenance_served, 0.4)
    api_json("POST", f"/api/sites/{site_id}/state", {"state": "active"})
    wait("site active again", 30, lambda: site_ok(SITE_HOST, "/", "writes-compose-marker"), 0.4)

    versioned_save("PUT", "/api/mail/settings", {
        "primary": "smtp", "fallback_enabled": False, "digest_enabled": False, "recipients": [],
        "retention_days": 30, "language": "en", "form_mails_per_hour": 60, "form_mails_per_day": 500,
        "smtp": {"host": "127.0.0.1", "port": 2525, "username": "", "tls": "none",
                 "from": "no-reply@example.com", "password": ""},
        "resend": {"from": "", "api_key": ""},
    }, "/api/mail/settings")
    forms = versioned_save("PUT", f"/api/sites/{site_id}/forms", {
        "enabled": True,
        "settings": {"recipients": ["owner@example.com"], "subject": "Yazı {site}", "thanks_path": "/tesekkurler",
                     "retention_days": 30, "mails_per_hour": 5},
    }, f"/api/sites/{site_id}/forms")
    check(forms.get("enabled") is True and forms.get("state") == "ready", f"forms view: {forms}")
    wait("form helper served through Caddy", 30,
         lambda: site_request(SITE_HOST, "/_zerostack/form-helper.js")[0] == 200, 0.4)
    test_message = api_json("POST", f"/api/sites/{site_id}/forms/test", {})
    check(test_message.get("status") in ("waiting", "sent"), f"form test message: {test_message}")
    messages = api_json("GET", f"/api/sites/{site_id}/forms/messages")
    check(len(messages.get("messages") or []) >= 1, "form test message was not stored in forms.db")
    ok("settings, logo, maintenance state, redirects, mail and forms writes worked in the container")

    # --- load test -----------------------------------------------------------------------
    log("running a bounded load test, checking domains and retrying a certificate")
    api_json("POST", f"/api/sites/{site_id}/loadtest", {"preset": "light"}, want=202)
    load = wait("load test job", 90, lambda: loadtest_done(site_id), 0.5)
    result = load.get("result") or {}
    check(result.get("requests") == 500 and (result.get("overall") or {}).get("count", 0) > 0,
          f"load test result: {result}")
    check((result.get("overall") or {}).get("errors") == 0, f"load test errors: {result.get('overall')}")
    check((result.get("origin") or {}).get("available") is True and result.get("cache_dropped") is True,
          f"origin admin stats missing: {result.get('origin')} cache_dropped={result.get('cache_dropped')}")
    ok("load test hit origin through the Compose network with origin admin stats")

    # --- domains and certificate retry ---------------------------------------------------
    updated = versioned_save("PATCH", f"/api/sites/{site_id}", {"domains": [
        {"name": SITE_HOST, "primary": True, "redirect": False},
        {"name": CERT_HOST, "primary": False, "redirect": False},
    ]}, f"/api/sites/{site_id}", keys=("site", "details_version"), field="details_version")
    check({d["name"] for d in updated["site"]["domains"]} == {SITE_HOST, CERT_HOST}, f"domains: {updated}")
    wait(f"origin serves {CERT_HOST} through Caddy", 90, lambda: site_ok(CERT_HOST, "/", "writes-compose-marker"))
    checked = api_json("POST", f"/api/sites/{site_id}/domains/check", {})
    cert_domain = next(d for d in checked["site"]["domains"] if d["name"] == CERT_HOST)
    check(cert_domain.get("proxy_state") == "applied", f"domain check state: {cert_domain}")
    retried = api_json("POST", f"/api/sites/{site_id}/domains/{CERT_HOST}/certificate", {})
    check(any(d["name"] == CERT_HOST for d in retried["site"]["domains"]), "certificate retry response has no domain")
    wait(f"{CERT_HOST} still served after certificate retry", 60, lambda: site_ok(CERT_HOST, "/", "writes-compose-marker"))
    ok("domain check and certificate retry updated the route and Caddy still serves the domain")

    # --- update settings and check -------------------------------------------------------
    updated = api_json("PUT", "/api/update/settings", {"prereleases": True})
    check(updated.get("prereleases") is True, f"update settings: {updated}")
    api_json("PUT", "/api/update/settings", {"prereleases": False})
    checked_update = api_json("POST", "/api/update/check", {})
    check(checked_update.get("mode") == "in-app" and checked_update.get("available") is True,
          f"update check: {checked_update}")
    check((checked_update.get("release") or {}).get("version") == "v0.2.0", f"offered release: {checked_update.get('release')}")
    check(checked_update.get("checked_at", 0) > 0 and checked_update.get("check_error") == "",
          f"update check did not write a clean result: {checked_update}")
    ok("update settings and check fetched and verified the locally signed release")

    # --- backup and restore through MinIO ------------------------------------------------
    log("connecting MinIO, backing up and restoring a changed site")
    storage = versioned_save("PUT", "/api/backups/storage", {
        "endpoint": "http://minio:9000", "region": S3_REGION, "bucket": BUCKET, "prefix": S3_PREFIX,
        "access_key": S3_ACCESS, "secret_key": S3_SECRET,
    }, "/api/backups", keys=("storage_version",))
    check(storage.get("configured") is True, f"backup storage: {storage}")
    api_json("POST", "/api/backups/run", {}, want=202)
    snapshots = wait("backup job", 90, lambda: backup_snapshot(), 0.5)
    snapshot = snapshots[0]
    original = api_json("GET", f"/api/sites/{site_id}/files/text?path=%2Fextra.html")
    api_json("PUT", f"/api/sites/{site_id}/files/text?path=%2Fextra.html",
             {"content": "<h1>changed after backup</h1>", "etag": original["file"]["etag"]})
    wait("origin serves changed page before restore", 30, lambda: site_ok(SITE_HOST, "/extra.html", "changed after backup"))
    restored = api_json("POST", f"/api/backups/{snapshot}/restore",
                        {"sites": [site_id], "metadata": True, "confirm": "restore"})
    results = restored.get("results") or []
    check(len(results) == 1 and results[0].get("ok") is True and not results[0].get("error"), f"restore: {restored}")
    wait("origin serves the backed up page after restore", 30, lambda: site_ok(SITE_HOST, "/extra.html", "extra edited"))
    ok(f"backup {snapshot} was stored in MinIO and restored through the panel")

    # --- audit retention archive and download --------------------------------------------
    log("backdating audit entries, archiving them through retention and downloading the archive")
    seed_old_audit()
    settings_before = api_json("GET", "/api/audit/settings")
    check(settings_before.get("archive", {}).get("configured") is True, f"audit archive storage: {settings_before}")
    api_json("PUT", "/api/audit/settings", {"retention_days": 30})
    archives = wait("audit retention archive job", 60, lambda: audit_archives(), 0.5)
    name = archives[0]["name"]
    status, data, headers = panel_request("GET", "/api/audit/archives/" + urllib.parse.quote(name))
    check(status == 200, f"audit archive download: HTTP {status} {data[:300]!r}")
    check(headers.get("Content-Type") == "application/gzip", f"audit archive content type: {headers}")
    check(name.removesuffix(".enc") in (headers.get("Content-Disposition") or ""), f"archive filename: {headers}")
    lines = [json.loads(line) for line in gzip.decompress(data).decode().splitlines() if line.strip()]
    check(len(lines) > 0 and any(e.get("action") == "site.create" for e in lines),
          f"archive content has no site.create entry: {lines[:2]}")
    ok(f"audit archive {name} was uploaded, listed and downloaded ({len(lines)} entries)")

    log("all panel writing paths passed against the Compose image")


def perf(site_id):
    return api_json("GET", f"/api/sites/{site_id}/performance")


def perf_ready(site_id, job):
    data = perf(site_id)
    if (data.get("failed") or {}).get(job):
        raise Fail(f"{job} job failed: {data}")
    if (data.get("pending") or {}).get(job):
        return False
    if job == "images":
        result = ((data.get("images") or {}).get("result") or {})
        return result if result.get("converted", 0) >= 1 else False
    if job == "minify":
        result = ((data.get("minify") or {}).get("result") or {})
        check(data.get("minify_enabled") is True and result.get("enabled") is True, f"minify result: {data}")
        return result
    if job == "analyze":
        analysis = (data.get("analysis") or {}).get("result")
        return analysis if analysis and analysis.get("files", 0) >= 1 else False
    if job == "optimize":
        optimization = (data.get("optimization") or {}).get("result")
        return optimization if optimization and optimization.get("files", 0) >= 1 else False
    return False


def loadtest_done(site_id):
    data = perf(site_id)
    load = data.get("loadtest") or {}
    if load.get("state") == "failed":
        raise Fail(f"load test failed: {load}")
    return load if load.get("state") == "done" else False


def origin_content(site_id, path):
    del site_id
    return site_request(SITE_HOST, path)


def backup_snapshot():
    data = api_json("GET", "/api/backups")
    runs = data.get("runs") or []
    snaps = data.get("snapshots") or []
    if not snaps or not runs or runs[0].get("state") != "done":
        return False
    if runs[0].get("sites", 0) < 1 or (runs[0].get("errors") or []):
        raise Fail(f"backup run: {runs[0]}")
    return snaps


def audit_archives():
    data = api_json("GET", "/api/audit/archives")
    check(data.get("configured") is True, f"audit storage not configured: {data}")
    archives = data.get("archives") or []
    return archives if archives else False


HERO_JPEG_B64 = """
/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAMCAgMCAgMDAwMEAwMEBQgFBQQEBQoHBwYIDAoMDAsKCwsNDhIQDQ4RDgsLEBYQERMUFRUVDA8X
GBYUGBIUFRT/2wBDAQMEBAUEBQkFBQkUDQsNFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBT/wAAR
CADwAUADASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEG
E1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWG
h4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEB
AQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYk
NOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0
tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwD6Ogjq5HHVOBxxV2Nx61/nmrnymCwmxKIw
Kd5ftSK4p3mCuync/QMDhNhpjFHlil8wUbxXp07n22GwmgqxipUjFRhxmpUcV6MLnp/VNCZIxVmOMVXjcVZRxXXG55WJwmhMsYxT/LpquKfv
GPWuync+KxuE3InjFU54xzV13GKqTOOa9ehc+AxuEMu6jHNYt5GOa2rpxzWPeSDmvqcLfQ+JxWEMG8j61iXcfWty8cc1iXbjmvscJfQ+Yr4Q
x7iMHNUJIxWhcSA5qhK4r6zD3seHVwhD5dSxx1HvGetSRuK9mF7HjVcIXYI8Vq2sfSsyBxmtS1kHFau558sIa1rH0rYtYxxWRauOK2LV+lYS
uaU8JqadvGOK0IYxVC3ccVoROKjU+jwmE1RajjxUyxioo3HFTK4reFz7/AYTYkWMVIqCo1cVKjiu6Fz9IwGE2Jkjq1FHVaNxVqJxXXG59xhs
JoXYI+laNvHWfA445rRgcetXqep9U0NCCOr0UdUoHHFXonHFNXPPrYTQnWOhoxSq4xQzjFddO9z5jE4Q+bILsYHNXY7setcfBqXvVyPUx61/
nYsMx4KC0OqF4PWnfbB61zI1IetO/tL3rrp4Zn6BgYLQ6P7WPWk+1j1rnP7S96P7S969SnhmfbYeCsdKt4PWpUux61y41IetSpqXvXoQwzPU
5FY6uO8HrViO8HrXJx6l71ZTUh611xwzPJxMFY6pbwetP+1gd65ldS96f/aXvXZTwzPisbBam+94PWqk92MHmsd9SHrVSfUh617FDDM/P8bB
amhdXY55rGu7wc81VudS681jXmpjnmvqMLhmfFYqCJ7y7HPNYl3eDnmq95qXXmsO71Ic819lhMO9D5ivBF24uxzzVCS8HrWVcan71Qk1Ietf
WYfDs8OrBG99rGetSx3g9a5f+0vepY9SGete1DDM8arBHYwXg9a1LW7HHNcPBqXvWrbal05rR4Znnygju7W8HHNa9tdj1rhLXUunNbFrqY45
rCWGZpTgrncW92OOavxXg9a4y31Icc1oQ6l71H1Zn0eEgro65LwetTreD1rlY9T96mXUvet4YZn3+XwWh1C3g9akW8HrXMLqQ9akXUveu2GG
Z+kYCC0OqS796txXg9a5FNS96tRal711xwzPuMNBWOygvB61owXg45rioNS960YNT960+rM9TkVjtILscc1fiuxgc1xsGpjjmr0WpdOaawzP
PrQR1i3gx1oa8GOtc2up+9DamPWuunhmfMYmCPk6DVsd6ux6tx96uAg1X3q7HqvvX8FrB+R4+Cg9DuF1b3p39rf7VcWuq+9L/anvXXTwfkfo
GBg9Dsv7W96P7V9643+1Pek/tXPevUp4M+2w0HY7Uat/tVImre9cQNV96lTVfevQhgz0+R2O6TVv9qrCat/tVwqar71Yj1X/AGq644PyPKxM
HY7ldW96f/auO9cUuq+9P/tU+tdkMGfE42D1OvfVv9qqc+q8fermH1X/AGqqTarx96vYoYPyPgcbBm/dat1+asa81brzWNdar15rGvNU6819
RhcH5HxOKgzWvdW681iXercn5qyLzVevNYd3qvXmvssJg9tD5ivBm5catyeaoSatz96ucuNU681ny6r719Zh8H5HhVoM646tz1qSPVeetcR/
avPWpY9V969mGD8jx6sGegQar/tVqW2q9Oa85t9V/wBqtS11TpzWrwfkefKDPSrXVenNa9rq3+1Xm1pqvTmte21Xp81YSwfkaU4O56Pb6t/t
Vfh1b/arz231Xp81aEOq+9R9T8j6PCQdzvU1b3qddW964aPVf9qpl1X3reGD8j77AQeh266t/tVKure9cQuq+9SJqvvXbDB+R+k4CD0O5j1b
/aq3FquO9cFHqvvVuLVfeuuODPuMNB2PQINW/wBqtGDVunNeeQar0+atGDVenNafU/I9Tkdj0ODVf9qr0Wrcda8+g1X3q9FqvHWmsH5Hn14M
7tdV96G1bj71cYuq/wC1StqvH3q66eD8j5jEwZ8owah05q5HqJx1rk4Lv3q7Hdn1r+B1h0a4LAvTQ6VdRJ70/wDtE+tc6Lv3pftZ9a7KeHR+
g4HAvTQ6A6if71J/aHvWB9r96PtZ9a9Onh0fa4fAu2x0S6j71Imoe9c2Ls+tSpde9ejDDo9T6i7bHTx6j71YTUPeuXju/erEd2fWuuOHR5OJ
wLtsdOuoe9POocda5xbv3p/2vjrXZTw6PisbgXrobj6j71Un1E461lvdn1qnPdnnmvYoYdXPgMbgXroXbrUOvNY15qJ55qC5uzzzWNeXXXmv
qMLh0fE4rAvsSXmodeaw7vUTk81HeXZ55rEu7vrzX2WEw60PmK+BfYs3GoHnmqEmo+9Z1xdn1qhJd89a+sw+HR4dbAvsbR1DnrUseoe9c19r
OetSx3fvXsww6PHq4F9jroNQ961LXUOnNcXBdnjmtS2u+nNafV0edLAvsdxa6h05rXttQ964i1uzxzWva3fTmsZYdGlPAu+x2tvqHvV+HUD6
1yFvdnjmr8N371H1dH0eEwLvsdXHqHvU66hx1rmI7s+tTrd+9bQw6Pv8BgXpodIuo+9SLqB45rm1u/epVu/eu6GHR+kYDAvTQ6aPUPercWoe
9cpHd+9W4rv3rrjh0fcYbAu2x10Go89a0LfUOnNcfBd+9aMF305rT6uj1PqLtsdhBqB9avRah05rkoLvpzV6K76c01h0efWwLtsdQuocdaG1
DjrXPrdH1oa79666eHR8xicC+x81QTdKuRze9ZED1djkr/O5RPr8Fly00NFZqXzqpq9O8yuynA/QMDly00LPnUedVUvRvr06cD7XDZcrLQuC
bmpUmrPWSpUevRhA9T+zlbY0kmqzHNWZG9WI3rrjA8nE5crbGks3FP8AOqir8U8PxXZCB8VjcuWuhO83vVSabileSqc717FCB8BjcuWuhXup
utY15MeavXT9axrx+tfUYWB8VisuXYzrybrWHdzda0bx+TWJdv1r7LCQ2PmK+XLsU7ibk1nyTe9S3D8mqEknJr6zDw0PCq5cuxL53PWpY5ue
tUPM5qSN+a9mEDx6uXLsbNvN0rUtpulYFu/StS1etHA8+WXLsdFazdOa2LabpzXO2r9K17aTpWMoGlPLlfY37ebpzWhFNWLbydK0IXqOQ+iw
mXK+xqxzVMs3vWdG9TrJW0IH3+X5ctNC+s1SLN71QD1Kr13QgfpOAy5aaGjHN71bim96ykerUT11xgfb4bLlbY2YJq0IJunNYkMnStG3k960
5D1f7OVtjbgm6VeimrHger0T01A86vlytsaaze9I03HWqqvQz8V1U4anzOJy5dj52gfpV2N6zIXq7G9f5wpHXglHQuB+KduquHp2+uumj9Bw
KjoS76TfUW6k3V6lOJ9rhuWxZD1Ij1VV6kRq9GCPUtGxejerEb1RjerEb11xieTiVGxeR6dvqsr0/fXZCJ8VjVHUe71TnepXbiqk7cV7FCJ8
BjVHUpXT9axrt+tad03Wsa8frX1GFjsfE4rlMm8frWJdv1rVvH61iXb9a+ywkdj5mvymdcPVCV6s3D9aoSvX1mHieFW5Rd/NSRvVXdzUkbc1
7EEePVUTUgetS1fpWLA9alq/StWjz5cpvWr9K17Z+lYVq/Ste1bpWDRpTUbm3bv0rQhesm3fpV+FuKix9FhFG5oxtU6vVKN6nV63gj7/AC9R
0LSvUqPVRXqRWruhE/ScBy6F6N6tRPWdG9W4mrrij7fD8tjUgfpWjbtWRA1aMDdKux6nu2NeB+lXonrLgar0TcU0jz6yjYvK/FDPxUKtQz11
01qfM4nlPnmA9KuRmqsCVdjQ1/m4mfm+Cx601JAaXJpQhxS7Pauumz9BwOPWmowmjNPMZpNlenTPtcNj1bcFNSoaYEqVEr0YNHqfX1bcmjNW
ENQxpViNDXXE8nE49W3JVPSn54pFSn7Diuymz4rG49a6kLnrVSc8GrrpVSdDzXsUGfAY3HrXUyrk9axbw9a3LpOtY14nWvqMKz4nFY9dzAvD
1rEuz1revEPNYl2h5r7LCNaHzNfHruY1weaz5DzWlcIcmqEiGvrMO9DwquPXcr55qWM9KZsOaljQ17MNjx6uPXctwHpWranGKzbdORWpap0r
VtHnSx67mranpWxamsm1Q8VsWyHisHY0p49X3NK3PStCI1St0PFX4UrO59HhMer7liM1OpqONOlTKldEWff5fj1pqPB4qRTTVSpFSu2DP0nA
Y9aakqGrcRqtGlWoUNdcWfb4bHq25chPStG3NUYENaECHitLo9T6+rbl+A8VeiPSqcCHir0SGmmefWx67kymhjT1Q4pGSuum9T5nE49dzwyC
2NXY7Y+laUGn8Dirkene1f5jKurn45gsW9DHW2PpTvs3tW4unn0p39nnHSuynXR+gYHFvQwPsx9KPs3tW8dPPpR/Z/tXp066PtsNi3bcwxan
0qRLU+lbQ0/2qVNPOelejCuj0/rbtuZEdsfSrMdsfStWPTj6VZj08+ldca6PKxOLdjIW2PpTvspx0rcXT+OlO/s8+ldlOuj4nG4t6nPPbe1U
57Y88V1T6efSqc2nnHSvYoV0fAY3FvU466tTzxWNd2vXiu3utP68Vj3mnHnivqMLXR8VisWzhLy268ViXdt14rurzTzzxWHd6ccnivssJXWh
8xXxb7nFXNsfSqEtsc9K624085PFUJNP5PFfWYeujwq2Lfc5z7Nz0qSO2OelbX9nnPSpY9P56V7MK6PHq4t9zOgtfatS1tjxxVq30/pxWra6
eeOK0ddHnyxbILW2PHFa9ranjip7XT+nFbFtp59KxlXRpTxbvuVbe1NaENqfSr1vp544rQh08+lR7dH0WExbutTLjtvap1tj6VsR6efSpl08
+lbRro/QMvxb01MVbU+lSrbe1bK6f7VKun89K7oV0fpGAxb01MiO29qtRWp9K1E04+lWotPPpXXGuj7jDYt2M+C1PHFaMFr7Vdg0/wBq0YNP
9q09uj1PrbtuUoLY8cVeitT6VoQaeeOKvRaecdKFXR59fFuxkrbe1DWx9K3l08+lDaecdK66ddHzGJxbPKoNK4HFXY9K/wBmung0npxV2PSf
9mv8qFjPM+BwUtjkRpP+zS/2Vx0rsxpHtS/2R/s1108b5n6BgZbHF/2V7fpSf2T/ALNdr/ZH+z+lJ/ZH+zXqU8b5n22GlocaNK9qlTSvauvX
Sf8AZqVNJ/2a9GGM8z1ObQ5OPSvarCaV/s11keke1WE0j/ZrrjjfM8nEy0OSXSv9mn/2UT2rsV0j/Zp/9kcfdrshjfM+Jxstzh30r/ZqpPpX
X5a9AfSf9mqc+kcfdr2KGM8z4HGy3POLnSuD8tY13pXB4r0260jr8tY15pPX5a+owuM8z4nFSPL7zSuvy1iXek9flr0+80jr8tYl3pHX5a+x
wmM8z5ivJnmlzpXtVCXSv9mvQ7jSevy1Qk0jn7tfWYfGeZ4dWRwv9lc/dqWPSj6V1/8AZHP3alj0jnpXtQxnmePVkczb6T7VqWulcjiugg0n
/ZrUttI6fLWjxnmedKRhWuldPlrYtdK6cVu2uk9PlrXttJ6cVjLG+ZpTlqYFvpXA+Wr8Ole1dLb6R/s1fh0j/ZrP675n0eElqjlk0nPap10r
H8NdbHpPtU66T/s1vHG+Z9/gJbHHrpX+zUiaT/s12C6T/s1IukdOK7oYzzP0jAS2OSj0n/Zq1DpXT5a6qPSP9mrcWk9PlrrjjPM+4w0tDmYN
KPHy1oQaUf7tdJBpHT5a0YNJ/wBmr+u+Z6nNoc3BpXT5avxaTn+Gulg0jp8tX4tIwPu01jPM8+tI5NdK/wBmhtK/2a7RdJ46UNpH+zXXTxvm
fMYmR5fBpg44q7HpftW1BZDjirkdkPSv8oliWfG4KutDnxpfHSl/sz/ZrpRZe1O+xD0rsp4ln6Dga60OY/swf3aP7L9q6b7F7UfYh6V6dPEs
+1w1dWOaGmD0qVNM9q6JbIZ6VKlkPSvRhiWep7dWMCPTB6VYj0z2rejsh6VZjsh6V1xxLPJxNdWOfXTMdqf/AGYP7tdIlkPSnmyHpXZDEs+K
xtdanKPpntVSfTBzxXZPZD0qpNZcHivYoYlnwGNrrU4W60vrxWNd6Z1+Wu/urEc8Vj3lkOeK+owuJZ8Tiq6PPLzSxzxWJd6Z14r0G8shzxWJ
d2Q54r7LCYlnzNeujgrjTPaqEul89K7W4shzxVCWyHPFfWYfEs8KtXRyf9l89Klj0v2rovsQz0qWOyHpXswxLPHq10Y0Gl9OK1LbS+nFacFk
PStS1sunFaPEs8+VdFC10sccVr2umdOKv2tkOOK2LWyHHFYyxLLp11czbfTBxxV+HTB6Vr29kOOK0IbIelZ/WWfR4SurmGml+1TLpeO1dClk
PSplsh6VvDEs+/wFdaHOrpftUi6X7V0S2Q9KlWyHHFd0MSz9JwFdaHPx6Z7Vbi0selbiWQz0q1FZD0rrjiWfb4aurGPBpnT5a0INL9q14LIe
laEFkOOK0+ss9X26sZMGmdOKvRaXntWzBZD0q9FZDjimsSzzq1dGCul+1DaYB2rplsh6UNZe1dVPEs+ZxNdHikEIx0q5HCKhgq7GK/y/Umfl
OCx22oLDS+SPSpRTq7KbZ+gYHH7akHkik8kVPmivTpyZ9thsfpuRCEelSpCKctSIa9GEmep9e03HJCKsRwimx1ZSuuMmeTicdpuCwin+TUiY
p1dlOTPisbjt9Sq8I9KqTQitJ6pz4wa9ihJn5/jcdvqY11DwaxryEc1v3WOaxrw9a+owsmfFYrHeZzt5COaxLuEZPFdDed6xLuvscJJ6HzFf
H+ZhXMIyaoSw8nitW4qhL1NfW4eTseHVx3mU/JqWOEelO71JHXswbseNVx3mWLeEccVqWsI4qjBWrbdq0cmefLHeZo2sI44rXtYRxxWda9q1
7XHFYNs0p4/XcvW8I4rQhhGOlVrftWhFgVHMz6LCY7VakkcI9KnWEHtSR1OtbwbP0DL8dtqNWEVKsI9KUVKuK7oSZ+kYDHbahHCPSrUUI9KY
mKtRV1xkz7jDY7TcsQQjitG3hHpVSDtWjb1fMz1Pr2m5aghFXooRioIOlXou1NSZ59fHeY5YR6UNCMVMtDYrrpydz5jE47zPnmCTirkclZME
vTmrsctf5tqJ+VYKrLQ0BJS7+KqCSnebXZTifoOBqy0LO8UnmVW8ygS16dOJ9rhqsrFtXqVJKoLJUqS16MInqe1lY0UkqzHJWbHJVmOSuuMT
ycTVlY0Fkp++qSyU/wAyuyET4rG1ZakzvVSaQU55KpzycGvYoRPgMbVlqVrqTrWNeP1q/dSdaxruTrX1GFjsfE4qrIzbyTrWHdv1rSvJOtYl
3J1r7LCRPmK9WRSuH61nyPzU1xL1qhLJ1r6zDx0PDq1ZEm+pY3qh5lSxy17MInj1asjYt3rUtZMYrBgkrUtZOnNauJ58qsrnRWsnSte1k6Vz
1rL0rXtZelYSiXTqyub1vJ0rQhesa3l6c1filqOU+jwlWV0asb1MslZ8clTrJW0In3+X1ZaF5ZKkV6orLUqyV3QifpGAqy0NBJKtxSVlRy81
bikrrjE+4w1WVjXgfpWjbvWLBJWjBL0rTlPU9rKxtQPV6J6yIJOlXopKaiefWqysaSyUjScVWWWhpOK6qcdT5jE1ZHznBJwKuRy1kQS9KuRy
+9f5yKByYLAy00NJZKXzaprNS+b712U4H6DgcDLTQtebR5lVPO96BL716dOB9rhsDK2xdWSpUlrPEtSpNXowgep9RdjTjkqxHJWWktWY5a64
wPKxOBlbY0kk4p/m1RWan+biuyED4nG4F66E7yVUnk60PLxVSaXrXsUIHwGNwL10K91J1rGvJetXrqXrWNeTdea+owsD4nFYF9jOvJetYd3L
1rRvJetYl3L1r7HCQPma+Bl2KdxJyaoSScmpLmbrWfLLzX1mHhoeFWwMuxN5vNSxye9Z/m89aljmr2oQ0PHq4F9jZt5ORzWpaydKwLeXkVqW
svStHA8+WBlfY6O1k6Vr2snSuctZelbFrL05rGUDSngXfY37eTpWhDJWJby9K0IZaz5D6LCYGV1oa0clTLJWdHLUyy1vGB9/l+BemhoLLUiy
1QWapFmruhA/ScBgZaaGkklW4pKyY5verUMvSuuMD7fDYF22NqCWtG3l96woJelaMEtXyHq/UXbY3IJfer0UvFY0EvSr0UtNQPOr4GVtjUWS
hpKprLQ0tddOB8zicC+x83QXHA5q7Hce9czBe9Oaux3vvX+daos+wwWWrTQ31ufel+0e9Yq3vvS/bRjrXZTos/QcDlq00Nk3PvSfafesf7b7
0fbfevTp0Wfa4fLVbY2hce9SpcD1rBF771Kl7716MKLPU/s1W2OhjuferCXHvXPJe+9WI733rrjRZ5OJy1W2OgW496f9o461hre8daf9t967
IUWfFY3LVroaz3FU57gY61Re996qTXvvXsUKLPgMblq10Jrq5681jXlz15our3rzWNeXvXmvqMLRZ8TistXYZeXHXmsS7uOvNOvL0c81iXV6
Oea+ywlF6HzNfLV2HXFzz1qhJce9Vbm9561QlvevNfWYeieFVy1djT+0c9aljuPesH7b71LHej1r2YUXY8erlq7HTwXHTmtS1uOnNclb3vI5
rUtb3pzWros8+WWq+x2NrcdOa17a46Vx1rfdOa2LW96c1hKizSnlqvsddb3HSr8Nz71y0F705rQivenNZqifRYTLVdaHSR3HvUy3HvWBHej1
qdb33reNFn3+Ay1aaG6tx71Itx71hLej1qVb0etd0KLP0nAZatNDfjuPercVz71zcd6PWrUN7z1rrjRZ9vhstVtjqILitGC46c1ysF771oQX
o9a09iz1P7NVtjq4LjpzV2K4965mC96c1divR601RZ59fLV2OiW5oa4461jLe+9DXvHWuqnRPmcTlq7HyxBqXTmrsepe9cJBqvvVyPVePvV/
AKwnkexgqK0O1GpZ707+0h61x66r70v9q8fersp4TyP0HA0VodcdTHrSf2kP71cl/avvSDVfevTp4TyPtcNRVjsRqQ9akTUveuMGq/7VSrqv
vXowwnkep7FWO2TUverMepe9cOmq+9WY9V96644Q8nE0VY7ZdS96cdTHrXHLqvHWn/2r712Qwh8VjaK1OrfUveqc+pcHmucfVf8AaqpNqvvX
sUMJ5HwGNorU27rUuvNY15qXXmsq61XrzWNear1+avqMLhD4nFUUaV7qXXmsS71LrzWZear15rDu9V6819lhMJtofMV6KNi41LOeaoSal71g
XOq9fmqhLqvJ5r6zD4TyPDrUUdR/aQz1qWPUveuM/tX3qWPVfevZhhDx6tFHeQakPWtW11Mcc153b6ryOa1bXVfetHhDzpUUejWupdOa17XU
unzV5za6r05rYtdV6fNWMsJ5GlOirnodvqQ45q/DqfvXAwar05rQi1XpzWawnkfR4Siro7lNS96nXUveuKj1X/aqZdV/2q3hhPI+/wAvorQ7
NdS96lXUveuMXVfepV1X/aruhhPI/SMBRWh2kepf7VW4tSx3rho9V96tRarz1rrjhD7jDUVY72DUunNaMGpdOa8/g1X/AGq0oNV6fNWn1Q9T
2Ksd/BqXvV6LUuOtcFBqvTmr0Oq+9NYQ8+vRVjt11L3obUveuRGq/wC1SNqvHWuqnhD5jE0Uf//Z
"""

if __name__ == "__main__":
    try:
        run()
    except Fail as exc:
        print(f"E2E COMPOSE FAIL: {exc}", file=sys.stderr)
        sys.exit(1)
