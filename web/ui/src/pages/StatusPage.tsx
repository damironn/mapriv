import { useEffect, useRef, useState } from 'react';
import { Topbar } from '../components/ui';
import { api } from '../lib/api';
import type { PublicStats } from '../lib/types';
import { btn, cardCls } from '../lib/ui';
import { cn } from '../lib/utils';

interface Health {
  ok: boolean;
  db: string;
  uptime_s: number;
}

function fmtUptime(s: number): string {
  if (!s || s < 0) return '0m';
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

export default function StatusPage() {
  useEffect(() => {
    document.title = 'Mapriv · Status';
  }, []);
  const [stats, setStats] = useState<PublicStats | null>(null);
  const [health, setHealth] = useState<Health | null>(null);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);
  const lastPushRef = useRef(0);

  useEffect(() => {
    const es = new EventSource('/api/public/events');
    es.addEventListener('stats', (ev) => {
      try {
        setStats(JSON.parse((ev as MessageEvent).data) as PublicStats);
        setUpdatedAt(new Date());
        lastPushRef.current = Date.now();
      } catch {
        /* ignore malformed frame */
      }
    });
    return () => es.close();
  }, []);

  useEffect(() => {
    let stop = false;
    const load = async () => {
      try {
        const h = await fetch('/healthz').then((r) => r.json() as Promise<Health>);
        if (!stop) setHealth({ ok: !!h.ok, db: h.db, uptime_s: h.uptime_s });
      } catch {
        if (!stop) setHealth({ ok: false, db: 'error', uptime_s: 0 });
      }
      try {
        const s = await api<PublicStats>('/api/public/stats');
        if (!stop) setStats(s);
      } catch {
        /* keep the last known numbers */
      }
      if (!stop) setUpdatedAt(new Date());
    };
    void load();
    // Fallback polling only when the SSE stats push has been silent (buffering proxies).
    const t = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      if (Date.now() - lastPushRef.current > 5_000) void load();
    }, 3_000);
    return () => {
      stop = true;
      window.clearInterval(t);
    };
  }, []);

  const ok = health?.ok ?? null;
  const avail = stats?.pool.available ?? 0;
  const total = stats?.pool.total ?? 0;
  const pct = total > 0 ? Math.round((avail / total) * 100) : 0;

  const tiles: Array<[string, string]> = [
    ['Available now', stats ? avail.toLocaleString('en-GB') : '-'],
    ['Mailboxes', stats ? total.toLocaleString('en-GB') : '-'],
    ['In use', stats ? stats.pool.in_use.toLocaleString('en-GB') : '-'],
    ['Claims served', stats ? stats.claimed.toLocaleString('en-GB') : '-'],
    ['Checks run', stats ? stats.checks.total.toLocaleString('en-GB') : '-'],
    ['Jobs run', stats ? stats.jobs.toLocaleString('en-GB') : '-'],
  ];

  return (
    <div className="min-h-screen">
      <Topbar
        badgeText="status"
        right={
          <>
            <a href="/" className={btn('ghost', 'sm')}>
              Free mail
            </a>
            <a href="/docs" className={btn('ghost', 'sm')}>
              Docs
            </a>
          </>
        }
      />

      <main className="max-w-[860px] mx-auto px-3.5 sm:px-5 pt-7 pb-16">
        <h1 className="text-[28px] font-extrabold tracking-tight">Service status</h1>
        <p className="text-muted text-[13.5px] mt-1">Live numbers from the free mail pool and API.</p>

        <section
          className={cn(
            cardCls,
            'mt-5 px-4 py-3.5 flex items-center justify-between gap-3 flex-wrap',
            ok === false && 'border-bad/40',
          )}
        >
          <div className="flex items-center gap-2.5">
            <span
              className={cn(
                'inline-block w-2.5 h-2.5 rounded-full',
                ok === null ? 'bg-dim' : ok ? 'bg-ok animate-pulse' : 'bg-bad',
              )}
            />
            <span className="font-semibold text-[14px]">
              {ok === null ? 'Checking...' : ok ? 'All systems operational' : 'Degraded: database unreachable'}
            </span>
          </div>
          <div className="flex items-center flex-wrap gap-x-4 gap-y-1 text-xs text-dim mt-1">
            <span>API: {ok === null ? '-' : ok ? 'ok' : 'down'}</span>
            <span>DB: {health?.db || '-'}</span>
            <span>Uptime: {health ? fmtUptime(health.uptime_s) : '-'}</span>
            {updatedAt && <span>Updated {updatedAt.toLocaleTimeString('en-GB')}</span>}
          </div>
        </section>

        <section className={cn(cardCls, 'mt-3.5 px-4 py-3.5')}>
          <div className="flex items-center justify-between text-[13px]">
            <span className="font-semibold">Mailbox pool</span>
            <span className="text-dim">
              {stats ? `${avail.toLocaleString()} of ${total.toLocaleString()} free` : '-'}
            </span>
          </div>
          <div className="h-2 rounded-full bg-panel2 overflow-hidden mt-2.5">
            <div
              className="h-full rounded-full bg-gradient-to-r from-accent to-violet transition-[width] duration-500"
              style={{ width: `${pct}%` }}
            />
          </div>
          <p className="text-xs text-dim mt-2">
            Mailboxes are single-use: when a lease ends, the mailbox leaves the pool.
          </p>
        </section>

        <section className="grid grid-cols-2 sm:grid-cols-3 gap-2.5 mt-3.5">
          {tiles.map(([label, value]) => (
            <div key={label} className={cn(cardCls, 'px-3.5 py-2.5')}>
              <div className="text-[10.5px] uppercase tracking-wider text-dim font-bold">{label}</div>
              <div className="text-[21px] font-extrabold tabular-nums mt-0.5">{value}</div>
            </div>
          ))}
        </section>
      </main>
    </div>
  );
}
