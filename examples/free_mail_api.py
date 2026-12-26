#!/usr/bin/env python3
"""Mapriv free-mail API helper (stdlib only) — buat alur register/OTP.

Contoh:
  export MAPRIV_URL=http://localhost:8080

  # 1) klaim satu mailbox (eksklusif)
  python3 examples/free_mail_api.py claim
  # → {"token": "...", "email": "xxx@domain", ...}

  # 2) cek uid terakhir sebelum daftar (biar nggak nyangkut pesan lama)
  python3 examples/free_mail_api.py messages <token>

  # 3) daftar di site pakai emailnya, lalu tunggu email verifikasi masuk
  python3 examples/free_mail_api.py wait <token> --after <uid> --q sybil --timeout 30

  # 4) selesai: kembalikan ke pool (atau --permanent buat pensiunkan)
  python3 examples/free_mail_api.py release <token>
"""
import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("MAPRIV_URL", "http://localhost:8080").rstrip("/")


def call(method, path, body=None, timeout=60):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Accept", "application/json")
    if data:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            payload = json.loads(raw)
        except Exception:
            payload = {"error": raw}
        payload.setdefault("http_status", e.code)
        return payload


def claim():
    return call("POST", "/api/public/session", {})


def info(token):
    return call("GET", "/api/public/session/" + token)


def messages(token, q=None, limit=5):
    qs = urllib.parse.urlencode({"limit": limit, **({"q": q} if q else {})})
    return call("GET", f"/api/public/session/{token}/messages?{qs}")


def otp(token, after=0, q=None):
    params = {"after": after}
    if q:
        params["q"] = q
    return call("GET", f"/api/public/session/{token}/otp?{urllib.parse.urlencode(params)}")


def wait(token, after=0, q=None, timeout=25):
    params = {"after": after, "timeout": timeout}
    if q:
        params["q"] = q
    return call("GET", f"/api/public/session/{token}/wait?{urllib.parse.urlencode(params)}", timeout=timeout + 15)


def release(token, permanent=False):
    return call("POST", f"/api/public/session/{token}/release", {"permanent": permanent})


def main():
    ap = argparse.ArgumentParser(description="Mapriv free-mail API helper")
    sub = ap.add_subparsers(dest="cmd", required=True)

    sub.add_parser("claim", help="klaim satu mailbox")

    p = sub.add_parser("messages", help="5 pesan terbaru (uid terakhir buat --after)")
    p.add_argument("token")
    p.add_argument("--q")

    p = sub.add_parser("wait", help="tunggu pesan baru yang cocok (long-poll)")
    p.add_argument("token")
    p.add_argument("--after", type=int, default=0)
    p.add_argument("--q")
    p.add_argument("--timeout", type=int, default=25)

    p = sub.add_parser("otp", help="cek sekali pesan terbaru yang cocok")
    p.add_argument("token")
    p.add_argument("--after", type=int, default=0)
    p.add_argument("--q")

    p = sub.add_parser("info", help="info sesi")
    p.add_argument("token")

    p = sub.add_parser("release", help="kembalikan mailbox ke pool")
    p.add_argument("token")
    p.add_argument("--permanent", action="store_true")

    p = sub.add_parser("register", help="claim → tunggu email verifikasi → print link/otp")
    p.add_argument("--q", help="keyword email verifikasi (mis. nama site)")
    p.add_argument("--timeout", type=int, default=90, help="total detik menunggu")
    p.add_argument("--no-release", action="store_true")

    args = ap.parse_args()

    if args.cmd == "claim":
        out = claim()
    elif args.cmd == "info":
        out = info(args.token)
    elif args.cmd == "messages":
        out = messages(args.token, args.q)
    elif args.cmd == "otp":
        out = otp(args.token, args.after, args.q)
    elif args.cmd == "wait":
        out = wait(args.token, args.after, args.q, args.timeout)
    elif args.cmd == "release":
        out = release(args.token, args.permanent)
    elif args.cmd == "register":
        s = claim()
        if not s.get("success"):
            print(json.dumps(s, indent=2))
            sys.exit(1)
        token, email = s["token"], s["email"]
        print(json.dumps({"email": email, "token": token, "expires_at": s.get("expires_at")}, indent=2))
        print("→ daftar sekarang di site pakai alamat di atas; aku nunggu email masuk...", file=sys.stderr)
        base = messages(token)
        after = max([m["uid"] for m in base.get("messages", [])] or [0])
        deadline = time.time() + args.timeout
        hit = None
        while time.time() < deadline and not hit:
            left = max(1, min(25, int(deadline - time.time())))
            r = wait(token, after, args.q, left)
            if r.get("found"):
                hit = r
            elif r.get("http_status") in (404, 401):
                print(json.dumps(r, indent=2))
                sys.exit(2)
        if not hit:
            print(json.dumps({"found": False, "token": token, "after": after}, indent=2))
            sys.exit(3)
        print(json.dumps({"otp": hit.get("otp"), "codes": hit.get("codes"), "links": hit.get("links"),
                          "from": hit["message"].get("from_addr"), "subject": hit["message"].get("subject"),
                          "uid": hit["message"].get("uid")}, indent=2))
        if not args.no_release:
            release(token, permanent=False)
    else:
        ap.error("unknown command")
        return

    print(json.dumps(out, indent=2))


if __name__ == "__main__":
    main()
