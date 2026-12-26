---
name: mapriv-install
description: Install and run Mapriv locally from a fresh clone and verify it works.
---

# Mapriv: local install and run

Use when a user or agent needs to install Mapriv on a machine and start it locally (development or a quick trial).

## Prerequisites

```bash
go version            # needs Go 1.26+
node -v && npm -v     # needs Node 20.19+ / 22.12+ (only to build the frontend)
```

`web/ui/dist` is committed, so a fresh clone can skip npm. Run the frontend build whenever `web/ui/src` changes.

## Steps

1. Enter the repo root and create the environment file:

   ```bash
   cp .env.example .env
   ```

   Set at least `ADMIN_USERNAME`, `ADMIN_PASSWORD` and (optionally) `ADMIN_PATH` (a private slug such as `/panel-7f3a9c12`; default `/admin`).

2. Build the frontend bundle (skippable if `web/ui/dist/index.html` already exists and the UI was not modified):

   ```bash
   make ui     # cd web/ui && npm install && npm run build
   ```

3. Build the Go binary:

   ```bash
   make build  # go build -o bin/mapriv .
   ```

   If Go complains `pattern ui/dist: no matching files found`, step 2 was skipped on a clone without `dist`.

4. Start it:

   ```bash
   ./bin/mapriv          # or: ADDR=:8080 ./bin/mapriv, or: make run
   ```

   It loads `.env` from the current working directory, so run it from the repo root.

5. Verify (use the port from `ADDR`, default 8080):

   ```bash
   curl -s http://127.0.0.1:8080/healthz     # {"ok":true,"status":"ok","db":"ok","uptime_s":N}
   for p in / /docs /status /api/openapi.json; do
     curl -s -o /dev/null -w "$p %{http_code}\n" http://127.0.0.1:8080$p
   done
   ```

   Pages: `/` free mail, `/docs` API docs, `/status` status page, admin at `ADMIN_PATH` (default `/admin`). On first start the admin user is created from `ADMIN_USERNAME` / `ADMIN_PASSWORD`.

## Dev mode

```bash
go run .                         # backend :8080
cd web/ui && npm run dev         # Vite :5173, proxies API paths to VITE_API_TARGET (default http://127.0.0.1:8080)
```

## Demo without real mailboxes

```bash
go run ./cmd/fakeimap -addr 127.0.0.1:1993 \
  -accounts 'username@test.local:password,user2@test.local:password2'

DB_PATH=/tmp/mapriv-demo.db ADDR=:18080 IMAP_INSECURE_TLS=1 CHECK_PACE_MS=0 ./bin/mapriv
```

Seed `imap_cache` for `test.local -> 127.0.0.1:1993` (see README "Development"), log in at the admin path, run the checker with `username@test.local:password`, then open `/`.

## Checks

```bash
go vet ./... && go test ./... -count=1
```

## Pitfalls

- Port busy: `ADDR=:18080 ./bin/mapriv`.
- `admin` login fails: the admin is created only if the user does not exist; reset with `go run ./cmd/setpass -user <name> -pass '<new>'`.
- Admin page 404: path is `ADMIN_PATH`; invalid values fall back to `/admin`.
- `429` on `POST /api/public/session`: `public_claim_per_minute` per IP; `503` means the pool is empty (no public valid accounts yet).
- Tests must never run against a production DB or real mailboxes.
