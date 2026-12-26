# AGENTS.md

Agent instructions for **Mapriv**: temp-mail page, IMAP checker, admin panel and public API in one Go binary.
`README.md` is the full reference. This file is the short entry point for any AI assistant.

## Project map

- `main.go` — entry point, env loading, admin bootstrap, HTTP server.
- `web/` — HTTP handlers (auth, admin, checker, mailbox, public API + SSE), embedded assets (`static/`, `ui/dist`).
- `internal/` — `store` (SQLite), `checkrun` (checker workers), `imapx` (IMAP + sanitizer), `detect`, `providers`, `extract`.
- `cmd/setpass` — reset a user password directly in SQLite. `cmd/fakeimap` — in-memory TLS IMAP server for demos and tests.
- `web/ui/` — React 19 + TypeScript + Tailwind v4 + Vite frontend (`src/` → `dist/`, embedded into the binary).
- `skills/` — step-by-step skills written for agents (also reachable via `.claude/skills` symlink).

## Skills (follow these for install / run / deploy)

| Skill | File | Use for |
| --- | --- | --- |
| Install & run locally | `skills/mapriv-install/SKILL.md` | fresh clone, build UI + binary, dev mode, demo IMAP |
| Publish with a tunnel | `skills/mapriv-tunnel/SKILL.md` | Cloudflare quick/named tunnel, reverse proxy |
| Deploy on a server | `skills/mapriv-deploy/SKILL.md` | systemd unit, redeploy, verify, rollback |

When the user asks to install, run, expose or deploy the project, read the matching `SKILL.md` first and follow its steps.

## Commands

```bash
make ui        # build frontend into web/ui/dist (needed before a Go build on a clean clone)
make build     # go build -o bin/mapriv .
make run       # build and start on :8080
make test      # go test ./... -count=1
make vet       # go vet ./...
```

Dev: `go run .` for the API and `cd web/ui && npm run dev` (Vite `:5173`, proxies API paths to `VITE_API_TARGET`, default `http://127.0.0.1:8080`).

## Rules

- Never commit or print secrets: `.env`, `data/`, `bin/`, `*.db*`, `node_modules/` stay untracked; only `.env.example` is tracked.
- Never print real mailbox addresses, passwords or admin credentials in logs, commits or chat output.
- Never test against the production DB or live pool. Use `go test ./...` (fake IMAP) or `DB_PATH=/tmp/... ADDR=:18080` with `cmd/fakeimap`.
- Do not hand-edit `web/ui/dist` or `internal/providers/providers.go`; change the sources and rebuild (`make ui`).
- No hardcoded hosts: build URLs from `window.location.origin` or relative paths. The admin page path comes from `ADMIN_PATH`.
- UI stays dark, English copy, no em dashes in visible text.
- API changes must update `web/static/openapi.json`, `web/ui/src/pages/DocsPage.tsx` and `README.md` together.
- Before finishing: `gofmt -l .`, `go vet ./...`, `go test ./... -count=1`, `cd web/ui && npm run build`.

## Useful defaults

- Port `:8080` (`ADDR`), DB `data/mapriv.db` (`DB_PATH`), admin page `ADMIN_PATH` (default `/admin`).
- Health check: `GET /healthz` → `{"ok":true,"db":"ok","uptime_s":N}`.
- `429` on login = 5 failed attempts per IP in 15 minutes. `429` on claim = `public_claim_per_minute`. `503` on claim = pool empty.
- Forgot admin password: `go run ./cmd/setpass -db data/mapriv.db -user <name> -pass '<new>'`.
