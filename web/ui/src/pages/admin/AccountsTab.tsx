import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Inbox, Trash2, Copy, Send, RefreshCw, Link2 } from 'lucide-react';
import { Empty, Modal, ModalClose, useToast } from '../../components/ui';
import { CopyButton } from '../../components/Code';
import { api, qs } from '../../lib/api';
import type { AccessLink, Account } from '../../lib/types';
import { btn, fieldCls, inputCls, tableWrapCls, thCls, tdCls } from '../../lib/ui';
import { cn, copyText, fmtDate } from '../../lib/utils';
import { LINK_PRESETS, fmtRemaining, fmtSpan, linkMinutes, splitRemaining, type LinkUnit } from '../../lib/links';

const PER_PAGE = 25;

export default function AccountsTab({ onOpenInbox }: { onOpenInbox: (email: string, pass: string) => void }) {
  const { toast } = useToast();
  const [draft, setDraft] = useState({ status: '', public: '', q: '' });
  const [filters, setFilters] = useState({ status: '', public: '', q: '' });
  const [page, setPage] = useState(1);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [linkFor, setLinkFor] = useState<Account | null>(null);
  const [linkValue, setLinkValue] = useState('10');
  const [linkUnit, setLinkUnit] = useState<LinkUnit>('min');
  const [linkOnlyMeta, setLinkOnlyMeta] = useState(false);
  const [linkBusy, setLinkBusy] = useState(false);
  const [linkActive, setLinkActive] = useState<AccessLink | null>(null);
  const [linkChecking, setLinkChecking] = useState(false);
  const linkReq = useRef(0);
  const [linkOut, setLinkOut] = useState<{ url: string; expires_at: string; expires_in: number; only_meta?: boolean } | null>(null);

  const load = useCallback(
    async (p: number, f: typeof filters) => {
      setLoading(true);
      try {
        const d = await api<{ accounts: Account[]; total: number }>(
          '/admin/accounts' + qs({ page: p, per_page: PER_PAGE, status: f.status, public: f.public, q: f.q.trim() }),
        );
        setAccounts(d.accounts || []);
        setTotal(d.total || 0);
      } catch (err) {
        toast(err instanceof Error ? err.message : 'Failed to load accounts', 'err');
      } finally {
        setLoading(false);
      }
    },
    [toast],
  );

  useEffect(() => {
    void load(page, filters);
  }, [page, filters, load]);

  const pages = Math.max(1, Math.ceil(total / PER_PAGE));
  const filterParams = useMemo(
    () => qs({ status: filters.status, public: filters.public, q: filters.q.trim() }),
    [filters],
  );

  const apply = () => {
    setPage(1);
    setFilters({ ...draft });
  };

  const togglePublic = async (a: Account, value: boolean) => {
    try {
      await api(`/admin/accounts/${a.id}`, { method: 'PATCH', body: { is_public: value } });
      setAccounts((prev) => prev.map((x) => (x.id === a.id ? { ...x, is_public: value } : x)));
      toast(value ? 'Mailbox published' : 'Mailbox removed', 'ok');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Gagal', 'err');
    }
  };

  const deleteOne = async (a: Account) => {
    if (!window.confirm(`Delete account ${a.email}?`)) return;
    try {
      await api(`/admin/accounts/${a.id}`, { method: 'DELETE' });
      toast('Account deleted: ' + a.email, 'ok');
      if (accounts.length === 1 && page > 1) setPage(page - 1);
      else void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to delete', 'err');
    }
  };

  const copyAll = async () => {
    try {
      const d = await api<{ text: string; count: number }>('/admin/accounts/export' + filterParams);
      if (!d.count) {
        toast('No accounts to copy', 'err');
        return;
      }
      const ok = await copyText(d.text || '');
      toast(ok ? `${d.count} accounts copied (email|password|host:port)` : 'Copy failed', ok ? 'ok' : 'err');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Export failed', 'err');
    }
  };

  const openLinkModal = (a: Account) => {
    const seq = ++linkReq.current;
    setLinkFor(a);
    setLinkValue('10');
    setLinkUnit('min');
    setLinkOnlyMeta(false);
    setLinkOut(null);
    setLinkActive(null);
    setLinkChecking(true);
    void (async () => {
      try {
        const d = await api<{ links: AccessLink[] }>('/admin/links');
        if (seq !== linkReq.current) return;
        const existing = (d.links || []).find((l) => l.account_id === a.id) || null;
        setLinkActive(existing);
        if (existing) {
          setLinkOnlyMeta(existing.only_meta);
          const split = splitRemaining(existing.expires_in / 60);
          setLinkValue(split.value);
          setLinkUnit(split.unit);
        }
      } catch (err) {
        if (seq === linkReq.current) {
          toast(err instanceof Error ? err.message : 'Could not load access links', 'err');
        }
      } finally {
        if (seq === linkReq.current) setLinkChecking(false);
      }
    })();
  };

  const closeLinkModal = () => {
    linkReq.current++;
    setLinkFor(null);
  };

  const createLink = async () => {
    if (!linkFor) return;
    setLinkBusy(true);
    try {
      const d = await api<{ url: string; expires_at: string; expires_in: number; only_meta?: boolean }>(
        `/admin/accounts/${linkFor.id}/link`,
        { method: 'POST', body: { minutes: linkMinutes(linkValue, linkUnit), only_meta: linkOnlyMeta } },
      );
      setLinkOut(d);
      toast('Access link created', 'ok');
      const links = await api<{ links: AccessLink[] }>('/admin/links');
      setLinkActive((links.links || []).find((l) => l.account_id === linkFor.id) || null);
      void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Could not create link', 'err');
    } finally {
      setLinkBusy(false);
    }
  };

  const updateLink = async () => {
    if (!linkActive) return;
    setLinkBusy(true);
    try {
      const d = await api<{ url: string; expires_at: string; expires_in: number; only_meta?: boolean }>(
        `/admin/links/${encodeURIComponent(linkActive.token)}`,
        { method: 'PATCH', body: { minutes: linkMinutes(linkValue, linkUnit), only_meta: linkOnlyMeta } },
      );
      setLinkOut(d);
      setLinkActive((prev) =>
        prev ? { ...prev, url: d.url, expires_at: d.expires_at, expires_in: d.expires_in, only_meta: !!d.only_meta } : prev,
      );
      toast('Access link updated', 'ok');
      void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Could not update link', 'err');
    } finally {
      setLinkBusy(false);
    }
  };

  const regenerateLink = async () => {
    if (!linkFor || !linkActive) return;
    if (!window.confirm(`Generate a new link for ${linkFor.email}? The current URL stops working.`)) return;
    setLinkBusy(true);
    try {
      await api(`/admin/links/${encodeURIComponent(linkActive.token)}`, { method: 'DELETE' });
      setLinkActive(null);
      const d = await api<{ url: string; expires_at: string; expires_in: number; only_meta?: boolean }>(
        `/admin/accounts/${linkFor.id}/link`,
        { method: 'POST', body: { minutes: linkMinutes(linkValue, linkUnit), only_meta: linkOnlyMeta } },
      );
      setLinkOut(d);
      const links = await api<{ links: AccessLink[] }>('/admin/links');
      setLinkActive((links.links || []).find((l) => l.account_id === linkFor.id) || null);
      toast('New access link generated', 'ok');
      void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Could not generate a new link', 'err');
    } finally {
      setLinkBusy(false);
    }
  };

  const dedupe = async () => {
    try {
      const d = await api<{ deleted: number }>('/admin/accounts/dedupe', { method: 'POST', body: {} });
      toast(d.deleted > 0 ? `${d.deleted} duplicate accounts removed` : 'No duplicates found', d.deleted > 0 ? 'ok' : '');
      if (d.deleted > 0) void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Dedupe failed', 'err');
    }
  };

  const publishAll = async () => {
    try {
      const d = await api<{ updated: number; deduped?: number; skipped?: number }>('/admin/accounts' + filterParams, {
        method: 'PATCH',
        body: { is_public: true },
      });
      const parts: string[] = [];
      parts.push(d.updated > 0 ? `${d.updated} unused accounts published to free mail` : 'No eligible unused accounts to publish');
      if (d.deduped) parts.push(`${d.deduped} duplicates removed`);
      if (d.skipped) parts.push(`${d.skipped} used/in-use skipped`);
      toast(parts.join(', '), d.updated > 0 || d.deduped ? 'ok' : '');
      void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Publish failed', 'err');
    }
  };

  const deleteAll = async () => {
    const filtered = filterParams !== '';
    let guard = 'confirm=yes';
    if (filtered) {
      if (!window.confirm('Delete every account matching the current filter? This cannot be undone.')) return;
    } else {
      const typed = window.prompt(`This deletes ALL ${total} accounts in the database. Type DELETE to continue.`);
      if (typed !== 'DELETE') {
        if (typed !== null) toast('Delete all cancelled: type DELETE to confirm', 'err');
        return;
      }
      guard = 'confirm=DELETE';
    }
    try {
      const sep = filterParams ? '&' : '?';
      const d = await api<{ deleted: number }>(`/admin/accounts${filterParams}${sep}${guard}`, { method: 'DELETE' });
      toast(`${d.deleted} accounts deleted`, 'ok');
      setPage(1);
      if (page === 1) void load(1, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Gagal menghapus', 'err');
    }
  };

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2.5 my-3">
        <select
          className={cn(inputCls, 'max-w-[150px]')}
          value={draft.status}
          onChange={(e) => setDraft({ ...draft, status: e.target.value })}
        >
          <option value="">All statuses</option>
          <option value="valid">valid</option>
          <option value="invalid">invalid</option>
          <option value="error">error</option>
        </select>
        <select
          className={cn(inputCls, 'max-w-[170px]')}
          value={draft.public}
          onChange={(e) => setDraft({ ...draft, public: e.target.value })}
        >
          <option value="">All</option>
          <option value="1">Public</option>
          <option value="0">Not public</option>
        </select>
        <input
          className={cn(inputCls, 'max-w-[260px]')}
          placeholder="Search email or server"
          value={draft.q}
          onChange={(e) => setDraft({ ...draft, q: e.target.value })}
          onKeyDown={(e) => {
            if (e.key === 'Enter') apply();
          }}
        />
        <button type="button" className={btn('default', 'sm')} onClick={apply}>
          <RefreshCw size={13} /> Apply
        </button>
        <button type="button" className={btn('primary', 'sm')} onClick={copyAll} title="Copy all accounts: email|password|host:port">
          <Copy size={13} /> Copy all
        </button>
        <button
          type="button"
          className={btn('green', 'sm')}
          onClick={publishAll}
          title="Publish only valid, never-used accounts matching the filter. Used, leased/in-use, retired, and invalid accounts are skipped."
        >
          <Send size={13} /> Publish all
        </button>
        <button type="button" className={btn('ghost', 'sm')} onClick={dedupe} title="Remove duplicate accounts (same email, ignoring case and spaces)">
          Remove duplicates
        </button>
        <button type="button" className={btn('danger', 'sm')} onClick={deleteAll} title="Delete all accounts matching the filter">
          <Trash2 size={13} /> Delete all
        </button>
        <span className="text-xs text-dim">{total} accounts</span>
      </div>

      {/* Mobile cards */}
      <div className={cn('md:hidden flex flex-col gap-2', loading && 'opacity-70')}>
        {accounts.length === 0 ? (
          <Empty>No accounts stored yet.</Empty>
        ) : (
          accounts.map((a) => (
            <div key={a.id} className="rounded-xl border border-line bg-panel p-3">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="font-mono text-[12.5px] break-all">{a.email}</div>
                  <div className="font-mono text-[11.5px] text-dim break-all mt-0.5">{a.password}</div>
                </div>
                <input
                  type="checkbox"
                  className="mt-1 shrink-0"
                  checked={a.is_public}
                  disabled={a.status !== 'valid'}
                  onChange={(e) => togglePublic(a, e.target.checked)}
                />
              </div>
              <div className="flex flex-wrap items-center gap-1.5 mt-2">
                <span
                  className={cn(
                    'inline-flex px-2 py-0.5 rounded-full border text-[11px] font-bold uppercase',
                    a.status === 'valid' ? 'border-ok/30 bg-ok/10 text-ok' : 'border-bad/30 bg-bad/10 text-bad',
                  )}
                >
                  {a.status}
                </span>
                {a.in_use && (
                  <span className="inline-flex px-2 py-0.5 rounded-full border border-warn/30 bg-warn/10 text-warn text-[11px] font-bold uppercase">
                    in use
                  </span>
                )}
                {a.retired && (
                  <span className="inline-flex px-2 py-0.5 rounded-full border border-line2 bg-white/5 text-muted text-[11px] font-bold uppercase">
                    retired
                  </span>
                )}
              </div>
              <div className="mt-1.5 text-[11.5px] text-dim break-all">
                {a.server} · inbox {a.message_count} · {fmtDate(a.last_checked_at)}
              </div>
              <div className="grid grid-cols-3 gap-1.5 mt-2.5">
                <button type="button" className={cn(btn('ghost', 'sm'), 'w-full')} onClick={() => openLinkModal(a)}>
                  <Link2 size={13} /> Link
                </button>
                <button type="button" className={cn(btn('default', 'sm'), 'w-full')} onClick={() => onOpenInbox(a.email, a.password)}>
                  <Inbox size={13} /> Inbox
                </button>
                <button type="button" className={cn(btn('danger', 'sm'), 'w-full')} onClick={() => deleteOne(a)}>
                  Delete
                </button>
              </div>
            </div>
          ))
        )}
      </div>

      <div className={cn('hidden md:block', tableWrapCls, loading && 'opacity-70')}>
        <table className="w-full border-collapse text-[12.5px]">
          <thead>
            <tr>
              <th className={thCls}>Email</th>
              <th className={thCls}>Password</th>
              <th className={thCls}>Inbox</th>
              <th className={thCls}>Server</th>
              <th className={thCls}>Status</th>
              <th className={thCls}>Last checked</th>
              <th className={thCls}>Public</th>
              <th className={thCls} />
            </tr>
          </thead>
          <tbody>
            {accounts.length === 0 ? (
              <tr>
                <td colSpan={8}>
                  <Empty>No accounts stored yet.</Empty>
                </td>
              </tr>
            ) : (
              accounts.map((a) => (
                <tr key={a.id}>
                  <td className={cn(tdCls, 'font-mono')}>{a.email}</td>
                  <td className={cn(tdCls, 'font-mono')}>{a.password}</td>
                  <td className={tdCls}>{a.message_count}</td>
                  <td className={cn(tdCls, 'font-mono max-w-[200px] truncate')}>{a.server}</td>
                  <td className={tdCls}>
                    {a.status === 'valid' ? (
                      <span className="inline-flex px-2 py-0.5 rounded-full border border-ok/30 bg-ok/10 text-ok text-[11px] font-bold uppercase">
                        valid
                      </span>
                    ) : (
                      <span className="inline-flex px-2 py-0.5 rounded-full border border-bad/30 bg-bad/10 text-bad text-[11px] font-bold uppercase">
                        {a.status}
                      </span>
                    )}
                    {a.in_use && (
                      <span
                        className="ml-1.5 inline-flex px-2 py-0.5 rounded-full border border-warn/30 bg-warn/10 text-warn text-[11px] font-bold uppercase"
                        title={
                          a.lease_expires_at
                            ? `Leased until ${fmtDate(a.lease_expires_at)}`
                            : 'Currently leased by a public session'
                        }
                      >
                        in use
                      </span>
                    )}
                    {a.retired && (
                      <span className="ml-1.5 inline-flex px-2 py-0.5 rounded-full border border-line2 bg-white/5 text-muted text-[11px] font-bold uppercase">
                        retired
                      </span>
                    )}
                  </td>
                  <td className={cn(tdCls, 'text-dim')}>{fmtDate(a.last_checked_at)}</td>
                  <td className={tdCls}>
                    <input
                      type="checkbox"
                      checked={a.is_public}
                      disabled={a.status !== 'valid'}
                      onChange={(e) => togglePublic(a, e.target.checked)}
                    />
                  </td>
                  <td className={cn(tdCls, 'whitespace-nowrap')}>
                    <div className="flex items-center gap-1.5">
                      <button type="button" className={btn('ghost', 'sm')} onClick={() => openLinkModal(a)} title="Create a shareable access link with custom expiry">
                        <Link2 size={13} /> Link
                      </button>
                      <button type="button" className={btn('default', 'sm')} onClick={() => onOpenInbox(a.email, a.password)}>
                        <Inbox size={13} /> Inbox
                      </button>
                      <button type="button" className={btn('danger', 'sm')} onClick={() => deleteOne(a)}>
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      <div className="flex items-center justify-between mt-3 text-[12.5px] text-muted">
        <button type="button" className={btn('default', 'sm')} disabled={page <= 1} onClick={() => setPage(page - 1)}>
          ← Prev
        </button>
        <span>
          Page {page} / {pages}
        </span>
        <button type="button" className={btn('default', 'sm')} disabled={page >= pages} onClick={() => setPage(page + 1)}>
          Next →
        </button>
      </div>

      {linkFor && (
        <Modal onClose={closeLinkModal}>
          <div className="flex items-center justify-between mb-1">
            <h3 className="text-[17px] font-bold">Access link</h3>
            <ModalClose onClose={closeLinkModal} />
          </div>
          <p className="text-xs text-dim mb-3 break-all">{linkFor.email}</p>

          {linkChecking ? (
            <div className="text-xs text-dim py-3">Checking for an active link...</div>
          ) : (
            <>
          {linkActive && (
            <div className="mb-3 rounded-lg border border-line bg-[#0b0e14] p-3">
              <div className="text-[11px] uppercase tracking-wider text-dim font-bold mb-1">Active link</div>
              <div className="font-mono text-[12px] text-accent2 break-all">
                {window.location.origin + linkActive.url}
              </div>
              <div className="flex items-center justify-between gap-2 mt-2.5">
                <span className="text-[11.5px] text-dim">
                  Expires {fmtDate(linkActive.expires_at)} ({fmtRemaining(linkActive.expires_at)})
                  {linkActive.only_meta ? ' · Meta only' : ''}
                </span>
                <CopyButton text={window.location.origin + linkActive.url} />
              </div>
            </div>
          )}

          <div className="flex flex-wrap gap-1.5 mb-3">
            {LINK_PRESETS.map(([label, amount, unit]) => (
              <button
                key={label}
                type="button"
                onClick={() => {
                  setLinkValue(String(amount));
                  setLinkUnit(unit);
                }}
                className={cn(
                  'px-2.5 py-1 rounded-full border text-[11.5px] font-semibold cursor-pointer transition-colors',
                  Number(linkValue) === amount && linkUnit === unit
                    ? 'border-accent/60 bg-accent/15 text-accent2'
                    : 'border-line2 bg-white/[0.03] text-muted hover:text-ink',
                )}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="flex items-end gap-2">
            <label className={cn(fieldCls, 'flex-1 min-w-0')}>
              Expires in
              <div className="flex items-center gap-1.5 w-full">
                <div className="w-[100px] shrink-0">
                  <input
                    className={inputCls}
                    type="number"
                    min={1}
                    max={43200}
                    value={linkValue}
                    onChange={(e) => setLinkValue(e.target.value)}
                  />
                </div>
                <div className="flex-1 min-w-0">
                  <select
                    className={inputCls}
                    value={linkUnit}
                    onChange={(e) => setLinkUnit(e.target.value as LinkUnit)}
                  >
                    <option value="min">minutes</option>
                    <option value="hour">hours</option>
                    <option value="day">days</option>
                  </select>
                </div>
              </div>
            </label>
            <div className="flex items-center gap-1.5">
              {linkActive ? (
                <>
                  <button type="button" className={btn('primary')} onClick={updateLink} disabled={linkBusy}>
                    {linkBusy ? 'Updating...' : 'Update link'}
                  </button>
                  <button type="button" className={btn('default')} onClick={regenerateLink} disabled={linkBusy}>
                    New link
                  </button>
                </>
              ) : (
                <button type="button" className={btn('primary')} onClick={createLink} disabled={linkBusy}>
                  {linkBusy ? 'Creating...' : 'Generate link'}
                </button>
              )}
            </div>
          </div>

          <label className="flex items-start gap-2 mt-3 text-[12px] text-muted cursor-pointer select-none">
            <input
              type="checkbox"
              className="mt-0.5 shrink-0"
              checked={linkOnlyMeta}
              onChange={(e) => setLinkOnlyMeta(e.target.checked)}
            />
            <span>
              <span className="block text-ink font-semibold">Only Meta messages</span>
              <span className="block text-[11px] text-dim">
                Hide other senders. Matches meta.com, facebook.com, facebookmail.com, fb.com, instagram.com and
                whatsapp.com including subdomains.
              </span>
            </span>
          </label>

          {linkOut && (
            <div className="mt-3 rounded-lg border border-line bg-[#0b0e14] p-3">
              <div className="text-[11px] uppercase tracking-wider text-dim font-bold mb-1">Shareable URL</div>
              <div className="font-mono text-[12px] text-accent2 break-all">{window.location.origin + linkOut.url}</div>
              <div className="flex items-center justify-between gap-2 mt-2.5">
                <span className="text-[11.5px] text-dim">
                  Expires {fmtDate(linkOut.expires_at)} ({fmtSpan(Math.max(1, Math.round(linkOut.expires_in / 60)))})
                  {linkOut.only_meta ? ' · Meta only' : ''}
                </span>
                <CopyButton text={window.location.origin + linkOut.url} />
              </div>
            </div>
          )}
            </>
          )}
        </Modal>
      )}
    </div>
  );
}
