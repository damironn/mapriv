import { useCallback, useEffect, useRef, useState } from 'react';
import { Copy, Inbox, Link2, Lock, Mail, RefreshCw, Shuffle, Trash2 } from 'lucide-react';
import { useNavigate, useParams } from 'react-router-dom';
import EmailReader from '../components/EmailReader';
import { Empty, Topbar, useToast } from '../components/ui';
import { api, ApiError } from '../lib/api';
import type { Envelope, MessageDetail, PublicSession, PublicStats } from '../lib/types';
import { btn, cardCls, inputCls } from '../lib/ui';
import { cn, copyText, fmtDate } from '../lib/utils';

const STORE_KEY = 'mapriv_session';
const OWNER_KEY = 'mapriv_owner';
const KEY_STORE_KEY = 'mapriv_access_key';
const REFRESH_SEC = 10;

function readStoredAccessKey(): string {
  try {
    return (localStorage.getItem(KEY_STORE_KEY) || '').trim();
  } catch {
    return '';
  }
}

function writeStoredAccessKey(key: string) {
  try {
    if (key) localStorage.setItem(KEY_STORE_KEY, key);
    else localStorage.removeItem(KEY_STORE_KEY);
  } catch {
    /* private mode */
  }
}

// Human countdown: days/hours for long leases, mm:ss for the last hour.
function fmtLeft(sec: number): string {
  if (sec >= 86400) {
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    return `${d}d ${h}h ${m}m`;
  }
  if (sec >= 3600) {
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    return `${h}h ${m}m`;
  }
  return `${String(Math.floor(sec / 60)).padStart(2, '0')}:${String(sec % 60).padStart(2, '0')}`;
}

export default function FreeMail() {
  const { toast } = useToast();
  const { token: urlToken } = useParams<{ token: string }>();
  const navigate = useNavigate();
  useEffect(() => {
    document.title = 'Mapriv · Free Mail';
  }, []);
  const [session, setSession] = useState<PublicSession | null>(null);
  const [addrState, setAddrState] = useState<'loading' | 'ready' | 'empty' | 'locked'>('loading');
  const [keyInput, setKeyInput] = useState('');
  const [keyError, setKeyError] = useState('');
  const [keyBusy, setKeyBusy] = useState(false);
  const [keyPrompt, setKeyPrompt] = useState(false);
  const [messages, setMessages] = useState<Envelope[]>([]);
  const [total, setTotal] = useState(0);
  const [search, setSearch] = useState('');
  const [activeMsg, setActiveMsg] = useState<MessageDetail | null>(null);
  const [msgLoading, setMsgLoading] = useState(false);
  const [readUids, setReadUids] = useState<Set<number>>(new Set());
  const [nextRefresh, setNextRefresh] = useState(REFRESH_SEC);
  const [now, setNow] = useState(Date.now());
  const [live, setLive] = useState(false);
  const [owner, setOwner] = useState(true);
  const [stats, setStats] = useState<PublicStats | null>(null);

  const sessionRef = useRef<PublicSession | null>(null);
  const activeMsgRef = useRef<MessageDetail | null>(null);
  const searchRef = useRef('');
  const loadingRef = useRef(false);
  const booted = useRef(false);
  const lastLiveRef = useRef(0);
  const lastStatsRef = useRef(0);
  const expiringRef = useRef(false);

  useEffect(() => {
    activeMsgRef.current = activeMsg;
  }, [activeMsg]);
  useEffect(() => {
    searchRef.current = search;
  }, [search]);

  const applySession = useCallback((s: PublicSession, opts?: { owner?: boolean }) => {
    const mine = opts?.owner !== false;
    sessionRef.current = s;
    setSession(s);
    setAddrState('ready');
    setOwner(mine);
    try {
      localStorage.setItem(STORE_KEY, s.token);
      // Marks the tab that claimed this mailbox; other tabs/devices opening the
      // access URL are read-only viewers (no Change address / Delete buttons).
      if (mine) sessionStorage.setItem(OWNER_KEY, s.token);
      else sessionStorage.removeItem(OWNER_KEY);
    } catch {
      /* private mode */
    }
    // The access URL is the canonical handle for this mailbox: /m/<token>.
    if (window.location.pathname !== `/m/${s.token}`) navigate(`/m/${s.token}`, { replace: true });
  }, [navigate]);

  const releaseSession = useCallback(async (token: string) => {
    try {
      await api(`/api/public/session/${token}/release`, { method: 'POST', body: {} });
    } catch {
      /* ignore */
    }
  }, []);

  const loadMessages = useCallback(
    async (silent = false) => {
      const s = sessionRef.current;
      if (!s || loadingRef.current) return;
      loadingRef.current = true;
      const q = searchRef.current.trim();
      const url = `/api/public/session/${s.token}/messages?limit=5${q ? '&q=' + encodeURIComponent(q) : ''}`;
      try {
        const d = await api<{ messages: Envelope[]; total: number; expires_at: string }>(url);
        setMessages(d.messages || []);
        setTotal(d.total || 0);
        if (d.expires_at) {
          const next = { ...s, expires_at: d.expires_at };
          sessionRef.current = next;
          setSession(next);
        }
      } catch (err) {
        if (err instanceof ApiError && err.status === 404) {
          toast('Session expired, switching address', 'err');
          await claimNew(false);
          return;
        }
        if (!silent) toast(err instanceof Error ? err.message : 'Failed to load messages', 'err');
      } finally {
        loadingRef.current = false;
        setNextRefresh(REFRESH_SEC);
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [toast],
  );

  const claimNew = useCallback(
    async (releaseOld = true, providedKey?: string) => {
      const oldToken = sessionRef.current?.token;
      const storedKey = providedKey === undefined ? readStoredAccessKey() : '';
      const key = providedKey !== undefined ? providedKey.trim() : storedKey;
      const body = key ? { key } : {};
      setAddrState('loading');
      let s: PublicSession | null = null;
      let lastErr: unknown = null;
      const tryClaim = () => api<PublicSession>('/api/public/session', { method: 'POST', body });
      try {
        s = await tryClaim();
      } catch (err) {
        lastErr = err;
        const keyErr = err instanceof ApiError && err.status === 401;
        if (oldToken && releaseOld && !keyErr) {
          // Pool may be empty because we still hold the old address: release it and retry once.
          await releaseSession(oldToken);
          try {
            s = await tryClaim();
          } catch (err2) {
            lastErr = err2;
          }
        }
      }
      if (!s) {
        const keyErr = lastErr instanceof ApiError && lastErr.status === 401;
        if (keyErr) {
          if (providedKey === undefined) writeStoredAccessKey('');
          const expired = lastErr instanceof ApiError && /expired/i.test(lastErr.message);
          setKeyError(
            expired
              ? 'Access key expired. Ask the administrator for a new key.'
              : providedKey !== undefined
                ? 'Invalid access key'
                : storedKey
                  ? 'Access key is invalid or was revoked'
                  : 'Enter the access key to claim a mailbox',
          );
          if (oldToken) {
            // Keep the current mailbox when only the new claim was denied.
            setAddrState('ready');
            setKeyPrompt(true);
            toast(expired ? 'Access key expired' : 'Access key required to change address', 'err');
          } else {
            sessionRef.current = null;
            setSession(null);
            setAddrState('locked');
            setMessages([]);
            setTotal(0);
            try {
              localStorage.removeItem(STORE_KEY);
            } catch {
              /* ignore */
            }
          }
          return;
        }
        sessionRef.current = null;
        setSession(null);
        setAddrState('empty');
        try {
          localStorage.removeItem(STORE_KEY);
        } catch {
          /* ignore */
        }
        setMessages([]);
        setTotal(0);
        if (lastErr instanceof Error) toast(lastErr.message, 'err');
        return;
      }
      if (providedKey !== undefined && providedKey.trim()) writeStoredAccessKey(providedKey.trim());
      setKeyError('');
      setKeyInput('');
      setKeyPrompt(false);
      if (oldToken && releaseOld && oldToken !== s.token) await releaseSession(oldToken);
      applySession(s);
      setMessages([]);
      setTotal(0);
      setReadUids(new Set());
      setNextRefresh(REFRESH_SEC);
      loadMessages(true);
    },
    [applySession, releaseSession, loadMessages, toast],
  );

  const submitAccessKey = async (releaseOld = false) => {
    const key = keyInput.trim();
    if (!key) {
      setKeyError('Enter the access key');
      return;
    }
    setKeyBusy(true);
    setKeyError('');
    try {
      await claimNew(releaseOld, key);
    } finally {
      setKeyBusy(false);
    }
  };

  // First load: resume stored session, else claim a new mailbox.
  useEffect(() => {
    if (booted.current) return;
    booted.current = true;
    let cancelled = false;
    (async () => {
      // An access URL (/m/<token>) always wins; otherwise try the last mailbox
      // used in this browser.
      let candidate = urlToken || '';
      if (!candidate) {
        try {
          candidate = localStorage.getItem(STORE_KEY) || '';
        } catch {
          candidate = '';
        }
      }
      if (candidate) {
        try {
          const d = await api<PublicSession>(`/api/public/session/${candidate}`);
          if (cancelled) return;
          let mine = true;
          if (urlToken) {
            try {
              mine = sessionStorage.getItem(OWNER_KEY) === urlToken;
            } catch {
              mine = false;
            }
          }
          applySession(d, { owner: mine });
          await loadMessages(true);
          return;
        } catch {
          if (urlToken) toast('This mailbox link has expired or was deleted', 'err');
          try {
            localStorage.removeItem(STORE_KEY);
          } catch {
            /* ignore */
          }
        }
      }
      if (!cancelled) {
        let needKey = false;
        try {
          const cfg = await api<{ require_key?: boolean }>('/api/public/mailboxes');
          needKey = !!cfg.require_key;
        } catch {
          /* fall through to the claim attempt */
        }
        if (cancelled) return;
        if (needKey && !readStoredAccessKey()) {
          setKeyError('');
          setAddrState('locked');
          return;
        }
        await claimNew(false);
      }
    })();
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 1s ticker: countdown + fallback refresh (only when the SSE stream is down).
  useEffect(() => {
    const t = window.setInterval(() => {
      setNow(Date.now());
      // Fixed lease: when the countdown hits zero the server has already deleted
      // the mailbox, so refresh to switch to a fresh address straight away.
      const cur = sessionRef.current;
      if (cur && !expiringRef.current && Date.now() >= new Date(cur.expires_at).getTime()) {
        expiringRef.current = true;
        void loadMessages(true).finally(() => {
          expiringRef.current = false;
        });
      }
      setNextRefresh((v) => {
        if (v <= 1) {
          // Poll as a safety net when the SSE stream has not delivered anything
          // recently (some proxies buffer text/event-stream).
          const stale = Date.now() - lastLiveRef.current > 10_000;
          if (stale && sessionRef.current && !activeMsgRef.current && document.visibilityState === 'visible') {
            void loadMessages(true);
          }
          return REFRESH_SEC;
        }
        return v - 1;
      });
    }, 1000);
    return () => window.clearInterval(t);
  }, [loadMessages, live]);

  // Shared pool numbers (refresh every 20s so the page feels alive).
  const fetchStats = useCallback(async () => {
    try {
      const d = await api<PublicStats>('/api/public/stats');
      setStats(d);
    } catch {
      /* ignore transient errors */
    }
  }, []);

  useEffect(() => {
    void fetchStats();
    // 2s tick; it only hits the API when the SSE push has been silent for 5s
    // (proxies that buffer event streams would otherwise freeze the counters).
    const t = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      if (Date.now() - lastStatsRef.current > 5_000) void fetchStats();
    }, 2_000);
    return () => window.clearInterval(t);
  }, [fetchStats]);

  // A new lease changes the free count: refresh the strip immediately.
  useEffect(() => {
    if (session?.token) void fetchStats();
  }, [session?.token, fetchStats]);

  // Live pool counters: the server pushes a stats event whenever the pool changes.
  useEffect(() => {
    const es = new EventSource('/api/public/events');
    es.addEventListener('stats', (ev) => {
      try {
        setStats(JSON.parse((ev as MessageEvent).data) as PublicStats);
        lastStatsRef.current = Date.now();
      } catch {
        /* ignore malformed frame */
      }
    });
    return () => es.close();
  }, []);

  // Live inbox: Server-Sent Events push new mail instead of waiting for the next poll.
  useEffect(() => {
    const tok = session?.token;
    if (!tok) {
      setLive(false);
      return;
    }
    const applyMeta = (d: { expires_at?: string }) => {
      if (!d.expires_at) return;
      setSession((prev) => (prev && prev.token === tok ? { ...prev, expires_at: d.expires_at! } : prev));
      if (sessionRef.current && sessionRef.current.token === tok) {
        sessionRef.current = { ...sessionRef.current, expires_at: d.expires_at };
      }
    };
    const es = new EventSource(`/api/public/session/${tok}/events`);
    es.addEventListener('hello', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data) as { expires_at?: string; total?: number };
        setLive(true);
        lastLiveRef.current = Date.now();
        applyMeta(d);
        if (typeof d.total === 'number') setTotal(d.total);
      } catch {
        /* ignore malformed frame */
      }
    });
    es.addEventListener('mail', (ev) => {
      setLive(true);
      lastLiveRef.current = Date.now();
      try {
        const d = JSON.parse((ev as MessageEvent).data) as { expires_at?: string; total?: number };
        applyMeta(d);
        if (typeof d.total === 'number') setTotal(d.total);
      } catch {
        /* ignore malformed frame */
      }
      void loadMessages(true);
    });
    es.addEventListener('expired', () => {
      es.close();
      setLive(false);
      toast('Session expired, switching address', 'err');
      void claimNew(false);
    });
    es.onerror = () => {
      setLive(false);
      if (es.readyState === EventSource.CLOSED) void claimNew(false);
    };
    return () => {
      es.close();
      setLive(false);
    };
  }, [session?.token, loadMessages, claimNew, toast]);

  // Reset the live markers whenever the mailbox changes.
  useEffect(() => {
    lastLiveRef.current = Date.now();
  }, [session?.token]);

  const deleteMailbox = async () => {
    const s = sessionRef.current;
    if (!s) return;
    if (!window.confirm('Delete this mailbox and its messages? This cannot be undone.')) return;
    try {
      await api(`/api/public/session/${s.token}/release`, { method: 'POST', body: { permanent: true } });
      toast('Mailbox deleted', 'ok');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Delete failed', 'err');
    }
    sessionRef.current = null;
    setActiveMsg(null);
    await claimNew(false);
  };

  const copyAccessLink = async () => {
    if (!session) return;
    const ok = await copyText(`${window.location.origin}/m/${session.token}`);
    toast(ok ? 'Access link copied' : 'Copy failed', ok ? 'ok' : 'err');
  };

  const openMessage = async (uid: number) => {
    const s = sessionRef.current;
    if (!s) return;
    setReadUids((prev) => new Set(prev).add(uid));
    setMsgLoading(true);
    try {
      const d = await api<{ message: MessageDetail }>(`/api/public/session/${s.token}/message/${uid}`);
      setActiveMsg(d.message);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to open message', 'err');
    } finally {
      setMsgLoading(false);
    }
  };

  const expiryLeft = session ? Math.max(0, Math.round((new Date(session.expires_at).getTime() - now) / 1000)) : 0;
  const more = total > messages.length;

  return (
    <div className="min-h-screen">
      <Topbar
        badgeText="free mail"
        right={
          <a href="/docs" className={btn('ghost', 'sm')}>
            Docs
          </a>
        }
      />

      <main className="max-w-[860px] mx-auto px-3.5 sm:px-5 pt-5 sm:pt-6 pb-16">
        {addrState === 'locked' ? (
          <section className={cn(cardCls, 'px-5 py-6 max-w-[560px] mx-auto')}>
            <div className="flex items-center gap-2 text-accent2 font-bold text-base">
              <Lock size={18} /> Free mail is protected
            </div>
            <p className="text-xs text-dim mt-2 mb-4">
              Enter the access key to claim a free mailbox. Ask the administrator if you don't have one.
            </p>
            <div className="flex flex-col sm:flex-row gap-2">
              <input
                type="password"
                className={inputCls}
                placeholder="Access key"
                value={keyInput}
                onChange={(e) => {
                  setKeyInput(e.target.value);
                  if (keyError) setKeyError('');
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void submitAccessKey(false);
                }}
                autoComplete="off"
                autoFocus
                aria-label="Access key"
              />
              <button
                type="button"
                className={btn('primary')}
                onClick={() => void submitAccessKey(false)}
                disabled={keyBusy || !keyInput.trim()}
              >
                {keyBusy ? 'Checking...' : 'Unlock free mail'}
              </button>
            </div>
            {keyError && <div className="text-xs text-bad mt-2.5">{keyError}</div>}
          </section>
        ) : (
          <>
        {keyPrompt && session && (
          <section className={cn(cardCls, 'px-4 py-3 mb-3.5')}>
            <div className="flex flex-col sm:flex-row gap-2 sm:items-center">
              <span className="text-xs text-warn font-semibold inline-flex items-center gap-1.5 sm:mr-1">
                <Lock size={14} /> Access key required to change address
              </span>
              <input
                type="password"
                className={cn(inputCls, 'flex-1 max-w-[300px] py-1.5')}
                placeholder="Access key"
                value={keyInput}
                onChange={(e) => {
                  setKeyInput(e.target.value);
                  if (keyError) setKeyError('');
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void submitAccessKey(true);
                }}
                autoComplete="off"
                aria-label="Access key"
              />
              <button
                type="button"
                className={btn('primary', 'sm')}
                onClick={() => void submitAccessKey(true)}
                disabled={keyBusy || !keyInput.trim()}
              >
                {keyBusy ? 'Checking...' : 'Unlock'}
              </button>
              <button
                type="button"
                className={btn('ghost', 'sm')}
                onClick={() => {
                  setKeyPrompt(false);
                  setKeyError('');
                }}
              >
                Cancel
              </button>
            </div>
            {keyError && <div className="text-xs text-bad mt-2">{keyError}</div>}
          </section>
        )}
        {/* Address card */}
        <section className={cn(cardCls, 'px-4 sm:px-5 py-4 mb-3.5')}>
          <div className="flex items-start justify-between gap-3.5 flex-wrap">
            <div className="min-w-0">
              <div className="text-[11px] uppercase tracking-wider text-dim font-bold mb-1">Email address</div>
              <div className="font-mono text-[clamp(17px,2.6vw,23px)] font-medium text-white break-all leading-tight">
                {addrState === 'ready' && session
                  ? session.email
                  : addrState === 'empty'
                    ? 'No address available'
                    : 'Getting an address...'}
              </div>
            </div>
            <div className="grid grid-cols-2 gap-2 w-full sm:w-auto sm:flex sm:items-center sm:flex-wrap">
              <button
                type="button"
                className={cn(btn(), 'w-full sm:w-auto')}
                disabled={addrState !== 'ready'}
                onClick={async () => {
                  if (!session) return;
                  const ok = await copyText(session.email);
                  toast(ok ? 'Address copied' : 'Copy failed', ok ? 'ok' : 'err');
                }}
              >
                <Copy size={14} /> Copy
              </button>
              <button type="button" className={cn(btn('ghost'), 'w-full sm:w-auto')} onClick={copyAccessLink} disabled={addrState !== 'ready'}>
                <Link2 size={14} /> Copy link
              </button>
              {owner && (
                <>
                  <button type="button" className={cn(btn('primary'), 'w-full sm:w-auto')} onClick={() => claimNew(true)} disabled={addrState === 'loading'}>
                    <Shuffle size={14} /> Change address
                  </button>
                  <button type="button" className={cn(btn('danger'), 'w-full sm:w-auto')} onClick={deleteMailbox} disabled={addrState !== 'ready'}>
                    <Trash2 size={14} /> Delete
                  </button>
                </>
              )}
            </div>
          </div>
          <div className="flex justify-between gap-3 flex-wrap mt-3 pt-2.5 border-t border-line text-xs text-dim">
            <span>
              {session
                ? `Active ${fmtLeft(expiryLeft)}`
                : addrState === 'empty'
                  ? 'Pool is empty. Try again later.'
                  : ''}
            </span>
            <span className="flex items-center gap-2">
              {session && !owner && (
                <span className="inline-flex items-center px-2 py-0.5 rounded-full border border-line2 bg-white/5 text-muted text-[11px] font-bold uppercase">
                  shared link
                </span>
              )}
              {session ? `${session.available} addresses left` : ''}
            </span>
          </div>
        </section>

        {/* Inbox card */}
        <section className={cn(cardCls, 'overflow-hidden')}>
          <div className="flex items-center justify-between gap-2 flex-wrap px-4 py-3 border-b border-line">
            <div className="flex items-center gap-2">
              <h2 className="text-base font-bold">Inbox</h2>
              <span className="inline-flex items-center px-2 py-0.5 rounded-full border border-accent/25 bg-accent/15 text-accent2 text-[11px] font-bold">
                {total || messages.length}
              </span>
              {session?.only_meta && (
                <span className="inline-flex items-center px-2 py-0.5 rounded-full border border-warn/30 bg-warn/10 text-warn text-[10.5px] font-bold uppercase">
                  Meta only
                </span>
              )}
            </div>
            <div className="flex items-center gap-2">
              {live ? (
                <span className="inline-flex items-center gap-1.5 text-xs text-ok font-semibold">
                  <span className="inline-block w-1.5 h-1.5 rounded-full bg-ok animate-pulse" /> Live
                </span>
              ) : (
                <span className="text-xs text-dim">refresh {nextRefresh}s</span>
              )}
              <button type="button" className={btn('default', 'sm')} onClick={() => loadMessages()}>
                <RefreshCw size={13} /> Refresh
              </button>
            </div>
          </div>

          <div className="px-3.5 py-2.5 border-b border-line">
            <input
              className={inputCls}
              placeholder={session?.only_meta ? 'Search Meta messages...' : 'Search messages...'}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') loadMessages();
              }}
            />
          </div>

          {messages.length === 0 ? (
            <Empty>
              <Mail size={22} className="mx-auto mb-2 opacity-60" />
              {session?.only_meta ? 'No Meta messages yet.' : 'No messages yet.'}
            </Empty>
          ) : (
            <div className="flex flex-col">
              {messages.map((m) => {
                const who = m.from_name || m.from_addr || '(unknown)';
                const unread = m.unread && !readUids.has(m.uid);
                return (
                  <button
                    key={m.uid}
                    type="button"
                    onClick={() => openMessage(m.uid)}
                    className="flex items-center gap-3 w-full text-left px-4 py-3 border-0 border-b border-white/5 last:border-b-0 bg-transparent text-ink hover:bg-white/[0.03] cursor-pointer"
                  >
                    <span className="flex-none w-9 h-9 rounded-full flex items-center justify-center bg-accent/15 border border-accent/25 text-accent2 font-bold text-sm">
                      {who.trim().charAt(0).toUpperCase() || '?'}
                    </span>
                    <span className="flex-1 min-w-0">
                      <span className="flex items-center gap-1.5 font-semibold text-[13px]">
                        {unread && <span className="inline-block w-[7px] h-[7px] rounded-full bg-accent" />}
                        <span className="truncate">{who}</span>
                      </span>
                      <span className="block text-muted text-[12.5px] truncate">{m.subject || '(no subject)'}</span>
                    </span>
                    <span className="flex-none text-[11.5px] text-dim whitespace-nowrap">{fmtDate(m.date, 'short')}</span>
                  </button>
                );
              })}
            </div>
          )}

          {more && (
            <div className="px-4 py-2.5 text-center text-xs text-dim border-t border-white/5">
              Showing latest {messages.length} of {total} messages
            </div>
          )}
        </section>
          </>
        )}

        <section className="grid grid-cols-2 sm:grid-cols-4 gap-2.5 mt-3.5">
          {(
            [
              ['Available now', stats ? stats.pool.available : null],
              ['Mailboxes', stats ? stats.pool.total : null],
              ['Claims served', stats ? stats.claimed : null],
              ['Checks run', stats ? stats.checks.total : null],
            ] as Array<[string, number | null]>
          ).map(([label, value]) => (
            <div key={label} className={cn(cardCls, 'px-3.5 py-3')}>
              <div className="text-[10.5px] uppercase tracking-wider text-dim font-bold">{label}</div>
              <div className="text-[19px] font-extrabold tabular-nums mt-0.5">
                {value === null ? '-' : value.toLocaleString('en-GB')}
              </div>
            </div>
          ))}
        </section>

        <section className="mt-6">
          <h2 className="text-[15px] font-bold mb-2.5">How it works</h2>
          <ol className="grid sm:grid-cols-3 gap-2.5 list-none p-0 m-0">
            {[
              ['1', 'Pick an address', 'Enter the access key when required, then a mailbox is claimed automatically.'],
              ['2', 'Sign up anywhere', 'Use the address on any site that sends a verification mail.'],
              ['3', 'Read it or use the API', 'Open the message here, or pull the OTP and link with one request.'],
            ].map(([n, title, text]) => (
              <li key={n} className={cn(cardCls, 'px-3.5 py-3')}>
                <div className="text-[11px] font-bold text-accent2">0{n}</div>
                <div className="text-[13.5px] font-semibold mt-0.5">{title}</div>
                <p className="text-xs text-dim m-0 mt-1">{text}</p>
              </li>
            ))}
          </ol>
        </section>

        <p className="text-dim text-xs mt-5">
          Need API access? <a href="/docs" className="text-accent2 hover:underline">Read the docs</a>
          <span className="mx-1.5">·</span>
          <a href="/status" className="text-accent2 hover:underline">Service status</a>
        </p>
      </main>

      {msgLoading && !activeMsg && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
          <Inbox size={20} className="animate-pulse text-accent2" />
        </div>
      )}
      <EmailReader msg={activeMsg} onClose={() => setActiveMsg(null)} />
    </div>
  );
}
