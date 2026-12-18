#!/usr/bin/env python3
"""Generate THIRD_PARTY_NOTICES from the Go modules compiled into zerostack and the web
dependencies bundled into the panel.

Run from anywhere: scripts/third-party-notices.py writes the file to stdout.
`make notices-check` fails when the checked-in file differs.
"""
import json
import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LICENSE_NAME = re.compile(r"^(licen[cs]e|copying|notice|patents)", re.I)
# Addresses of the authors are written "name at host": no address is in the repository in a form
# that is collected for spam, and scripts/scan-private.sh can look at this file like at any other.
EMAIL = re.compile(r"([A-Za-z0-9._%+-]+)@([A-Za-z0-9.-]+\.[A-Za-z]{2,})")
SKIP_DIRS = {".git", ".github", "testdata", "node_modules", "vendor", "__pycache__"}


def license_files(base):
    out = []
    for dirpath, dirnames, filenames in os.walk(base):
        dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS)
        for name in sorted(filenames):
            if LICENSE_NAME.match(name):
                full = os.path.join(dirpath, name)
                out.append((os.path.relpath(full, base).replace(os.sep, "/"), full))
    return out


def detect_license(text):
    found = []
    if "Permission is hereby granted, free of charge" in text:
        found.append("MIT")
    if "Apache License" in text and "Version 2.0" in text:
        found.append("Apache-2.0")
    if "Redistribution and use in source and binary forms" in text:
        found.append("BSD-3-Clause" if "Neither the name" in text else "BSD-2-Clause")
    if "Mozilla Public License Version 2.0" in text:
        found.append("MPL-2.0")
    if ("Permission to use, copy, modify, and/or distribute this software" in text or
            "Permission to use, copy, modify, and distribute this software" in text):
        found.append("ISC")
    if "Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted" in text and "Copyright" in text and "MIT" not in found and "ISC" not in found:
        found.append("0BSD")
    return found


def go_components():
    cmd = ["go", "list", "-deps", "-tags", "nodynamic",
           "-f", "{{if .Module}}{{.Module.Path}}\t{{.Module.Version}}\t{{.Module.Dir}}{{end}}", "./cmd/zerostack"]
    env = dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0")
    res = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True, env=env)
    if res.returncode != 0:
        sys.stderr.write(res.stderr)
        raise SystemExit("go list failed")
    seen = {}
    for line in res.stdout.splitlines():
        parts = line.split("\t")
        if len(parts) != 3 or not parts[0] or not parts[1] or not parts[2]:
            continue
        path, version, directory = parts
        if path.startswith("github.com/badursun/zerostack-hosting-panel"):
            continue
        seen[(path, version)] = directory
    out = []
    for (path, version), directory in sorted(seen.items()):
        files = license_files(directory)
        if not files:
            raise SystemExit("no license text found for Go module %s %s" % (path, version))
        spdx = []
        texts = []
        for rel, full in files:
            with open(full, "r", encoding="utf-8", errors="replace") as f:
                text = f.read().rstrip() + "\n"
            texts.append((rel, text))
            for name in detect_license(text):
                if name not in spdx:
                    spdx.append(name)
        license_name = ", ".join(spdx) if spdx else "see license text"
        out.append({"name": path, "version": version, "license": license_name, "texts": texts})
    return out


def web_components():
    web = os.path.join(ROOT, "web")
    res = subprocess.run(["pnpm", "licenses", "list", "--prod", "--json"], cwd=web, capture_output=True, text=True)
    if res.returncode != 0:
        sys.stderr.write(res.stderr)
        raise SystemExit("pnpm licenses list failed (run `pnpm install --frozen-lockfile` first)")
    data = json.loads(res.stdout)
    seen = {}
    for group, packages in data.items():
        for pkg in packages:
            name = pkg.get("name")
            versions = ", ".join(pkg.get("versions") or [])
            license_name = pkg.get("license") or group
            key = (name, versions, license_name)
            if key in seen:
                continue
            texts = []
            for path in pkg.get("paths") or []:
                files = license_files(path)
                if files:
                    for rel, full in files:
                        with open(full, "r", encoding="utf-8", errors="replace") as f:
                            text = f.read().rstrip() + "\n"
                        if (rel, text) not in texts:
                            texts.append((rel, text))
                    break
            if not texts:
                raise SystemExit("no license text found for web package %s %s" % (name, versions))
            seen[key] = {"name": name, "version": versions, "license": license_name, "texts": texts}
    return [seen[k] for k in sorted(seen.keys())]


def write_table(out, components):
    out.append("| Component | Version | License |")
    out.append("|---|---|---|")
    for c in components:
        out.append("| `%s` | %s | %s |" % (c["name"].replace("|", "\\|"), c["version"].replace("|", "\\|"), c["license"].replace("|", "\\|")))


def write_texts(out, components):
    for c in components:
        out.append("### %s %s" % (c["name"], c["version"]))
        out.append("")
        out.append("License: %s" % c["license"])
        out.append("")
        for rel, text in c["texts"]:
            out.append("#### `%s`" % rel)
            out.append("")
            out.append("```text")
            out.append(text.rstrip("\n"))
            out.append("```")
            out.append("")


def main():
    go = go_components()
    web = web_components()
    out = []
    out.append("# Third-party notices")
    out.append("")
    out.append("ZeroStack itself is licensed under the GNU Affero General Public License v3.0 (see `LICENSE`).")
    out.append("This file lists the third-party components distributed with ZeroStack and their license texts.")
    out.append("It is generated by `scripts/third-party-notices.py` from the Go modules compiled into the")
    out.append("binary and the production web packages bundled into the panel; do not edit it by hand.")
    out.append("The only change to the texts: e-mail addresses are written as `name at host`.")
    out.append("")
    out.append("## Go dependencies")
    out.append("")
    write_table(out, go)
    out.append("")
    out.append("The open-source Go standard library is distributed under the BSD-3-Clause license.")
    out.append("`github.com/gen2brain/webp` bundles libwebp under the BSD-3-Clause license (`lib/LICENSE.libwebp`).")
    out.append("")
    out.append("## Web dependencies")
    out.append("")
    write_table(out, web)
    out.append("")
    out.append("## Go license texts")
    out.append("")
    write_texts(out, go)
    out.append("## Web license texts")
    out.append("")
    write_texts(out, web)
    sys.stdout.write(EMAIL.sub(r"\1 at \2", "\n".join(out)).rstrip() + "\n")


if __name__ == "__main__":
    main()
