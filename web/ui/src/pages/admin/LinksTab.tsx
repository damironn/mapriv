import { useCallback, useEffect, useState } from 'react';
import { Link2, Pencil, RefreshCw, Trash2 } from 'lucide-react';
import { Empty, Modal, ModalClose, useToast } from '../../components/ui';
import { CopyButton } from '../../components/Code';
import { api, qs } from '../../lib/api';
import type { AccessLink, Account } from '../../lib/types';
import { btn, fieldCls, inputCls, tableWrapCls, tdCls, thCls } from '../../lib/ui';
import { cn, fmtDate } from '../../lib/utils';
import { LINK_PRESETS, fmtRemaining, linkMinutes, splitRemaining, type LinkUnit } from '../../lib/links';

const ACCOUNT_LIMIT = 50;

interface CreatedLink {
  url: string;
  token: string;
  email: string;
  created_at?: string;
  expires_at: string;
  expires_in: number;
  only_meta: boolean;
}

export default function LinksTab() {
  const { toast } = useToast();
  const [links, setLinks] = useState<AccessLink[]>([]);
  const [loading, setLoading] = useState(false);
  const [open, setOpen] = useState(false);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [accountsLoading, setAccountsLoading] = useState(false);
  const [accountQuery, setAccountQuery] = useState('');
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [linkValue, setLinkValue] = useState('10');
  const [linkUnit, setLinkUnit] = useState<LinkUnit>('min');
  const [linkOnlyMeta, setLinkOnlyMeta] = useState(false);
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<AccessLink | null>(null);
  const [created, setCreated] = useState<CreatedLink | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const d = await api<{ links: AccessLink[]; total: number }>('/admin/links');
      setLinks(d.links || []);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to load access links', 'err');
    } finally {
      setLoading(false);
    }
  }, [toast]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadAccounts = useCallback(
    async (q: string) => {
      setAccountsLoading(true);
      try {
        const d = await api<{ accounts: Account[] }>(
          '/admin/accounts' + qs({ status: 'valid', q: q.trim(), page: 1, per_page: ACCOUNT_LIMIT }),
        );
        setAccounts((d.accounts || []).filter((a) => a.status === 'valid' && !a.in_use && !a.retired));
      } catch (err) {
        toast(err instanceof Error ? err.message : 'Failed to load accounts', 'err');
      } finally {
        setAccountsLoading(false);
      }
    },
    [toast],
  );

  useEffect(() => {
    if (!open) return;
    const timer = window.setTimeout(() => {
      void loadAccounts(accountQuery);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [open, accountQuery, loadAccounts]);

  const openModal = () => {
    setEditing(null);
    setOpen(true);
    setAccountQuery('');
    setSelectedId(null);
    setLinkValue('10');
    setLinkUnit('min');
    setLinkOnlyMeta(false);
    setCreated(null);
  };

  const openEdit = (l: AccessLink) => {
    setEditing(l);
    setOpen(true);
    setAccountQuery('');
    setSelectedId(null);
    setLinkOnlyMeta(l.only_meta);
    const split = splitRemaining(l.expires_in / 60);
    setLinkValue(split.value);
    setLinkUnit(split.unit);
    setCreated(null);
  };

  const closeModal = () => {
    setOpen(false);
    setEditing(null);
  };

  const updateLink = async () => {
    if (!editing) return;
    setBusy(true);
    try {
      const mins = linkMinutes(linkValue, linkUnit);
      const d = await api<CreatedLink>(`/admin/links/${encodeURIComponent(editing.token)}`, {
        method: 'PATCH',
        body: { minutes: mins, only_meta: linkOnlyMeta },
      });
      const updated: AccessLink = {
        ...editing,
        url: d.url,
        expires_at: d.expires_at,
        expires_in: d.expires_in,
        only_meta: d.only_meta,
      };
      setEditing(updated);
      setLinks((prev) => prev.map((x) => (x.token === editing.token ? updated : x)));
      setCreated({ ...d, email: editing.email });
      toast('Access link updated', 'ok');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Could not update link', 'err');
    } finally {
      setBusy(false);
    }
  };

  const createLink = async () => {
    if (!selectedId) {
      toast('Select an account first', 'err');
      return;
    }
    setBusy(true);
    try {
      const mins = linkMinutes(linkValue, linkUnit);
      const d = await api<CreatedLink>('/admin/links', {
        method: 'POST',
        body: { account_id: selectedId, minutes: mins, only_meta: linkOnlyMeta },
      });
      setCreated(d);
      setSelectedId(null);
      setAccounts((prev) => prev.filter((a) => a.id !== selectedId));
      toast('Access link created', 'ok');
      void load();
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Could not create link', 'err');
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (l: AccessLink) => {
    if (!window.confirm(`Revoke access link for ${l.email}? The URL stops working and the mailbox is unlocked.`)) return;
    try {
      await api(`/admin/links/${encodeURIComponent(l.token)}`, { method: 'DELETE' });
      toast('Access link revoked', 'ok');
      void load();
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Could not revoke link', 'err');
    }
  };

  const fullUrl = (l: { url: string }) => window.location.origin + l.url;

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2.5 my-3">
        <button type="button" className={btn('primary', 'sm')} onClick={openModal}>
          <Link2 size={13} /> Generate link
        </button>
        <button type="button" className={btn('default', 'sm')} onClick={() => void load()}>
          <RefreshCw size={13} /> Refresh
        </button>
        <span className="text-xs text-dim">{links.length} active links</span>
      </div>

      <div className={cn('md:hidden flex flex-col gap-2', loading && 'opacity-70')}>
        {links.length === 0 ? (
          <Empty>No active access links. Generate one to share a mailbox URL.</Empty>
        ) : (
          links.map((l) => (
            <div key={l.token} className="rounded-xl border border-line bg-panel p-3">
              <div className="font-mono text-[12px] text-accent2 break-all">{fullUrl(l)}</div>
              <div className="font-mono text-[12px] text-muted break-all mt-1">{l.email}</div>
              <div className="flex flex-wrap items-center gap-1.5 mt-2 text-[11.5px] text-dim">
                <span>Expires {fmtDate(l.expires_at)} ({fmtRemaining(l.expires_at)})</span>
                {l.only_meta && (
                  <span className="inline-flex px-2 py-0.5 rounded-full border border-accent/25 bg-accent/15 text-accent2 text-[11px] font-bold uppercase">
                    meta only
                  </span>
                )}
              </div>
              <div className="text-[11.5px] text-dim mt-1">
                Last used: {l.last_used_at ? fmtDate(l.last_used_at) : 'Never'}
              </div>
              <div className="grid grid-cols-2 gap-1.5 mt-2.5">
                <CopyButton text={fullUrl(l)} className="justify-center" />
                <a href={l.url} target="_blank" rel="noopener" className={cn(btn('default', 'sm'), 'w-full')}>
                  Open
                </a>
                <button type="button" className={cn(btn('default', 'sm'), 'w-full')} onClick={() => openEdit(l)}>
                  <Pencil size={13} /> Update
                </button>
                <button type="button" className={cn(btn('danger', 'sm'), 'w-full')} onClick={() => void revoke(l)}>
                  <Trash2 size={13} /> Revoke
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
              <th className={thCls}>Access URL</th>
              <th className={thCls}>Email</th>
              <th className={thCls}>Expires</th>
              <th className={thCls}>Only Meta</th>
              <th className={thCls}>Last used</th>
              <th className={thCls} />
            </tr>
          </thead>
          <tbody>
            {links.length === 0 ? (
              <tr>
                <td colSpan={6}>
                  <Empty>No active access links. Generate one to share a mailbox URL.</Empty>
                </td>
              </tr>
            ) : (
              links.map((l) => (
                <tr key={l.token}>
                  <td className={cn(tdCls, 'font-mono max-w-[320px] break-all')}>{fullUrl(l)}</td>
                  <td className={cn(tdCls, 'font-mono')}>{l.email}</td>
                  <td className={cn(tdCls, 'whitespace-nowrap')}>
                    <div>{fmtDate(l.expires_at)}</div>
                    <div className="text-[11px] text-dim">{fmtRemaining(l.expires_at)}</div>
                  </td>
                  <td className={tdCls}>
                    {l.only_meta ? (
                      <span className="inline-flex px-2 py-0.5 rounded-full border border-accent/25 bg-accent/15 text-accent2 text-[11px] font-bold uppercase">
                        meta only
                      </span>
                    ) : (
                      <span className="text-dim">-</span>
                    )}
                  </td>
                  <td className={cn(tdCls, 'text-dim whitespace-nowrap')}>
                    {l.last_used_at ? fmtDate(l.last_used_at) : 'Never'}
                  </td>
                  <td className={cn(tdCls, 'whitespace-nowrap')}>
                    <div className="flex items-center gap-1.5">
                      <CopyButton text={fullUrl(l)} />
                      <a href={l.url} target="_blank" rel="noopener" className={btn('default', 'sm')}>
                        Open
                      </a>
                      <button type="button" className={btn('default', 'sm')} onClick={() => openEdit(l)}>
                        <Pencil size={13} /> Update
                      </button>
                      <button type="button" className={btn('danger', 'sm')} onClick={() => void revoke(l)}>
                        <Trash2 size={13} /> Revoke
                      </button>
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {open && (
        <Modal onClose={closeModal}>
          <div className="flex items-center justify-between mb-1">
            <h3 className="text-[17px] font-bold">{editing ? 'Update access link' : 'Generate access link'}</h3>
            <ModalClose onClose={closeModal} />
          </div>
          {editing ? (
            <p className="text-xs text-dim mb-3 break-all">
              <span className="font-mono">{editing.email}</span>
              <br />
              <span className="font-mono text-accent2">{fullUrl(editing)}</span>
              <br />
              The token and URL stay the same when you update expiry or Only Meta.
            </p>
          ) : (
            <p className="text-xs text-dim mb-3">
              Creates a shareable <span className="font-mono">/m/&lt;token&gt;</span> URL for a valid, idle account. The
              link locks that mailbox until it expires or is revoked.
            </p>
          )}

          {!editing && (
            <label className={fieldCls}>
            Account
            <input
              className={inputCls}
              placeholder="Search valid idle accounts by email"
              value={accountQuery}
              onChange={(e) => setAccountQuery(e.target.value)}
              aria-label="Search accounts"
            />
          </label>
          )}
          {!editing && (
          <div className="mt-2 max-h-[180px] overflow-y-auto rounded-lg border border-line bg-[#0b0e14]">
            {accountsLoading ? (
              <div className="text-center text-dim text-xs px-3 py-4">Loading accounts...</div>
            ) : accounts.length === 0 ? (
              <div className="text-center text-dim text-xs px-3 py-4">No valid idle accounts match.</div>
            ) : (
              accounts.map((a) => (
                <label
                  key={a.id}
                  className={cn(
                    'flex items-center gap-2 px-3 py-2 border-b border-white/5 last:border-b-0 text-[12px] cursor-pointer select-none',
                    selectedId === a.id ? 'bg-accent/10 text-ink' : 'text-muted hover:text-ink hover:bg-white/[0.03]',
                  )}
                >
                  <input
                    type="radio"
                    name="link-account"
                    className="shrink-0"
                    checked={selectedId === a.id}
                    onChange={() => setSelectedId(a.id)}
                  />
                  <span className="font-mono break-all">{a.email}</span>
                </label>
              ))
            )}
          </div>
          )}

          <div className="flex flex-wrap gap-1.5 mt-3 mb-3">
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
            {editing ? (
              <button type="button" className={btn('primary')} onClick={updateLink} disabled={busy}>
                {busy ? 'Updating...' : 'Update link'}
              </button>
            ) : (
              <button type="button" className={btn('primary')} onClick={createLink} disabled={busy || !selectedId}>
                {busy ? 'Creating...' : 'Generate link'}
              </button>
            )}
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

          {created && (
            <div className="mt-3 rounded-lg border border-line bg-[#0b0e14] p-3">
              <div className="text-[11px] uppercase tracking-wider text-dim font-bold mb-1">Shareable URL</div>
              <div className="font-mono text-[12px] text-accent2 break-all">{fullUrl(created)}</div>
              <div className="flex items-center justify-between gap-2 mt-2.5">
                <span className="text-[11.5px] text-dim">
                  Expires {fmtDate(created.expires_at)} ({fmtRemaining(created.expires_at)})
                  {created.only_meta ? ' · Meta only' : ''}
                </span>
                <CopyButton text={fullUrl(created)} />
              </div>
            </div>
          )}
        </Modal>
      )}
    </div>
  );
}
