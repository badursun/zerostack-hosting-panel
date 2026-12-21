#!/usr/bin/env python3
"""Deterministic DNS answers for the browser tests.

The control process is started with ZEROSTACK_DNS_SERVER pointing here so that no test
depends on a public resolver or on the network. Every name below a test domain answers
the same way every run:

  * localhost and *.localhost        -> 127.0.0.1
  * names with a "dns-ok-" label     -> the server address from ZEROSTACK_PUBLIC_IPS
  * names with a "dns-retry-" label  -> SERVFAIL for E2E_DNS_FAIL_SECONDS, then NXDOMAIN
  * anything else                    -> NXDOMAIN

Only the questions the panel asks are handled (A and AAAA); other types get an empty
NOERROR answer. Queries are read from UDP on 127.0.0.1:$E2E_DNS_PORT.
"""

import os
import socket
import struct
import sys
import time

PORT = int(os.environ.get("E2E_DNS_PORT", "18583"))
PUBLIC_IP = os.environ.get("E2E_PUBLIC_IP", "192.0.2.10")
FAIL_SECONDS = float(os.environ.get("E2E_DNS_FAIL_SECONDS", "1.0"))

TYPE_A = 1
TYPE_AAAA = 28
NOERROR = 0
SERVFAIL = 2
NXDOMAIN = 3

first_seen = {}


def skip_name(data, at):
    while at < len(data):
        length = data[at]
        at += 1
        if length == 0:
            return at
        if length & 0xC0 == 0xC0:
            return at + 1
        at += length
    raise ValueError("truncated name")


def name_at(data, at):
    labels = []
    while at < len(data):
        length = data[at]
        at += 1
        if length == 0:
            break
        if length & 0xC0 == 0xC0:
            raise ValueError("compressed question")
        labels.append(data[at : at + length].decode("ascii", "replace"))
        at += length
    return ".".join(labels).lower()


def answer(query, now):
    if len(query) < 12:
        return None
    ident, flags, qdcount = struct.unpack("!HHH", query[:6])
    if qdcount != 1:
        return None
    qend = skip_name(query, 12)
    qtype, qclass = struct.unpack("!HH", query[qend : qend + 4])
    question = query[12 : qend + 4]
    name = name_at(query, 12)
    rd = flags & 0x0100
    head_flags = 0x8000 | rd | 0x0080  # QR, copy RD, RA

    if name == "localhost" or name.endswith(".localhost"):
        rcode, records = NOERROR, [(TYPE_A, socket.inet_aton("127.0.0.1"))] if qtype == TYPE_A else []
    elif "dns-ok-" in name:
        rcode, records = NOERROR, [(TYPE_A, socket.inet_aton(PUBLIC_IP))] if qtype == TYPE_A else []
    elif "dns-retry-" in name:
        seen = first_seen.setdefault(name, now)
        if now - seen < FAIL_SECONDS:
            rcode, records = SERVFAIL, []
        else:
            rcode, records = NXDOMAIN, []
    else:
        rcode, records = NXDOMAIN, []

    answers = b""
    for rtype, rdata in records:
        answers += struct.pack("!HHHIH", 0xC00C, rtype, qclass, 60, len(rdata)) + rdata
    return (
        struct.pack("!HHHHHH", ident, head_flags | rcode, 1, len(records), 0, 0)
        + question
        + answers
    )


def main():
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    sock.bind(("127.0.0.1", PORT))
    print(f"e2e-dns listening on 127.0.0.1:{PORT}", file=sys.stderr, flush=True)
    while True:
        try:
            query, addr = sock.recvfrom(4096)
            reply = answer(query, time.monotonic())
            if reply is not None:
                sock.sendto(reply, addr)
        except KeyboardInterrupt:
            return
        except Exception as err:  # keep serving other queries
            print(f"e2e-dns: {err}", file=sys.stderr, flush=True)


if __name__ == "__main__":
    main()
