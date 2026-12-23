#!/usr/bin/env python3
"""Records the answers shown on the architecture page from the real program.

    go build -tags nodynamic -o /tmp/zerostack ./cmd/zerostack
    python3 site/record.py /tmp/zerostack      # writes site/answers.json

It starts control and origin on this machine with an empty data directory, publishes
examples/test-site and asks for the pages and the attempts the page shows. Nothing leaves the
machine. Run it again when the answers of the program change.
"""
import http.client, io, json, os, pathlib, re, signal, subprocess, sys, tempfile, time, uuid, zipfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
PROGRAM = os.path.abspath(sys.argv[1])
SITE, PANEL = "bakery.example.com", "localhost"
CONTROL, ORIGIN, ADMIN, FORMS = 18580, 18581, 18591, 18582
PASSWORD = "a password for this test only"
SHOWN = ["allow", "cache-control", "content-encoding", "content-length", "content-type", "etag", "location", "retry-after", "vary"]


def ask(port, method, path, host, headers=None, body=None):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=20)
    c.putrequest(method, path, skip_host=True, skip_accept_encoding=True)
    c.putheader("Host", host)
    for k, v in (headers or {}).items():
        c.putheader(k, v)
    if body is not None:
        c.putheader("Content-Length", str(len(body)))
    c.endheaders(body)
    r = c.getresponse()
    data = r.read()
    return r.status, r.reason, {k.lower(): v for k, v in r.getheaders()}, data


def wait(port, path):
    for _ in range(100):
        try:
            if ask(port, "GET", path, PANEL)[0] == 200:
                return
        except OSError:
            pass
        time.sleep(0.1)
    sys.exit(f"nothing answers on port {port}")


def archive(files):
    b = io.BytesIO()
    with zipfile.ZipFile(b, "w", zipfile.ZIP_DEFLATED) as z:
        for name, data in files.items():
            z.writestr(name, data)
    return b.getvalue()


def form(fields, file):
    edge = uuid.uuid4().hex
    out = b""
    for k, v in fields.items():
        out += f'--{edge}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n'.encode()
    out += f'--{edge}\r\nContent-Disposition: form-data; name="file"; filename="site.zip"\r\nContent-Type: application/zip\r\n\r\n'.encode() + file + f"\r\n--{edge}--\r\n".encode()
    return f"multipart/form-data; boundary={edge}", out


with tempfile.TemporaryDirectory() as work:
    env = os.environ | {
        "ZEROSTACK_DATA_DIR": f"{work}/data", "ZEROSTACK_PANEL_HOST": PANEL, "ZEROSTACK_DEV": "true",
        "ZEROSTACK_SECRET_KEY": "ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=", "ZEROSTACK_ORIGIN_RELOAD": "100ms",
        "ZEROSTACK_CONTROL_ADDR": f"127.0.0.1:{CONTROL}", "ZEROSTACK_ORIGIN_ADDR": f"127.0.0.1:{ORIGIN}",
        "ZEROSTACK_ORIGIN_ADMIN_ADDR": f"127.0.0.1:{ADMIN}", "ZEROSTACK_FORMS_ADDR": f"127.0.0.1:{FORMS}",
    }
    log = open(f"{work}/log", "w")
    start = lambda mode: subprocess.Popen([PROGRAM, mode], env=env, stdout=log, stderr=log)
    subprocess.run([PROGRAM, "admin", "create", "--username", "admin", "--password-stdin"], input=PASSWORD + "\n", text=True, env=env, check=True, stdout=log, stderr=log)
    control, origin = start("control"), start("origin")
    try:
        wait(CONTROL, "/api/health"); wait(ADMIN, "/healthz")
        local = {"Origin": f"http://{PANEL}:{CONTROL}"}
        status, _, headers, body = ask(CONTROL, "POST", "/api/session", PANEL, local | {"Content-Type": "application/json"}, json.dumps({"username": "admin", "password": PASSWORD}).encode())
        assert status in (200, 201), body
        signed = local | {"Cookie": headers["set-cookie"].split(";")[0], "X-CSRF-Token": json.loads(body)["csrf_token"]}

        def upload(files, name="Bakery", domain=SITE):
            kind, data = form({"name": name, "domain": domain, "expires_on": "2030-01-01"}, archive(files))
            return ask(CONTROL, "POST", "/api/sites", PANEL, signed | {"Content-Type": kind}, data)

        example = ROOT / "examples/test-site"
        files = {str(f.relative_to(example)): f.read_bytes() for f in sorted(example.rglob("*")) if f.is_file()}
        files[".env"] = b"DB_PASSWORD=example\n"  # left out by the upload check
        files["about.html"] = files["hakkimizda.html"]  # the example site is Turkish; this name is read in both languages
        status, _, _, body = upload(files)
        made = json.loads(body)
        assert status in (200, 201), made
        site = made["site"]["id"]
        status, _, _, body = ask(CONTROL, "GET", f"/api/sites/{site}/redirects", PANEL, signed)
        rules = {"redirects": [{"from": "/about.php", "to": "/about.html", "code": 301}], "version": json.loads(body)["version"]}
        status, _, _, body = ask(CONTROL, "PUT", f"/api/sites/{site}/redirects", PANEL, signed | {"Content-Type": "application/json"}, json.dumps(rules).encode())
        assert status == 200, body
        time.sleep(0.5)

        browser = {"Accept-Encoding": "gzip, br"}
        page = "/assets/app.3f2a1c7e.css"
        answers, bodies, sizes = {}, {}, []

        def note(name, answer, request, host=SITE):
            status, reason, headers, body = answer
            entry = {"request": request, "host": host, "status": status, "reason": reason}
            entry["headers"] = {k: headers[k] for k in SHOWN if k in headers}
            if headers.get("content-type", "").startswith("application/json"):
                entry["error"] = json.loads(body).get("error")
            answers[name] = entry
            return headers

        def visit(name, path="/", headers=None, method="GET", host=SITE):
            got = ask(ORIGIN, method, path, host, headers or {})
            bodies[name] = got[3]
            return note(name, got, f"{method} {path}", host)

        first = visit("first", "/", browser)
        visit("again", "/", browser | {"If-None-Match": first["etag"]})
        visit("hashed", page, browser)
        visit("old", "/about.php", browser)
        for path in ["/index.html", page, "/assets/site.css"]:
            row = {"path": path}
            for name, want in [("plain", None), ("gzip", "gzip"), ("br", "br")]:
                got = ask(ORIGIN, "GET", path, SITE, {"Accept-Encoding": want} if want else {})
                assert got[0] == 200 and got[2].get("content-encoding") == want, got[:3]
                row[name] = len(got[3])
            sizes.append(row)

        visit("climb", "/../../etc/passwd")
        visit("secret", "/.env")
        visit("write", "/", method="POST")
        visit("stranger", "/api/health")
        note("zipslip", upload({"index.html": "<h1>Hi</h1>", "../../evil.html": "x"}, "Slip", "slip.example.com"), "POST /api/sites", "panel.example.com")
        note("bomb", upload({"index.html": "<h1>Hi</h1>", "big.txt": b"0" * (64 << 20)}, "Bomb", "bomb.example.com"), "POST /api/sites", "panel.example.com")
        note("foreign", ask(CONTROL, "POST", f"/api/sites/{site}/state", PANEL, signed | {"Origin": "https://evil.example", "Content-Type": "application/json"}, b'{"state":"suspended"}'), "POST /api/sites/…/state", "panel.example.com")
        guesses = []
        for i in range(6):
            got = ask(CONTROL, "POST", "/api/session", PANEL, local | {"Content-Type": "application/json"}, json.dumps({"username": "admin", "password": f"wrong guess {i}"}).encode())
            guesses.append(got[0])
        note("guess", got, "POST /api/session", "panel.example.com")
        answers["guess"]["before"] = guesses[:-1]

        # The panel stops, and origin even starts again without it.
        control.send_signal(signal.SIGTERM); control.wait(30)
        origin.send_signal(signal.SIGTERM); origin.wait(30)
        origin = start("origin")
        wait(ADMIN, "/healthz")
        visit("alone", "/", browser)
        assert bodies["alone"] == bodies["first"] and answers["alone"] == answers["first"], "the answer changed without the panel"
        report = made.get("report", {})
        version = re.search(r"^## \[(\d+\.\d+\.\d+)\]", (ROOT / "CHANGELOG.md").read_text(), re.M)[1]
        out = {"version": f"v{version}", "skipped": report.get("skipped"), "files": report.get("files"), "sizes": sizes, "answers": answers}
        (ROOT / "site/answers.json").write_text(json.dumps(out, indent=2, ensure_ascii=False) + "\n")
        print(json.dumps(out, indent=1, ensure_ascii=False))
    except BaseException:
        print(pathlib.Path(f"{work}/log").read_text()[-3000:], file=sys.stderr)
        raise
    finally:
        for p in (control, origin):
            if p.poll() is None:
                p.kill()
