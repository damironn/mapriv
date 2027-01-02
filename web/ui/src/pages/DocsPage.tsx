import { useEffect, useState } from 'react';
import { ArrowUpRight, ChevronRight } from 'lucide-react';
import { Topbar } from '../components/ui';
import { CodeBlock, CopyButton } from '../components/Code';
import TryIt from '../components/TryIt';
import { btn } from '../lib/ui';
import { cn } from '../lib/utils';

const NAV_GROUPS: Array<{ title: string; items: Array<[string, string]> }> = [
  {
    title: 'Start',
    items: [
      ['quickstart', 'Quick start'],
      ['auth', 'Auth & sessions'],
    ],
  },
  {
    title: 'Endpoints',
    items: [
      ['pool', 'Pool'],
      ['session', 'Session'],
      ['messages', 'Messages'],
    ],
  },
  {
    title: 'Reference',
    items: [
      ['fields', 'Key fields'],
      ['errors', 'Errors & limits'],
    ],
  },
];

const SECTION_IDS = NAV_GROUPS.flatMap((g) => g.items.map(([id]) => id));

function useActiveSection(): string {
  const [active, setActive] = useState(SECTION_IDS[0]);
  useEffect(() => {
    const els = SECTION_IDS.map((id) => document.getElementById(id)).filter(Boolean) as HTMLElement[];
    if (!els.length || !('IntersectionObserver' in window)) return;
    const io = new IntersectionObserver(
      (entries) => {
        const visible = entries
          .filter((e) => e.isIntersecting)
          .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top);
        if (visible.length) setActive(visible[0].target.id);
      },
      { rootMargin: '-72px 0px -65% 0px', threshold: 0 },
    );
    els.forEach((el) => io.observe(el));
    return () => io.disconnect();
  }, []);
  return active;
}

function MethodChip({ method }: { method: 'GET' | 'POST' }) {
  return (
    <span
      className={cn(
        'font-mono text-[11px] font-bold tracking-wide px-2 py-0.5 rounded-md border',
        method === 'GET' ? 'text-ok border-ok/30 bg-ok/10' : 'text-accent2 border-accent/35 bg-accent/10',
      )}
    >
      {method}
    </span>
  );
}

function Endpoint({
  method,
  path,
  desc,
  params,
  response,
  note,
  tryit = true,
}: {
  method: 'GET' | 'POST';
  path: string;
  desc: string;
  params?: Array<{ name: string; desc: string }>;
  response?: string;
  note?: string;
  tryit?: boolean;
}) {
  return (
    <article className="rounded-xl border border-line bg-panel/70">
      <div className="flex items-center gap-2.5 flex-wrap px-4 pt-4">
        <MethodChip method={method} />
        <code className="font-mono text-[12.5px] text-ink break-all">{path}</code>
        <CopyButton text={path} className="ml-auto shrink-0" />
      </div>
      <p className="px-4 mt-2 text-[13px] text-muted">{desc}</p>

      {params && (
        <div className="px-4 mt-3 rounded-lg border border-line overflow-hidden">
          <table className="w-full border-collapse text-[12px]">
            <thead>
              <tr className="bg-white/[0.02] text-dim text-[11px] uppercase tracking-wider">
                <th className="text-left px-3 py-1.5 font-bold">Query</th>
                <th className="text-left px-3 py-1.5 font-bold">Description</th>
              </tr>
            </thead>
            <tbody>
              {params.map((p) => (
                <tr key={p.name} className="border-t border-line">
                  <td className="px-3 py-1.5 font-mono text-accent2 whitespace-nowrap">{p.name}</td>
                  <td className="px-3 py-1.5 text-muted">{p.desc}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {note && <p className="px-4 mt-2 text-xs text-dim">{note}</p>}

      {response && (
        <details className="group px-4 pb-4 mt-3">
          <summary className="inline-flex items-center gap-1 text-xs text-dim hover:text-muted cursor-pointer select-none">
            <ChevronRight size={13} className="transition-transform group-open:rotate-90" />
            Example response
          </summary>
          <pre className="mt-2 rounded-lg border border-line bg-[#0b0e14] px-3 sm:px-3.5 py-3 overflow-x-auto font-mono text-[11px] sm:text-[11.5px] leading-relaxed text-[#cfd6e6]">
            {response}
          </pre>
        </details>
      )}

      {tryit && <TryIt method={method} path={path} params={params} />}
    </article>
  );
}

const quickstart = (origin: string) => `B=${origin}

# 1. claim a mailbox
curl -s -X POST $B/api/public/session
# {"token":"8be151...","email":"abc@domain.tld","expires_at":"...","available":12}

# 2. note the latest uid, then sign up on the site
curl -s "$B/api/public/session/$TOKEN/messages"

# 3. wait for the verification email
curl -s "$B/api/public/session/$TOKEN/wait?after=$UID&q=site&timeout=25"
# {"found":true,"otp":"482913","links":["https://site.tld/verify?token=..."]}

# 4. delete the mailbox (single-use: removed from the pool for good)
curl -s -X POST -d '{"permanent":false}' "$B/api/public/session/$TOKEN/release"`;

export default function DocsPage() {
  const active = useActiveSection();
  useEffect(() => {
    document.title = 'Mapriv · API Docs';
  }, []);
  const origin = typeof window !== 'undefined' ? window.location.origin : '';

  return (
    <div className="min-h-screen">
      <Topbar
        badgeText="docs"
        right={
          <a href="/" className={btn('ghost', 'sm')}>
            Free mail
          </a>
        }
      />

      <div className="max-w-[1120px] mx-auto px-3.5 sm:px-5 pt-6 pb-24 grid grid-cols-[210px_minmax(0,1fr)] gap-6 sm:gap-8 max-[900px]:grid-cols-1">
        <aside className="sticky top-[72px] self-start max-h-[calc(100vh-96px)] overflow-y-auto max-[900px]:static max-[900px]:border-b max-[900px]:border-line max-[900px]:pb-3">
          <nav className="flex flex-col gap-0.5 max-[900px]:flex-row max-[900px]:flex-wrap max-[900px]:gap-1.5">
            {NAV_GROUPS.map((g) => (
              <div key={g.title} className="contents max-[900px]:block max-[900px]:w-full">
                <div className="text-[11px] uppercase tracking-wider text-dim font-bold mt-3.5 mb-1 ml-2 first:mt-0 max-[900px]:mt-2">
                  {g.title}
                </div>
                {g.items.map(([id, label]) => (
                  <a
                    key={id}
                    href={'#' + id}
                    className={cn(
                      'px-2.5 py-1.5 rounded-lg text-[12.5px] no-underline border truncate',
                      active === id
                        ? 'text-accent2 bg-accent/10 border-accent/25'
                        : 'text-muted border-transparent hover:text-ink hover:bg-white/5',
                    )}
                  >
                    {label}
                  </a>
                ))}
              </div>
            ))}
          </nav>
        </aside>

        <main className="min-w-0">
          <header className="pb-2">
            <h1 className="text-[32px] font-extrabold tracking-tight leading-tight">API Free Mail</h1>
            <p className="text-muted text-[14px] max-w-[560px] mt-1.5">
              Claim a mailbox, wait for incoming mail, and grab the OTP or verification link. All over HTTP.
            </p>
            <div className="flex flex-wrap items-center gap-2 mt-4">
              <span className="inline-flex items-center gap-2 pl-3 pr-2 py-1.5 rounded-lg border border-line bg-panel2 font-mono text-[12px] text-ink">
                {origin}
                <CopyButton text={origin} />
              </span>
              <a
                href="/api/openapi.json"
                target="_blank"
                rel="noopener"
                title="OpenAPI 3.0 spec"
                className={btn('ghost', 'sm')}
              >
                Spec <ArrowUpRight size={13} />
              </a>
            </div>
          </header>

          <section id="quickstart" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Quick start</h2>
            <CodeBlock label="bash" code={quickstart(origin)} />
            <p className="text-xs text-dim mt-2">
              Python helper: <code className="font-mono bg-white/5 px-1.5 py-0.5 rounded">python3 examples/free_mail_api.py register --q site</code>
            </p>
          </section>

          <section id="auth" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Auth &amp; sessions</h2>
            <ul className="text-[13px] text-muted flex flex-col gap-2 pl-4 list-disc marker:text-accent">
              <li>
                No API key. <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">POST /api/public/session</code>{' '}
                returns <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">token</code>; pass it in the path.
              </li>
              <li>
                One mailbox is tied to a single active session, so other callers get a different address. The pool is
                single-use: once a lease ends (expiry, release or delete) the mailbox is removed for good.
              </li>
              <li>
                Access URL:{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">/m/{'{token}'}</code>{' '}
                reopens the same mailbox while the lease is still active.
              </li>
              <li>
                Admin access links can enable <b>Only Meta messages</b>. The session then reports{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">only_meta: true</code>{' '}
                and every list, search, OTP, wait and SSE endpoint only sees messages whose sender domain is Meta
                (meta.com, facebook.com, facebookmail.com, fb.com, instagram.com, whatsapp.com and subdomains). Direct
                lookup of a hidden message returns 404.
              </li>
              <li>
                Fixed TTL <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">public_session_minutes</code>{' '}
                (default 10 minutes, configurable up to 30 days in admin Settings): counted from the claim.
                Refreshing or polling never extends it; once it runs out the token returns 404 and the public mailbox
                is deleted.
              </li>
              <li>
                Admin <b>Settings → Free mail: Only Meta messages</b>{' '}
                (<code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">public_only_meta</code>)
                applies the Meta sender filter to every free-mail claim; the session reports{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">only_meta: true</code>.
                Admin access links keep their own per-link option.
              </li>
              <li>
                When admin enables{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">public_require_key</code>,
                new claims need any active access key from admin <b>Settings → Free mail access keys</b>; send it in the{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">X-Access-Key</code>{' '}
                header or JSON body <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">{'{"key":"..."}'}</code>.
                Multiple keys can be active at once: adding a key keeps existing keys working, and revoking one only blocks
                future claims with that key (existing sessions and other keys stay valid). Keys can have an expiry; an expired
                key returns 401{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">Access key expired</code>{' '}
                and is deleted automatically (key rows only; sessions are untouched). Active sessions and{' '}
                <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">/m/&#123;token&#125;</code>{' '}
                links keep working without the key.
              </li>
            </ul>
          </section>

          <section id="pool" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Pool</h2>
            <Endpoint
              method="GET"
              path="/api/public/mailboxes"
              desc="Pool stats (aggregate). Never returns the address list."
              response={`{"success":true,"total":106,"available":104,"in_use":2}`}
            />
            <Endpoint
              method="GET"
              path="/api/public/stats"
              desc="Aggregate numbers for the landing page and status page: pool size, total claims served, checks run, uptime."
              response={`{
  "success": true,
  "pool": {"total": 106, "available": 100, "in_use": 6},
  "claimed": 412,
  "jobs": 11,
  "checks": {"valid": 386, "invalid": 3908, "total": 4294},
  "uptime_s": 3725
}`}
            />
            <Endpoint
              method="GET"
              path="/api/public/events"
              desc="Server-Sent Events stream for the public counters. Pushes a stats event whenever the pool changes (claim, release, expiry, new valid accounts)."
              note="Streaming endpoint (EventSource or curl -N). Not testable from this button."
              tryit={false}
            />
          </section>

          <section id="session" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Session</h2>
            <div className="flex flex-col gap-3">
              <Endpoint
                method="POST"
                path="/api/public/session"
                desc={'Claim one free mailbox. Rate limit: public_claim_per_minute per IP (default 30). TTL: public_session_minutes (default 10 minutes, max 30 days). When admin enables public_require_key, send any active access key via X-Access-Key header or JSON body {"key":"..."}. Revoked keys are rejected like invalid keys; expired keys return 401 "Access key expired".'}
                response={`{
  "success": true,
  "token": "8be151c29d0f7a3de14e8fe8",
  "email": "abc@domain.tld",
  "expires_at": "2026-12-25T13:25:09Z",
  "expires_in": 599,
  "available": 12,
  "endpoints": { "messages": "/api/public/session/8be151.../messages", ... }
}`}
                note="401 = access key required/invalid/revoked/expired when public_require_key is on · 429 = rate limited · 503 = pool empty · only_meta follows admin setting public_only_meta"
              />
              <Endpoint
                method="GET"
                path="/api/public/session/{token}"
                desc="Session info with fixed expiry. Does not extend the lease."
                response={`{"success":true,"token":"8be151...","email":"abc@domain.tld","expires_at":"...","expires_in":599,"available":12}`}
              />
              <Endpoint
                method="POST"
                path="/api/public/session/{token}/release"
                desc="Delete the mailbox now. Public mailboxes are single-use, so the session ends and the account row is removed from the pool for good. Admin access links only end the link and unlock the mailbox."
                response={`{"success":true,"released":true,"deleted":true,"permanent":false,"available":13}`}
              />
            </div>
          </section>

          <section id="messages" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Messages</h2>
            <div className="flex flex-col gap-3">
              <Endpoint
                method="GET"
                path="/api/public/session/{token}/messages"
                desc="Up to 5 latest messages. total is the inbox count; for only_meta sessions (admin link or public_only_meta) both only count Meta senders."
                params={[
                  { name: 'q', desc: 'Keyword. Searched in From/To/Subject, then body.' },
                  { name: 'offset', desc: 'Default 0. offset=5 returns messages 6 and onward.' },
                ]}
                response={`{
  "success": true,
  "email": "abc@domain.tld",
  "total": 6, "limit": 5, "offset": 0,
  "messages": [
    {"uid": 11, "subject": "Newsletter #7", "from_name": "Service",
     "from_addr": "4@shop.test", "date": "2026-01-02T14:30:00Z", "unread": true}
  ]
}`}
              />
              <Endpoint
                method="GET"
                path="/api/public/session/{token}/message/{uid}"
                desc="Full message body plus otp, codes, links."
                response={`{
  "success": true,
  "message": {
    "uid": 48852,
    "subject": "Confirm your Sybil account",
    "from_addr": "noreply@sybil.com",
    "date": "2026-12-25T12:32:57Z",
    "body_text": "Confirm your email address ...",
    "body_html": "<p>Confirm your email address ...</p>",
    "attachments": [],
    "otp": "",
    "codes": [],
    "links": ["https://sybil.com/verify-email#token=PNKU..."]
  }
}`}
              />
              <Endpoint
                method="GET"
                path="/api/public/session/{token}/otp"
                desc="Grab the latest matching message (uid > after) and return its OTP/link. No waiting."
                params={[
                  { name: 'q', desc: 'Keyword, e.g. the site name.' },
                  { name: 'after', desc: 'Only messages with uid > after (0 = all).' },
                ]}
                response={`{"success":true,"found":true,"otp":"482913","codes":["482913"],
 "links":["https://site.tld/verify?token=abc123"],"message":{...}}`}
                note="No match yet returns found:false"
              />
              <Endpoint
                method="GET"
                path="/api/public/session/{token}/wait"
                desc="Long-poll: checks the inbox every 2s until a new message arrives or timeout."
                params={[
                  { name: 'q', desc: 'Keyword (empty = any new message).' },
                  { name: 'after', desc: 'Last processed UID.' },
                  { name: 'timeout', desc: 'Seconds, 1–30 (default 20).' },
                ]}
                response={`{"success":true,"found":false,"timed_out":true,"email":"abc@domain.tld","otp":"","codes":[],"links":[]}`}
              />
              <Endpoint
                method="GET"
                path="/api/public/session/{token}/events"
                desc="Server-Sent Events stream: pushes mail the moment the inbox changes. Events: hello, mail, expired. Heartbeat every 15s."
                note="Streaming endpoint, connect with EventSource or curl -N. Not testable from this button."
                tryit={false}
              />
            </div>
          </section>

          <section id="fields" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Field penting</h2>
            <div className="rounded-xl border border-line overflow-hidden">
              <table className="w-full border-collapse text-[12.5px]">
                <tbody className="text-muted">
                  {[
                    ['otp', 'Best code candidate (4–8 digit/alnum from context patterns). Empty when ambiguous or the email uses a link.'],
                    ['codes', 'All code candidates, most contextual first (max 10).'],
                    ['links', 'http(s) URLs from HTML hrefs + text, deduped (max 20).'],
                    ['uid', 'Message number in the mailbox; increases over time and is used for after.'],
                    ['total', 'Total messages in the inbox (or only Meta messages for an only_meta session), not the number returned.'],
                    ['expires_in', 'Seconds left before the fixed TTL expires (counted from claim; never extended).'],
                  ].map(([k, v]) => (
                    <tr key={k} className="border-b border-line last:border-b-0">
                      <td className="px-3.5 py-2 font-mono text-accent2 whitespace-nowrap w-[110px]">{k}</td>
                      <td className="px-3.5 py-2">{v}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section id="errors" className="mt-9 scroll-mt-20">
            <h2 className="text-[19px] font-bold mb-2.5">Error &amp; limit</h2>
            <p className="text-[13px] text-muted mb-2.5">
              Format error: <code className="font-mono text-[12px] bg-white/5 px-1.5 py-0.5 rounded text-ink">{'{"success":false,"error":"..."}'}</code>
            </p>
            <div className="grid grid-cols-2 max-[640px]:grid-cols-1 gap-3">
              <div className="rounded-xl border border-line overflow-hidden">
                <table className="w-full border-collapse text-[12.5px]">
                  <tbody className="text-muted">
                    {[
                      ['400', 'Invalid parameter'],
                      ['404', 'Unknown / expired token'],
                      ['429', 'Per-IP claim rate limit'],
                      ['503', 'Mailbox pool empty or IMAP mailbox read failed'],
                    ].map(([c, d]) => (
                      <tr key={c} className="border-b border-line last:border-b-0">
                        <td className="px-3.5 py-1.5 font-mono text-ink w-[52px]">{c}</td>
                        <td className="px-3.5 py-1.5">{d}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <ul className="text-[12.5px] text-muted flex flex-col gap-1.5 pl-4 list-disc marker:text-accent">
                <li>5 latest messages per page (limit clamped to 5)</li>
                <li>1 mailbox = 1 active session, no duplicates</li>
                <li>wait holds up to 30 seconds per call</li>
                <li>Lease defaults to 10 minutes (public_session_minutes), fixed from claim and configurable up to 30 days</li>
              </ul>
            </div>
          </section>
        </main>
      </div>
    </div>
  );
}
