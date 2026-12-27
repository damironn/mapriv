import { useCallback, useEffect, useMemo, useState } from 'react';
import { Inbox, Trash2, Copy, Send, RefreshCw } from 'lucide-react';
import { Empty, useToast } from '../../components/ui';
import { api, qs } from '../../lib/api';
import type { Account } from '../../lib/types';
import { btn, inputCls, tableWrapCls, thCls, tdCls } from '../../lib/ui';
import { cn, copyText, fmtDate } from '../../lib/utils';

const PER_PAGE = 25;

export default function AccountsTab({ onOpenInbox }: { onOpenInbox: (email: string, pass: string) => void }) {
  const { toast } = useToast();
  const [draft, setDraft] = useState({ status: '', public: '', q: '' });
  const [filters, setFilters] = useState({ status: '', public: '', q: '' });
  const [page, setPage] = useState(1);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);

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
      const d = await api<{ updated: number; deduped?: number }>('/admin/accounts' + filterParams, {
        method: 'PATCH',
        body: { is_public: true },
      });
      toast(
        d.deduped
          ? `${d.updated} accounts published, ${d.deduped} duplicates removed`
          : `${d.updated} accounts published to free mail`,
        'ok',
      );
      void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Publish failed', 'err');
    }
  };

  const deleteAll = async () => {
    const filtered = filterParams !== '';
    const msg = filtered
      ? 'Delete every account matching the current filter? This cannot be undone.'
      : 'Delete ALL accounts in the database? This cannot be undone.';
    if (!window.confirm(msg)) return;
    try {
      const d = await api<{ deleted: number }>('/admin/accounts' + filterParams, { method: 'DELETE' });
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
        <button type="button" className={btn('green', 'sm')} onClick={publishAll} title="Publish all accounts matching the filter">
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

      <div className={cn(tableWrapCls, loading && 'opacity-70')}>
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
    </div>
  );
}
