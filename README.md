# Mapriv

![Mapriv](assets/banner.png)

Self-hosted temp-mail platform and IMAP account checker in one Go binary.

It checks IMAP `email:password` combos, stores the valid mailboxes in SQLite, publishes them to a public pool, and serves a free-mail page plus an HTTP API (with live updates) for reading verification mail, OTPs and links.

- **`/`**: free mail page. Claims a mailbox, shows the inbox live, reads messages in a modal.
- **`/docs`**: API documentation with a working **Try it** button on every endpoint.
- **`/status`**: public status page (health, DB, uptime, pool availability, counters).
- **Admin panel**: IMAP checker, accounts, mailbox viewer, users, settings, job history (page path from `ADMIN_PATH`).

---

## Contents

- [Features](#features)
- [Stack](#stack)
- [Requirements](#requirements)
- [Install & run](#install--run)
- [Configuration](#configuration)
- [Pages and routes](#pages-and-routes)
- [Free mail API](#free-mail-api)
- [Checker](#checker)
- [Runtime settings](#runtime-settings)
- [Development](#development)
- [Deployment](#deployment)
- [Operations and security](#operations-and-security)
- [Project layout](#project-layout)
- [Tools and examples](#tools-and-examples)
- [Star history](#star-history)

---

## Features

**Free mail**
- Exclusive mailbox lease per session: one mailbox cannot be handed to two callers at once.
- Fixed TTL (`public_session_minutes`, default 10): counted from the claim. Refreshing the page or polling the API never extends it; when it runs out the public mailbox is deleted. Configurable from admin **Settings** in minutes/hours/days (e.g. 10 minutes, 3 days, 7 days, up to 30 days).
- Access URL `/m/<token>`: reopen the same mailbox (bookmark or share it) while its lease is still active.
- Meta-only access links: in the admin **Link** modal, enable **Only Meta messages** to make that link expose only messages from Meta sender domains (`meta.com`, `facebook.com`, `facebookmail.com`, `fb.com`, `instagram.com`, `whatsapp.com`, including subdomains). Non-Meta messages are excluded from lists, total, search, OTP/wait, SSE and direct UID lookup (404). The session payload carries `only_meta: true`.
- Global Meta-only free mail: the admin **Settings** toggle `public_only_meta` applies the same Meta sender filter to every free-mail claim (and takes effect immediately for active public sessions; admin access links keep their own per-link setting).
- Access key gate: admin **Settings** toggle `public_require_key` (default off) protects new free-mail claims. Keys are managed in the **Free mail access keys** card (or `/admin/keys`): **Generate new key** creates a server-generated key (or add a custom value, min 8 chars), each with an optional label and expiry (never, 1 hour, 1 day, 7 days, 30 days, 90 days). Only SHA-256 hashes are stored and the plaintext is shown once. Multiple keys can be active at once: adding a key never invalidates existing ones; **Revoke** deletes one key only (other keys and existing sessions keep working). Expired keys are rejected with `Access key expired` and deleted automatically (key rows only; sessions, accounts and other keys are untouched). Enabling the gate requires at least one active key, and the last active key cannot be revoked while the gate is on. Visitors enter a key once on `/`; the browser remembers it (update it if that key is revoked or expires). `POST /api/public/session` accepts any active key via `X-Access-Key` header or JSON body `{"key":"..."}` when the gate is on; active sessions and `/m/<token>` links keep working without the key. Invalid key attempts are rate-limited per IP (10/min).
- Single-use pool: when a lease ends (expiry, Change address, or **Delete**) the mailbox row is deleted from the database, so it never returns to the free mail pool. **Delete** removes the mailbox and its messages permanently.
- Live inbox over Server-Sent Events (`hello`, `mail`, `expired`) with a 10 second polling fallback.
- Newest 5 messages per page, keyword search, full message reader with sanitized HTML.
- OTP / code / link extraction on every message (`otp`, `codes`, `links`).
- Long-poll `wait` endpoint for flows that register on a site and wait for the mail.

**Checker (admin)**
- Combo input `email:password`, one per line, processed by a worker pool (`CHECK_PACE_MS` pause per check).
- IMAP autodetection: provider map, autoconfig/ISPDB, DNS SRV, MX lookup, host pattern probing.
- Keyword search (comma separated) with per-account hit count.
- Per-user daily quota, job history, job state restored after restart.
- `auto_publish`: valid accounts go straight into the public pool (can be turned off).

**Admin panel**
- Accounts: filter/search, pagination, publish toggle per row, **Publish all**, **Remove duplicates**, **Copy all** (`email|password|host:port`), **Delete all**, export, single delete. Per row, **Link** generates a shareable access URL (`/m/<token>`) with a custom expiry in minutes/hours/days (up to 30 days); the link locks the mailbox while active and simply expires (the mailbox is kept) when it runs out. When the account already has an active link the modal shows it and lets you **Update link** (new expiry and/or Only Meta, same URL) or **New link** (revoke and generate a fresh URL). Publishing (`Publish all`) also removes duplicates first; the background ticker dedupes every 5 minutes.
- **Links** tab: lists every active admin access link with its shareable URL (`/m/<token>`), mailbox email, expiry time remaining, Only Meta flag and last used time, so links stay viewable after creation. **Generate link** picks a valid idle account (searchable), a TTL preset or custom value and the Only Meta option. **Update** changes an active link's expiry and/or Only Meta flag while keeping the token and URL; **Revoke** removes the link and unlocks the mailbox without deleting it; links also disappear from the list automatically when their TTL runs out.
- **Publish all** safety: only valid, never-used, idle accounts are published. Used accounts (`use_count > 0`), accounts currently leased/in use (including active admin access links), retired accounts and non-valid rows are skipped and reported as `skipped`, so a deliberately unpublished/used mailbox can never leak into the free mail pool. Creating an admin access link marks that mailbox as used.
- Filter: paste a combo list, auto-delete combos by mail domain (comma-separated extra domains; hardcoded defaults: `@libero.it`, `@live.com`, `@virgilio.it`, `@telefonica.net`, `@freenet.de`, `@t-online.de`, `@tiscali.it`, `@outlook.com`, `@msn.com`, `@hotmail.com`, `@suddenlink.net`, `@aliyun.com`, `@gotoc.cc`, `@centurylink.net`, `@windstream.net`, `@floppymail.com`, `@buzzlemail.com`, `@6ip.us`), remove duplicates (by email / email+password / exact line), drop invalid lines, strip extra tokens (captcha, tags, spaces), then **Copy all** as clean `email:password`. Runs entirely in the browser, nothing is stored.
- Mailbox viewer: login over IMAP, folders, search, read message, move to Trash / delete.
- Users: create/edit/delete, role, quota, suspend, unlimited, quota reset.
- Settings: runtime registry (see [Runtime settings](#runtime-settings)).
- Jobs: history of checker runs.

**Platform**
- Single binary: frontend bundle and static assets are embedded (`embed.FS`).
- SQLite storage with a pure-Go driver (no CGO).
- Hardened by default: security headers, admin-only checker endpoints, aggregate-only public pool stats, claim rate limit per IP, login brute-force guard, `HttpOnly`/`Secure`/`SameSite=Lax` session cookie.
- `GET /healthz` for monitoring and a request log with session tokens redacted.
- OpenAPI 3.0 spec at `/api/openapi.json`.

---

## Stack

| Part | Choice |
| --- | --- |
| Backend | Go 1.26, `net/http` (stdlib mux), `modernc.org/sqlite`, `emersion/go-imap` |
| Frontend | React 19 + TypeScript + Tailwind CSS v4, built with Vite 7 |
| Storage | SQLite (`accounts`, `check_jobs`, `users`, `sessions`, `mail_sessions`, `settings`, `imap_cache`) |
| Embedding | `//go:embed static ui/dist` inside `web/` |

---

## Requirements

- **Go 1.26+** (module declares `go 1.26.0`)
- **Node.js 20.19+ or 22.12+** with npm (only to build the frontend bundle)
- Linux or macOS; systemd recommended for production
- Outbound network access for IMAP (ports 993/143) and DNS lookups

The frontend build output (`web/ui/dist`) is embedded at Go build time. Build the UI once, and again whenever you change files under `web/ui/src`.

---

## Install & run

```bash
# 1) get the code
git clone <your-repo-url> mapriv
cd mapriv

# 2) environment
cp .env.example .env
$EDITOR .env        # set ADMIN_USERNAME, ADMIN_PASSWORD and ADMIN_PATH at minimum

# 3) build the frontend (output: web/ui/dist)
cd web/ui
npm install
npm run build
cd ../..

# 4) build the Go binary
go build -o bin/mapriv .

# 5) run
./bin/mapriv       # listens on :8080 by default
```

Open:

- `http://localhost:8080/`: free mail page
- `http://localhost:8080/docs`: API docs
- `http://localhost:8080/status`: status page
- `http://localhost:8080/admin` (or your `ADMIN_PATH`): admin panel

On first start the server creates the admin user from `ADMIN_USERNAME` / `ADMIN_PASSWORD` if that user does not exist yet.

A `Makefile` wraps the common tasks:

```bash
make ui       # npm install + npm run build inside web/ui
make build    # go build -o bin/mapriv .
make run      # build and run
make test     # go test ./... -count=1
make vet      # go vet ./...
make clean    # remove bin/ and web/ui/dist
```

---

## Configuration

Environment variables, loaded from `.env` in the working directory (real environment variables take precedence):

| Variable | Default | Description |
| --- | --- | --- |
| `ADMIN_USERNAME` | `admin` | Admin username created on first start. |
| `ADMIN_PASSWORD` | `changeme` | Admin password for first start and for `cmd/setpass`. |
| `ADMIN_PATH` | `/admin` | Page path of the admin SPA. Use a private slug such as `/panel-7f3a9c12`. Unsafe or conflicting values fall back to `/admin`. API routes stay under `/admin/*`. |
| `ADDR` | `:8080` | HTTP listen address. |
| `DB_PATH` | `data/mapriv.db` | SQLite file; the parent directory is created automatically. |
| `DEFAULT_DAILY_QUOTA` | `1000` | Daily check quota for newly created users. |
| `CHECK_PACE_MS` | `500` | Pause between IMAP checks per worker in milliseconds (`0` = no pause). |
| `IMAP_INSECURE_TLS` | unset | Set to `1` to accept self-signed IMAP certificates (local demo only). |
| `VITE_API_TARGET` | `http://127.0.0.1:8080` | Proxy target for the frontend dev server (`npm run dev` only). |

Keep `.env` out of version control (it is listed in `.gitignore`).

---

## Pages and routes

Frontend routes (React Router, served by the Go binary):

| Path | Purpose |
| --- | --- |
| `/` | Free mail page (temp-mail flow + API link). |
| `/docs` | API documentation with interactive **Try it**. |
| `/status` | Public status: health, DB, uptime, pool availability, counters. |
| `ADMIN_PATH` (default `/admin`) | Admin panel. |

Backend endpoints of interest:

| Path | Auth | Purpose |
| --- | --- | --- |
| `/healthz` | none | `{"ok":true,"status":"ok","db":"ok","uptime_s":12}` (`503` if the DB is down). |
| `/api/openapi.json` | none | OpenAPI 3.0 specification (import into Postman/Insomnia/Swagger). |
| `/api/public/*` | session token in path | Free mail API (below). |
| `/admin/*` | admin session | Admin API: stats, users, settings, accounts. |
| `/auth/*` | public | Login, logout, me, register. |
| `/start_check`, `/stop_check`, `/get_status`, `/get_valid_text`, `/jobs`, `/mailbox/*` | admin session | Checker and mailbox viewer. |

---

## Free mail API

The base URL is whatever host serves the app. The docs page builds every URL from the current origin; nothing is hardcoded.

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/api/public/stats` | Aggregate stats: pool size, total claims, checks run, jobs, uptime. |
| `GET` | `/api/public/events` | Server-Sent Events stream: pushes the stats payload whenever the pool changes (drives the live counters on `/` and `/status`). |
| `GET` | `/api/public/mailboxes` | Pool counts only (`total`, `available`, `in_use`) plus `require_key` (whether new free-mail claims need an access key). Never lists addresses. |
| `POST` | `/api/public/session` | Claim a free mailbox. `429` when rate limited, `503` when the pool is empty, `401` when `public_require_key` is enabled and the key is missing, invalid/revoked, or expired (`Access key expired`). Send any active key in `X-Access-Key` header or JSON body `{"key":"..."}`. `only_meta: true` appears on admin access links with that option, or on every free-mail session while `public_only_meta` is enabled. |
| `GET` | `/api/public/session/{token}` | Session info with fixed expiry; the token is also the `/m/<token>` access URL handle. |
| `GET` | `/api/public/session/{token}/messages?q=&offset=` | Newest messages (max 5 per page) with keyword search. For `only_meta` sessions only Meta senders are counted and returned. |
| `GET` | `/api/public/session/{token}/message/{uid}` | Full message plus `otp`, `codes`, `links`. Returns 404 for non-Meta messages on an `only_meta` session. |
| `GET` | `/api/public/session/{token}/otp?q=&after=` | Newest matching message with extracted OTP/link (single check). |
| `GET` | `/api/public/session/{token}/wait?q=&after=&timeout=` | Long-poll up to 30 seconds for the next matching message. |
| `GET` | `/api/public/session/{token}/events` | Server-Sent Events stream: `hello`, `mail`, `expired`. |
| `POST` | `/api/public/session/{token}/release` | Delete the mailbox (single-use pool). Response carries `deleted:true`; admin links only end the link. |

Quick flow:

```bash
BASE=http://localhost:8080

# 1) claim a mailbox (add -H "X-Access-Key: YOUR_KEY" when public_require_key is on)
curl -s -X POST "$BASE/api/public/session"
# {"success":true,"token":"...","email":"abc@domain.tld","expires_at":"...","expires_in":599,...}

# 2) note the newest uid before signing up
curl -s "$BASE/api/public/session/$TOKEN/messages"

# 3) sign up on the site, then wait for the verification mail
curl -s "$BASE/api/public/session/$TOKEN/wait?after=$UID&q=site&timeout=25"
# {"found":true,"otp":"482913","links":["https://..."],"message":{...}}

# 4) release the mailbox (or "permanent":true to retire it)
curl -s -X POST -d '{"permanent":false}' "$BASE/api/public/session/$TOKEN/release"
```

Notes:

- There is no mandatory API key when `public_require_key` is off: the session token returned by `POST /api/public/session` is the capability. When the admin enables the gate, new claims require any active access key (`X-Access-Key` header or body `key`), while existing session tokens and `/m/<token>` links still work without it. Revoking or expiring a key only affects future claims: an expired key returns `401` with `{"error":"Access key expired"}` until it is auto-deleted, and a revoked key is rejected like an unknown key; existing sessions stay valid.
- One mailbox is tied to one active session; other callers get a different address.
- The session TTL is fixed at claim time (`public_session_minutes`, default 10, up to 30 days). Reads, polling and page refreshes never extend it. When admin enables `public_only_meta`, the session payload reports `only_meta: true` and only Meta senders are visible.
- Mailboxes are single-use: when a lease expires, is released or deleted, the account row is removed from the database and the pool shrinks by one.
- Errors use `{"success":false,"error":"..."}` with HTTP `400`, `404`, `429` or `503` (IMAP/mailbox failures are `503`, missing messages `404`; `502` is avoided because Cloudflare replaces origin `502` responses with its own error page).
- SSE endpoints push updates (`stats` for pool counters, `hello`/`mail`/`expired` for a mailbox session). When a proxy buffers `text/event-stream`, the web UI falls back to polling (2s for counters, 10s for the inbox) and the **Live** badge only shows while frames actually arrive.

The full reference (parameters, response bodies, field descriptions, Try it) lives at `/docs`.

---

## Checker

Open the admin panel and go to **Checker**:

1. Paste combos, one per line: `name@domain.com:password`.
2. Optionally add keywords (comma separated) to flag matches.
3. Press **Start check**. Progress, valid/invalid counters and the valid table update live.
4. Publish valid rows from the checkbox in **Checker**, or from the **Accounts** tab (also **Publish all**).

Behavior:

- IMAP server detection runs per domain: provider map, autoconfig/ISPDB, DNS SRV, MX, then host pattern probing. Results are cached in `imap_cache`.
- Valid mailboxes are stored once: email addresses are trimmed and lowercased, so re-checking an existing mailbox updates its single row instead of inserting a duplicate. The database also enforces case/whitespace-insensitive uniqueness.
- Save options: when keywords are supplied, **Save valid results** lets you choose **With keyword** and/or **Without keyword**. **Without keyword** is on by default; **With keyword** is off by default, is disabled when no keywords are entered, and only saves once you tick it. The browser remembers both choices. Unchecked categories still appear in the live Valid results table with a `not saved` marker, but are not written to the database or auto-published. Valid accounts whose INBOX is empty (`0` messages) are never saved or auto-published either; they stay in the live Valid results table marked `not saved`.
- With `auto_publish` enabled (default), saved valid accounts enter the public pool immediately.
- Jobs and results are persisted in SQLite. After a restart the last job is restored and anything that was still running is marked `interrupted`.
- The daily quota applies to non-admin users (`DEFAULT_DAILY_QUOTA`, overridable per user).

---

## Runtime settings

Editable in admin → **Settings** (stored in the `settings` table):

| Key | Type | Default | Range | Meaning |
| --- | --- | --- | --- | --- |
| `default_daily_quota` | int | `1000` | `0..1000000` | Daily checks for newly created users. |
| `max_threads` | int | `10` | `1..100` | Parallel IMAP workers for a job. |
| `mailbox_session_minutes` | int | `30` | `5..1440` | Idle minutes before admin mailbox viewer sessions expire. |
| `allow_self_register` | bool | `true` | n/a | Allow sign-ups from the login page. |
| `auto_publish` | bool | `true` | n/a | Publish valid results to the free mail pool automatically. |
| `public_session_minutes` | int | `10` | `1..43200` | Public mailbox lease TTL in minutes (1 minute to 30 days; fixed from claim). |
| `public_only_meta` | bool | `false` | n/a | Free-mail sessions only expose messages from Meta sender domains (same filter as admin access links). |
| `public_require_key` | bool | `false` | n/a | Require an active access key (managed in **Settings → Free mail access keys** / `/admin/keys`) for new free-mail claims. Enabling without at least one non-expired key is rejected. |
| `public_claim_per_minute` | int | `30` | `0..10000` | Claims allowed per IP per minute (`0` = unlimited). Invalid access-key attempts are separately capped at 10/min per IP. |

Access key management (admin session, hashes stored as SHA-256, plaintext returned only once at creation):

- `GET /admin/keys` — list keys (`id`, `name`, `created_at`, `expires_at`, `last_used_at`, `expired`) plus `active`, `total`, `require_key`. Expired keys are purged before listing.
- `POST /admin/keys` — create a key. Body: optional `name` (max 80 chars), optional `key` (custom value, 8–256 chars; server generates a random key when omitted), optional `ttl_minutes` (`0` = never, max `525600` = 1 year). Returns the plaintext `key` once plus its metadata `item`. Existing keys keep working.
- `DELETE /admin/keys/{id}` — revoke (delete) one key. Returns `404` for unknown ids and `400` when it is the last active key while `public_require_key` is on. Existing mailbox sessions and other keys are unaffected.

Expired keys are deleted automatically every minute (only rows in `public_access_keys`; sessions, accounts and other keys are untouched) and on list. The old single-key settings fields (`public_access_key`, `public_access_key_ttl_minutes`, `public_access_key_hash`, `public_access_key_expires_at`) were removed; a legacy key is migrated into `public_access_keys` on startup. `PATCH /admin/settings` only manages the regular settings table.

---

## Development

```bash
# terminal 1: Go backend on :8080
./bin/mapriv          # or: go run .

# terminal 2: Vite dev server on :5173 with API proxy
cd web/ui
npm run dev            # proxies /api, /auth, /admin, /mailbox, /jobs, /healthz to :8080
```

Frontend source (`web/ui/src`):

```
src/
  main.tsx, App.tsx, styles.css      entry, router, Tailwind theme tokens
  lib/       api.ts (fetch wrapper), types.ts, utils.ts, ui.ts (class helpers)
  components/ ui.tsx (Toast, Modal, Topbar, Stat), Code.tsx, TryIt.tsx, EmailReader.tsx
  pages/     FreeMail.tsx, Admin.tsx, DocsPage.tsx, StatusPage.tsx
  pages/admin/ CheckerTab, AccountsTab, LinksTab, MailboxTab, FilterTab, UsersTab, SettingsTab, JobsTab
```

Testing:

```bash
go vet ./...
go test ./... -count=1
```

AI agent skills (step-by-step instructions an agent can follow) live in `skills/` — a plain folder any assistant can read (`.claude/skills` is a symlink to it so Claude Code picks them up too):

| Skill | Covers |
| --- | --- |
| `mapriv-install` | Install from a clone, build UI + binary, run locally, dev mode, demo IMAP. |
| `mapriv-tunnel` | Publish a local instance with Cloudflare Tunnel (quick or named) or a reverse proxy. |
| `mapriv-deploy` | systemd install, redeploy, verification, rollback, password reset. |

The test suite (`web/e2e_test.go`) starts an in-memory TLS IMAP server (`emersion/go-imap/backend/memory`) and covers: login, checker, accounts, mailbox viewer, free mail sessions, OTP/wait, SSE events, stats, hardening rules, custom admin path, login rate limit and cookie flags.

Local demo without real mailboxes:

```bash
go run ./cmd/fakeimap -addr 127.0.0.1:1993 \
  -accounts 'username@test.local:password,user2@test.local:password2'

# then run the server with IMAP_INSECURE_TLS=1 and check the demo combos above
```

---

## Deployment

### systemd (sample)

`/etc/systemd/system/mapriv.service`:

```ini
[Unit]
Description=Mapriv: IMAP checker + free mail (Go)
After=network.target

[Service]
Type=simple
User=youruser
WorkingDirectory=/opt/mapriv
ExecStart=/opt/mapriv/bin/mapriv
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now mapriv
systemctl is-active mapriv
journalctl -u mapriv -f
```

### Exposure

The app speaks plain HTTP; terminate TLS in front of it:

- Cloudflare Tunnel: `cloudflared tunnel --url http://127.0.0.1:8080` (a quick tunnel prints a random hostname each start; use a named tunnel for a stable hostname).
- Or any reverse proxy (nginx, Caddy) on the same host. When a proxy sets `X-Forwarded-Proto: https`, session cookies automatically get the `Secure` flag.

### Backups

Everything lives in the SQLite file (`DB_PATH`, default `data/mapriv.db`). A consistent online backup:

```bash
sqlite3 data/mapriv.db ".backup 'backups/mapriv-$(date +%F).db'"
```

---

## Operations and security

- **Admin page path**: `ADMIN_PATH` (default `/admin`). The path is injected into `index.html` (`window.__ADMIN_PATH__`), so no frontend rebuild is needed to change it. Admin API endpoints stay under `/admin/*` and still require an admin session.
- **Login rate limit**: 5 failed attempts per IP within 15 minutes returns `429 Too many failed sign-in attempts. Try again later.` A successful login resets the counter.
- **Session cookie**: `HttpOnly`, `SameSite=Lax`, and `Secure` when the request is HTTPS (`r.TLS` or `X-Forwarded-Proto: https`).
- **Password reset**: `go run ./cmd/setpass -db data/mapriv.db -user admin -pass 'new-password'` (omit `-pass` to use `ADMIN_PASSWORD` from `.env`). Works without the server running.
- **Request log**: `GET /api/public/session/:token/messages -> 200 (12.4ms)` on stdout/journald. Session tokens are redacted; `/assets/*`, `/healthz` and SSE streams are skipped.
- **HTTP timeouts**: ReadHeader 10s, Read 60s, Write 90s (headroom for the 30s long-poll and SSE, which clears its own write deadline), Idle 120s.
- **Security headers** on every response: `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, `Permissions-Policy: geolocation=(), microphone=(), camera=()`.
- **Public API exposure**: the public pool only returns counts, never addresses or slugs. Mailboxes are readable only through a session token.
- **Admin-only**: all checker endpoints, accounts (which include passwords), users, settings and the mailbox viewer.
- **SQLite indexes**: `accounts(is_public,status,retired)`, `accounts(last_checked_at)`, `check_jobs(started_at)`, `mail_sessions(expires_at)`, `sessions(expires_at)`.
- **Housekeeping**: a background ticker runs every minute: releases expired leases and deletes expired or orphaned mail session rows, deduplicates accounts every 5 minutes, clears expired login sessions every 30 minutes and keeps only the newest 200 checker jobs.

---

## Project layout

```
mapriv/
├── assets/banner.png          README banner
├── assets/social-preview.png  GitHub social preview (1280x640)
├── LICENSE                    MIT
├── main.go                     env loading, bootstrap admin, HTTP server, graceful shutdown
├── Makefile                    ui / build / test / vet / run helpers
├── cmd/
│   ├── fakeimap/main.go        in-memory TLS IMAP demo server
│   └── setpass/main.go         reset a user's password in SQLite
├── examples/
│   └── free_mail_api.py        stdlib-only Python client (claim / messages / wait / release)
├── internal/
│   ├── store/                  SQLite schema, queries, mail sessions (store.go, mailsession.go)
│   ├── checkrun/               worker pool and job manager
│   ├── imapx/                  IMAP check, message fetch, folders, TLS config
│   ├── detect/                 IMAP server autodetection
│   ├── providers/              built-in provider/domain map
│   └── extract/                OTP / code / link extraction
└── web/
    ├── server.go               router, middleware, healthz, embedded assets, admin path
    ├── auth.go                 login/register/logout, cookie handling
    ├── admin.go                accounts, users, settings, stats handlers
    ├── checker.go              checker endpoints
    ├── mailbox.go              admin mailbox viewer endpoints
    ├── public.go               free mail API, SSE stream, stats
    ├── ratelimit.go            per-IP rate limiter, login guard
    ├── static/                 favicon.svg, openapi.json
    ├── ui/                     frontend (React + TypeScript + Tailwind, Vite)
    │   ├── src/                source
    │   └── dist/               build output, embedded into the binary
    └── e2e_test.go             end-to-end tests with a fake IMAP server
```

---

## Tools and examples

**Python helper** (`examples/free_mail_api.py`, stdlib only):

```bash
export MAPRIV_URL=http://localhost:8080   # any host that serves this app

python3 examples/free_mail_api.py claim
python3 examples/free_mail_api.py messages <token>
python3 examples/free_mail_api.py wait <token> --after <uid> --q site --timeout 30
python3 examples/free_mail_api.py otp <token> --after <uid>
python3 examples/free_mail_api.py info <token>
python3 examples/free_mail_api.py release <token> [--permanent]
python3 examples/free_mail_api.py register --q site --timeout 90   # claim -> wait -> release
```

Subcommands: `claim`, `messages`, `wait`, `otp`, `info`, `release`, `register`.

**OpenAPI**: download `/api/openapi.json` and import it into Postman, Insomnia or Swagger UI.

**Admin tools**:

```bash
go run ./cmd/setpass -user admin -pass 'new-password'   # reset a password
go run ./cmd/fakeimap -addr 127.0.0.1:1993             # demo IMAP server
```

---

## Star history

<a href="https://star-history.com/#damironn/mapriv&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=damironn/mapriv&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=damironn/mapriv&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=damironn/mapriv&type=Date" />
  </picture>
</a>

---

## License

MIT. See [LICENSE](LICENSE).
