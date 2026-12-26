---
name: mapriv-tunnel
description: Expose a locally running Mapriv instance to the internet with a tunnel or reverse proxy.
---

# Mapriv: expose with a tunnel

Use when the user wants a public URL for a Mapriv instance running on `127.0.0.1:8080` (or another `ADDR`).

## Option A: Cloudflare quick tunnel (fastest, URL changes on restart)

1. Make sure the app is up: `curl -s http://127.0.0.1:8080/healthz`.
2. Start the tunnel:

   ```bash
   cloudflared tunnel --url http://127.0.0.1:8080 --no-autoupdate
   ```

   In the foreground the banner prints the public `https://<random>.trycloudflare.com` URL. For a background process, run it as a systemd unit and read the URL from its log:

   ```bash
   cloudflared tunnel --url http://127.0.0.1:8080 --no-autoupdate
   journalctl -u cloudflared-mapriv --no-pager -n 200 | grep -oE 'https://[a-z0-9-]+\.trycloudflare\.com' | tail -1
   ```

3. Verify through the public URL:

   ```bash
   U=<public-url>
   for p in / /docs /status /healthz /api/openapi.json; do curl -s -o /dev/null -w "$p %{http_code}\n" "$U$p"; done
   ```

   Quick tunnels sometimes reject non-browser clients: if `curl` gets `403`, retry with `-A 'Mozilla/5.0'`.

## Option B: Cloudflare named tunnel (stable hostname)

```bash
cloudflared tunnel login
cloudflared tunnel create mapriv
cloudflared tunnel route dns mapriv mail.example.com
cloudflared tunnel run --url http://127.0.0.1:8080 mapriv
```

Use this when the user needs a URL that does not change; put the tunnel credentials in `~/.cloudflared/` and run it as a systemd service.

## Option C: reverse proxy (nginx / Caddy)

Terminate TLS in front of `127.0.0.1:8080` and pass `X-Forwarded-Proto: https` (Caddy does this automatically). The app then marks session cookies `Secure`.

For SSE endpoints (`/api/public/session/{token}/events`) disable response buffering (nginx: `proxy_buffering off;`).

## systemd unit for a tunnel

```ini
[Unit]
Description=Cloudflare quick tunnel for Mapriv
After=network.target mapriv.service
Wants=mapriv.service

[Service]
Type=simple
User=<user>
ExecStart=/usr/local/bin/cloudflared tunnel --url http://127.0.0.1:8080 --no-autoupdate
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
```

## Rules

- Never write the tunnel hostname into app code, docs, or config files that get committed. The API docs page builds every URL from `window.location.origin`.
- Quick tunnel URLs change every time cloudflared restarts; if you restart it, read and report the new URL.
- Do not restart an existing tunnel just to change app config; restart the app unit instead.
- HTTPS access is required for cookies to work the same way as production (the `Secure` flag is set when `X-Forwarded-Proto: https`).
