---
name: mapriv-deploy
description: Build, deploy and verify Mapriv (Go temp-mail + IMAP checker) on a Linux server with systemd.
---

# Mapriv deploy

Use when installing, redeploying or troubleshooting a Mapriv instance on a Linux host.

## 1. Build

```bash
cp .env.example .env    # first time only; set ADMIN_USERNAME, ADMIN_PASSWORD, ADMIN_PATH
make ui                 # frontend -> web/ui/dist (required before Go build)
make build              # -> bin/mapriv
make test               # go test ./... (fake IMAP, no external mail)
```

## 2. Install service

Write `/etc/systemd/system/mapriv.service` (replace `<user>` and paths):

```ini
[Unit]
Description=Mapriv: IMAP checker, free mail and admin panel (Go)
After=network.target

[Service]
Type=simple
User=<user>
WorkingDirectory=/opt/mapriv
Environment=PATH=/usr/local/bin:/usr/bin:/bin
ExecStart=/opt/mapriv/bin/mapriv
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now mapriv
sudo systemctl restart mapriv    # on redeploys, after rebuilding bin/mapriv
```

Run it from the directory that contains `.env` (systemd `WorkingDirectory`); env vars already set on the host win over `.env`.

## 3. Verify

```bash
systemctl is-active mapriv
journalctl -u mapriv -n 30 --no-pager        # expect: "admin panel page: /<ADMIN_PATH>"
curl -s http://127.0.0.1:8080/healthz        # {"ok":true,"status":"ok","db":"ok","uptime_s":N}
for p in / /docs /status /api/openapi.json; do
  curl -s -o /dev/null -w "$p %{http_code}\n" http://127.0.0.1:8080$p
done
```

The admin page is at `ADMIN_PATH` from `.env` (default `/admin`); `/admin` returns 404 when a custom path is set. That is expected.

## 4. Exposure

- Reverse proxy or Cloudflare Tunnel to `http://127.0.0.1:8080`. No scheme/host config lives in the app.
- HTTPS via proxy (`X-Forwarded-Proto: https`) makes session cookies `Secure` automatically.

## 5. Rollback / recovery

- Backup SQLite before schema changes: `sqlite3 data/mapriv.db ".backup 'backups/mapriv-$(date +%F).db'"`.
- Reset an account password without the server: `go run ./cmd/setpass -db data/mapriv.db -user admin -pass '<new>'`.
- Stale browser assets: `/assets/*` is content-hashed and immutable, `index.html` is `no-store`; a hard reload is enough.

## Redeploy (existing install)

```bash
cd /opt/mapriv && git pull --ff-only        # or copy the new tree
make ui && make build && make test
sudo systemctl restart mapriv
curl -s http://127.0.0.1:8080/healthz
```

Restart the tunnel only if its binary/config changed; a tunnel restart changes quick-tunnel URLs. Restarting the app does not touch tunnel URLs.

## Related skills

- `mapriv-install` — local install, run, dev mode, demo IMAP.
- `mapriv-tunnel` — public URL via Cloudflare Tunnel or reverse proxy.

## Safety

- Never copy `.env`, `data/` or `bin/` between machines via git.
- Do not restart a production tunnel/proxy just to rename services; point the unit at the new binary instead.
- Do not test with real provider mailboxes on a production DB; use `cmd/fakeimap` or `go test`.
