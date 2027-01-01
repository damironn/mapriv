import { useCallback, useEffect, useRef, useState } from 'react';
import { Inbox, Play, Square, Copy } from 'lucide-react';
import { useToast, Stat, Empty } from '../../components/ui';
import { api } from '../../lib/api';
import type { CheckerStatus } from '../../lib/types';
import { btn, cardCls, inputCls, tableWrapCls, thCls, tdCls } from '../../lib/ui';
import { cn, copyText } from '../../lib/utils';

const SAVE_PREFS_KEY = 'mapriv_checker_save_prefs';
type SavePrefs = { withKeyword: boolean; noKeyword: boolean };

function loadSavePrefs(): SavePrefs {
  try {
    const raw = localStorage.getItem(SAVE_PREFS_KEY);
    if (raw) {
      const p = JSON.parse(raw) as Partial<SavePrefs>;
      return { withKeyword: p.withKeyword === true, noKeyword: p.noKeyword !== false };
    }
  } catch {
    // ignore corrupt storage
  }
  return { withKeyword: false, noKeyword: true };
}

export default function CheckerTab({ onOpenInbox }: { onOpenInbox: (email: string, pass: string) => void }) {
  const { toast } = useToast();
  const [status, setStatus] = useState<CheckerStatus | null>(null);
  const [combo, setCombo] = useState('');
  const [keywords, setKeywords] = useState('');
  const [savePrefs, setSavePrefs] = useState<SavePrefs>(loadSavePrefs);
  const saveWithKeyword = keywords.trim() ? savePrefs.withKeyword : false;
  const saveNoKeyword = savePrefs.noKeyword;
  const [msg, setMsg] = useState('');
  const [busy, setBusy] = useState(false);
  const polling = useRef(false);

  const refresh = useCallback(async () => {
    if (polling.current) return;
    polling.current = true;
    try {
      const s = await api<CheckerStatus>('/get_status');
      setStatus(s);
      if (s.running) {
        setMsg(`Running... ${s.total_checked || 0}/${s.total || 0}`);
      } else if (s.total && (s.total_checked || 0) >= s.total) {
        setMsg(`Done: ${s.total_checked}/${s.total} checked`);
      }
    } catch (err) {
      setMsg(err instanceof Error ? err.message : 'Failed to read status');
    } finally {
      polling.current = false;
    }
  }, []);

  useEffect(() => {
    void refresh();
    const t = window.setInterval(() => void refresh(), 1000);
    return () => window.clearInterval(t);
  }, [refresh]);

  const start = async () => {
    if (!combo.trim()) {
      toast('Enter combos first (email:password per line)', 'err');
      return;
    }
    setBusy(true);
    setMsg('Starting...');
    try {
      const d = await api<{ job_id: number; total: number }>('/start_check', {
        method: 'POST',
        body: { combo, keywords, save_with_keyword: saveWithKeyword, save_no_keyword: saveNoKeyword },
      });
      setMsg(`Job #${d.job_id} started with ${d.total} combos`);
      void refresh();
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to start';
      setMsg(m);
      toast(m, 'err');
    } finally {
      setBusy(false);
    }
  };

  const updateSavePrefs = (patch: Partial<SavePrefs>) => {
    const next = { ...savePrefs, ...patch };
    setSavePrefs(next);
    try {
      localStorage.setItem(SAVE_PREFS_KEY, JSON.stringify(next));
    } catch {
      // ignore storage errors
    }
  };

  const stop = async () => {
    try {
      await api('/stop_check', { method: 'POST', body: {} });
      toast('Job stopped', 'ok');
      void refresh();
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to stop', 'err');
    }
  };

  const copyValid = async () => {
    try {
      const d = await api<{ text: string }>('/get_valid_text');
      const ok = await copyText(d.text || '');
      toast(d.text ? (ok ? 'Valid results copied' : 'Copy failed') : 'No valid results yet', d.text && ok ? 'ok' : 'err');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Gagal', 'err');
    }
  };

  const togglePublish = async (id: number, value: boolean) => {
    try {
      await api(`/admin/accounts/${id}`, { method: 'PATCH', body: { is_public: value } });
      setStatus((prev) =>
        prev
          ? { ...prev, valid_emails: prev.valid_emails.map((r) => (r.id === id ? { ...r, is_public: value } : r)) }
          : prev,
      );
      toast(value ? 'Mailbox published to free mail' : 'Mailbox removed from free mail', 'ok');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Gagal', 'err');
    }
  };

  const s = status;
  const total = s?.total || 0;
  const pct = total ? Math.min(100, Math.round(((s?.total_checked || 0) / total) * 100)) : 0;
  const rows = s?.valid_emails || [];

  return (
    <div>
      <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 gap-2.5 mb-4">
        <Stat label="Checked" value={s?.total_checked || 0} />
        <Stat label="Valid" value={s?.valid_count || 0} tone="ok" />
        <Stat label="Invalid" value={s?.invalid_count || 0} tone="bad" />
        <Stat label="Keyword" value={s?.valid_with_keyword || 0} tone="warn" />
        <Stat label="Without keyword" value={s?.valid_no_keyword || 0} />
      </div>

      <div className={cn(cardCls, 'p-4 flex flex-col gap-3')}>
        <label className="flex flex-col gap-1.5 text-xs font-semibold text-muted">
          Combo (one per line: email:password)
          <textarea
            className={cn(inputCls, 'font-mono !text-[12.5px] min-h-[130px] resize-y')}
            rows={7}
            placeholder="nama@domain.com:password"
            value={combo}
            onChange={(e) => setCombo(e.target.value)}
          />
        </label>
        <div className="flex items-center gap-2.5 flex-wrap">
          <input
            className={cn(inputCls, 'max-w-[320px]')}
            placeholder="Keywords, comma separated (optional)"
            value={keywords}
            onChange={(e) => setKeywords(e.target.value)}
          />
          <button type="button" className={btn('primary')} onClick={start} disabled={busy || !!s?.running}>
            <Play size={14} /> Start check
          </button>
          <button type="button" className={btn('danger')} onClick={stop} disabled={!s?.running}>
            <Square size={13} /> Stop
          </button>
          <span className="flex-1 min-w-[120px] text-xs text-dim">{msg}</span>
        </div>
        <div className="flex items-center gap-x-4 gap-y-2 flex-wrap text-[12.5px] text-muted">
          <span className="font-semibold text-ink">Save valid results:</span>
          <label className={cn('inline-flex items-center gap-2', !keywords.trim() && 'opacity-50')}>
            <input
              type="checkbox"
              checked={saveWithKeyword}
              disabled={!keywords.trim()}
              onChange={(e) => updateSavePrefs({ withKeyword: e.target.checked })}
            />
            With keyword
          </label>
          <label className="inline-flex items-center gap-2">
            <input
              type="checkbox"
              checked={saveNoKeyword}
              onChange={(e) => updateSavePrefs({ noKeyword: e.target.checked })}
            />
            Without keyword
          </label>
          <span className="text-[11.5px] text-dim">
            Unchecked types and inbox 0 results still appear in Valid results but are not saved or published.
          </span>
        </div>
        <div className="h-1.5 rounded-full bg-panel2 overflow-hidden">
          <div
            className="h-full rounded-full bg-gradient-to-r from-accent to-violet transition-[width] duration-300"
            style={{ width: `${pct}%` }}
          />
        </div>
      </div>

      <div className="flex items-center justify-between gap-3 mt-5 mb-2">
        <h3 className="text-[15px] font-bold">Valid results</h3>
        <div className="flex items-center gap-2">
          <button type="button" className={btn('default', 'sm')} onClick={copyValid}>
            <Copy size={13} /> Copy valid
          </button>
          <button type="button" className={btn('ghost', 'sm')} onClick={() => void refresh()}>
            Refresh
          </button>
        </div>
      </div>

      <div className="md:hidden flex flex-col gap-2">
        {rows.length === 0 ? (
          <Empty>No valid results yet.</Empty>
        ) : (
          rows.map((r) => (
            <div key={r.id || r.email} className="rounded-xl border border-line bg-panel p-3">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="font-mono text-[12.5px] break-all">{r.email}</div>
                  <div className="font-mono text-[11.5px] text-dim break-all mt-0.5">{r.password}</div>
                </div>
                <label className="flex items-center gap-1 text-[11px] text-dim shrink-0">
                  public
                  <input
                    type="checkbox"
                    checked={r.is_public}
                    disabled={!r.id}
                    onChange={(e) => togglePublish(r.id, e.target.checked)}
                  />
                </label>
              </div>
              <div className="mt-1.5 text-[11.5px] text-dim break-all">
                {r.server} · inbox {r.message_count}
                {r.keyword_found ? ` · keyword ${r.total_keyword}` : ''}
                {r.saved === false ? ' · not saved' : ''}
              </div>
              <button
                type="button"
                className={cn(btn('default', 'sm'), 'w-full mt-2.5')}
                onClick={() => onOpenInbox(r.email, r.password)}
              >
                <Inbox size={13} /> Inbox
              </button>
            </div>
          ))
        )}
      </div>

      <div className={cn('hidden md:block', tableWrapCls)}>
        <table className="w-full border-collapse text-[12.5px]">
          <thead>
            <tr>
              <th className={thCls}>Email</th>
              <th className={thCls}>Password</th>
              <th className={thCls}>Inbox</th>
              <th className={thCls}>Keyword</th>
              <th className={thCls}>Server</th>
              <th className={thCls}>Public</th>
              <th className={thCls} />
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 ? (
              <tr>
                <td colSpan={7}>
                  <Empty>No valid results yet.</Empty>
                </td>
              </tr>
            ) : (
              rows.map((r) => (
                <tr key={r.id || r.email}>
                  <td className={cn(tdCls, 'font-mono')}>{r.email}</td>
                  <td className={cn(tdCls, 'font-mono')}>{r.password}</td>
                  <td className={tdCls}>{r.message_count}</td>
                  <td className={tdCls}>
                    {r.keyword_found ? (
                      <span className="inline-flex px-2 py-0.5 rounded-full border border-warn/30 bg-warn/10 text-warn text-[11px] font-bold">
                        {r.total_keyword}
                      </span>
                    ) : (
                      <span className="text-dim">0</span>
                    )}
                  </td>
                  <td className={cn(tdCls, 'font-mono max-w-[220px] truncate')}>{r.server}</td>
                  <td className={tdCls}>
                    {r.saved === false ? (
                      <span className="text-[11px] text-dim">not saved</span>
                    ) : (
                      <input
                        type="checkbox"
                        checked={r.is_public}
                        disabled={!r.id}
                        onChange={(e) => togglePublish(r.id, e.target.checked)}
                      />
                    )}
                  </td>
                  <td className={tdCls}>
                    <button type="button" className={btn('default', 'sm')} onClick={() => onOpenInbox(r.email, r.password)}>
                      <Inbox size={13} /> Inbox
                    </button>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
