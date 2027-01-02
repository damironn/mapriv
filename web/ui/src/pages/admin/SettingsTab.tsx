import { useCallback, useEffect, useState } from 'react';
import { Copy, Save, Trash2 } from 'lucide-react';
import { Stat, useToast } from '../../components/ui';
import { api } from '../../lib/api';
import type { AppStats, SettingItem } from '../../lib/types';
import { badge, btn, cardCls, fieldCls, inputCls } from '../../lib/ui';
import { cn, fmtDate } from '../../lib/utils';

const LABELS: Record<string, [string, string]> = {
  default_daily_quota: ['Default daily quota', 'Daily checks for new users'],
  max_threads: ['Max threads', 'Parallel IMAP workers (1–100)'],
  mailbox_session_minutes: ['Mailbox session timeout', 'Idle minutes before mailbox sessions expire (5–1440)'],
  allow_self_register: ['Allow self-register', 'Users can sign up themselves'],
  auto_publish: ['Auto publish', 'Valid results go straight to the pool'],
  public_session_minutes: ['Public session TTL', 'Free-mail lease (10 min, 3 days, 7 days, up to 30 days)'],
  public_only_meta: ['Free mail: Only Meta messages', 'Free-mail sessions only show messages from Meta sender domains'],
  public_require_key: ['Free mail: require access key', 'Only visitors with an active access key (see Free mail access keys below) can claim a new free mailbox'],
  public_claim_per_minute: ['Claim rate limit', 'Claims per minute per IP (0 = unlimited)'],
};

// Expiry options for a newly created access key (minutes).
const KEY_TTL_OPTIONS: Array<[string, number]> = [
  ['Never', 0],
  ['1 hour', 60],
  ['1 day', 1440],
  ['7 days', 10080],
  ['30 days', 43200],
  ['90 days', 129600],
];

interface SettingsResponse {
  settings?: SettingItem[];
}

interface AccessKeyItem {
  id: number;
  name: string;
  created_at: string;
  expires_at: string | null;
  last_used_at: string | null;
  expired: boolean;
}

interface KeysResponse {
  keys?: AccessKeyItem[];
  active?: number;
  require_key?: boolean;
}

type TtlUnit = 'min' | 'hour' | 'day';

const TTL_UNIT_MINUTES: Record<TtlUnit, number> = { min: 1, hour: 60, day: 1440 };

const TTL_PRESETS: Array<[string, number, TtlUnit]> = [
  ['10 min', 10, 'min'],
  ['1 hour', 1, 'hour'],
  ['1 day', 1, 'day'],
  ['3 days', 3, 'day'],
  ['7 days', 7, 'day'],
  ['30 days', 30, 'day'],
];

function splitTtl(minutes: number): { value: number; unit: TtlUnit } {
  if (minutes > 0 && minutes % 1440 === 0) return { value: minutes / 1440, unit: 'day' };
  if (minutes > 0 && minutes % 60 === 0) return { value: minutes / 60, unit: 'hour' };
  return { value: minutes, unit: 'min' };
}

export default function SettingsTab() {
  const { toast } = useToast();
  const [stats, setStats] = useState<AppStats | null>(null);
  const [items, setItems] = useState<SettingItem[]>([]);
  const [values, setValues] = useState<Record<string, number | boolean | string>>({});
  const [ttlUnit, setTtlUnit] = useState<TtlUnit>('min');
  const [keys, setKeys] = useState<AccessKeyItem[]>([]);
  const [activeKeys, setActiveKeys] = useState(0);
  const [keyName, setKeyName] = useState('');
  const [customKey, setCustomKey] = useState('');
  const [showCustom, setShowCustom] = useState(false);
  const [keyTtl, setKeyTtl] = useState(10080);
  const [revealedKey, setRevealedKey] = useState('');
  const [keyBusy, setKeyBusy] = useState(false);
  const [revokingId, setRevokingId] = useState<number | null>(null);
  const [showKey, setShowKey] = useState(false);
  const [msg, setMsg] = useState('');

  const reloadKeys = useCallback(async () => {
    const kr = await api<KeysResponse>('/admin/keys');
    setKeys(kr.keys || []);
    setActiveKeys(kr.active ?? 0);
  }, []);

  const load = useCallback(async () => {
    try {
      const [s, st, kr] = await Promise.all([
        api<{ stats: AppStats }>('/admin/stats'),
        api<SettingsResponse>('/admin/settings'),
        api<KeysResponse>('/admin/keys'),
      ]);
      setStats(s.stats);
      setItems(st.settings || []);
      setKeys(kr.keys || []);
      setActiveKeys(kr.active ?? 0);
      const v: Record<string, number | boolean | string> = {};
      for (const it of st.settings || []) {
        v[it.key] = it.value === null || it.value === undefined ? '' : it.value;
      }
      const ttl = Number(v['public_session_minutes']);
      if (Number.isFinite(ttl) && ttl > 0) {
        const split = splitTtl(ttl);
        v['public_session_minutes'] = split.value;
        setTtlUnit(split.unit);
      }
      setValues(v);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to load settings', 'err');
    }
  }, [toast]);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    const body: Record<string, unknown> = {};
    for (const it of items) {
      const v = values[it.key];
      if (it.key === 'public_session_minutes') {
        const n = Number(v);
        if (Number.isFinite(n) && n > 0) body[it.key] = Math.round(n * TTL_UNIT_MINUTES[ttlUnit]);
        continue;
      }
      if (it.type === 'bool') body[it.key] = !!v;
      else if (v !== '' && v !== undefined) body[it.key] = Number(v);
    }
    try {
      await api<SettingsResponse>('/admin/settings', { method: 'PATCH', body });
      await reloadKeys();
      setMsg('Saved.');
      toast('Settings saved', 'ok');
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to save';
      setMsg(m);
      toast(m, 'err');
    }
  };

  // Create adds a key without touching existing ones. The server generates the
  // value unless a custom key is supplied; plaintext is shown once.
  const createKey = async (useCustom: boolean) => {
    const manual = customKey.trim();
    if (useCustom && manual.length < 8) {
      setMsg('Custom key must be at least 8 characters');
      toast('Custom key must be at least 8 characters', 'err');
      return;
    }
    setKeyBusy(true);
    try {
      const body: Record<string, unknown> = { name: keyName.trim(), ttl_minutes: keyTtl };
      if (useCustom) body.key = manual;
      const res = await api<{ key: string; item: AccessKeyItem }>('/admin/keys', { method: 'POST', body });
      setRevealedKey(res.key);
      setShowKey(true);
      setCustomKey('');
      setKeyName('');
      setMsg(
        useCustom
          ? 'Access key added. Copy it now; only its hash is stored and it will not be shown again after reload.'
          : 'New access key generated. Existing keys keep working. Copy it now; only its hash is stored.',
      );
      toast(useCustom ? 'Access key added' : 'Access key generated', 'ok');
      await reloadKeys();
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to create access key';
      setMsg(m);
      toast(m, 'err');
    } finally {
      setKeyBusy(false);
    }
  };

  const revokeKey = async (k: AccessKeyItem) => {
    const label = k.name ? `"${k.name}" (#${k.id})` : `#${k.id}`;
    if (
      !window.confirm(
        `Revoke access key ${label}? Future claims with this key stop working immediately. Existing mailbox sessions and other keys stay valid.`,
      )
    ) {
      return;
    }
    setRevokingId(k.id);
    try {
      await api<{ revoked: boolean }>(`/admin/keys/${k.id}`, { method: 'DELETE' });
      toast('Access key revoked', 'ok');
      setMsg('Access key revoked. Existing mailbox sessions are unaffected.');
      await reloadKeys();
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to revoke access key';
      setMsg(m);
      toast(m, 'err');
    } finally {
      setRevokingId(null);
    }
  };

  const copyKey = async () => {
    const key = revealedKey.trim();
    if (!key) return;
    try {
      await navigator.clipboard.writeText(key);
      toast('Access key copied', 'ok');
    } catch {
      toast('Copy failed', 'err');
    }
  };

  const requireKeyOn = !!values['public_require_key'];

  const statCards: Array<[string, number]> = stats
    ? [
        ['Users total', stats.users.total],
        ['Active users', stats.users.active],
        ['Admins', stats.users.admins],
        ['Total jobs', stats.jobs.total],
        ['Jobs (24h)', stats.jobs.last_24h],
        ['Total valid', stats.checks.valid_total],
        ['Total invalid', stats.checks.invalid_total],
        ['Total checked', stats.checks.checked_total],
      ]
    : [];

  return (
    <div>
      {statCards.length > 0 && (
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5 mb-4">
          {statCards.map(([label, value]) => (
            <Stat key={label} label={label} value={value} />
          ))}
        </div>
      )}

      <div className={cn(cardCls, 'p-4 flex flex-col gap-3')}>
        {items.map((it) => {
          const [label, hint] = LABELS[it.key] || [it.key, ''];
          if (it.key === 'public_session_minutes') {
            return (
              <div key={it.key} className="flex flex-col gap-2">
                <div className="flex flex-wrap gap-1.5">
                  {TTL_PRESETS.map(([plabel, amount, unit]) => (
                    <button
                      key={plabel}
                      type="button"
                      onClick={() => {
                        setValues({ ...values, [it.key]: amount });
                        setTtlUnit(unit);
                      }}
                      className={cn(
                        'px-2.5 py-1 rounded-full border text-[11.5px] font-semibold cursor-pointer transition-colors',
                        Number(values[it.key]) === amount && ttlUnit === unit
                          ? 'border-accent/60 bg-accent/15 text-accent2'
                          : 'border-line2 bg-white/[0.03] text-muted hover:text-ink',
                      )}
                    >
                      {plabel}
                    </button>
                  ))}
                </div>
                <label className={fieldCls}>
                  <span>
                    {label} {hint && <span className="font-normal text-dim">· {hint}</span>}
                  </span>
                  <div className="flex items-center gap-1.5">
                    <input
                      className={cn(inputCls, 'max-w-[120px]')}
                      type="number"
                      min={1}
                      max={ttlUnit === 'day' ? 30 : ttlUnit === 'hour' ? 720 : 43200}
                      value={String(values[it.key] ?? '')}
                      onChange={(e) => setValues({ ...values, [it.key]: e.target.value })}
                    />
                    <select
                      className={cn(inputCls, 'max-w-[130px]')}
                      value={ttlUnit}
                      onChange={(e) => setTtlUnit(e.target.value as TtlUnit)}
                    >
                      <option value="min">minutes</option>
                      <option value="hour">hours</option>
                      <option value="day">days</option>
                    </select>
                  </div>
                </label>
              </div>
            );
          }
          if (it.type === 'bool') {
            return (
              <label key={it.key} className="flex items-start gap-2.5 text-[13px] text-muted">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={!!values[it.key]}
                  onChange={(e) => setValues({ ...values, [it.key]: e.target.checked })}
                />
                <span>
                  <b className="text-ink">{label}</b>
                  <br />
                  <span className="text-xs text-dim">{hint}</span>
                </span>
              </label>
            );
          }
          return (
            <label key={it.key} className={fieldCls}>
              <span>
                {label} {hint && <span className="font-normal text-dim">· {hint}</span>}
              </span>
              <input
                className={cn(inputCls, 'max-w-[220px]')}
                type="number"
                min={it.min}
                max={it.max}
                value={String(values[it.key] ?? '')}
                onChange={(e) => setValues({ ...values, [it.key]: e.target.value })}
              />
            </label>
          );
        })}
        <div className="flex items-center gap-2.5">
          <button type="button" className={btn('primary')} onClick={save}>
            <Save size={14} /> Save settings
          </button>
          <span className="text-xs text-dim">{msg}</span>
        </div>
      </div>

      <div className={cn(cardCls, 'p-4 mt-3 flex flex-col gap-3')}>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <b className="text-[13px] text-ink">Free mail access keys</b>
            <div className="text-xs text-dim">
              Any active key works for new claims while <code>public_require_key</code> is on. Adding or generating a key
              keeps existing keys working; revoking one only blocks future claims with that key. Expired keys are deleted
              automatically (key rows only; sessions and other keys stay). Minimum 8 characters.
            </div>
          </div>
          <span className={badge(activeKeys > 0 ? 'ok' : 'warn')}>{activeKeys} active</span>
        </div>

        {requireKeyOn && activeKeys === 0 && (
          <div className="rounded-lg border border-[#5c4a1f] bg-[#241f0f]/60 px-3 py-2 text-[12px] text-[#ffe1a0]">
            Require-key is on but no active key exists, so new claims will be rejected until you add one.
          </div>
        )}

        <div className="flex flex-wrap items-end gap-2">
          <label className={cn(fieldCls, 'flex-1 min-w-[180px] max-w-[260px]')}>
            Label
            <input
              className={inputCls}
              value={keyName}
              maxLength={80}
              placeholder="optional, e.g. bot-a"
              onChange={(e) => setKeyName(e.target.value)}
            />
          </label>
          <label className={cn(fieldCls, 'max-w-[150px]')}>
            Expiry for new key
            <select
              className={cn(inputCls, 'py-1.5')}
              value={String(keyTtl)}
              onChange={(e) => setKeyTtl(Number(e.target.value))}
              aria-label="Expiry for new access key"
            >
              {KEY_TTL_OPTIONS.map(([optLabel, mins]) => (
                <option key={optLabel} value={mins}>
                  {optLabel}
                </option>
              ))}
            </select>
          </label>
          <button
            type="button"
            className={btn('primary', 'sm')}
            onClick={() => void createKey(false)}
            disabled={keyBusy}
          >
            {keyBusy ? 'Working...' : 'Generate new key'}
          </button>
        </div>

        <div className="flex flex-wrap items-end gap-2">
          <label className={cn(fieldCls, 'flex-1 min-w-[220px] max-w-[440px]')}>
            Or add your own key
            <input
              type={showCustom ? 'text' : 'password'}
              className={cn(inputCls, 'font-mono text-[12px]')}
              value={customKey}
              placeholder="min 8 characters"
              autoComplete="new-password"
              onChange={(e) => setCustomKey(e.target.value)}
            />
          </label>
          <button type="button" className={btn('default', 'sm')} onClick={() => setShowCustom((v) => !v)}>
            {showCustom ? 'Hide' : 'Show'}
          </button>
          <button
            type="button"
            className={btn('default', 'sm')}
            onClick={() => void createKey(true)}
            disabled={keyBusy || !customKey.trim()}
          >
            Add custom key
          </button>
        </div>

        {revealedKey && (
          <div className="rounded-lg border border-line bg-[#0b0e14] p-2.5">
            <div className="mb-1 text-[11px] font-bold uppercase tracking-wider text-dim">
              New access key (shown once)
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <code className="break-all font-mono text-[12px] text-accent2">
                {showKey ? revealedKey : '•'.repeat(revealedKey.length)}
              </code>
              <div className="flex items-center gap-1.5">
                <button type="button" className={btn('default', 'sm')} onClick={() => setShowKey((v) => !v)}>
                  {showKey ? 'Hide' : 'Show'}
                </button>
                <button type="button" className={btn('default', 'sm')} onClick={() => void copyKey()}>
                  <Copy size={13} /> Copy
                </button>
                <button type="button" className={btn('ghost', 'sm')} onClick={() => setRevealedKey('')}>
                  Dismiss
                </button>
              </div>
            </div>
          </div>
        )}

        {keys.length === 0 ? (
          <div className="text-xs text-dim">No access keys yet.</div>
        ) : (
          <div className="flex flex-col gap-2">
            {keys.map((k) => {
              const lastActive = activeKeys <= 1 && !k.expired && requireKeyOn;
              return (
                <div
                  key={k.id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line bg-white/[0.02] px-3 py-2"
                >
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <div className="flex flex-wrap items-center gap-2 text-[13px] font-semibold text-ink">
                      <span className="truncate">{k.name || `Key #${k.id}`}</span>
                      <span className={badge(k.expired ? 'bad' : 'ok')}>{k.expired ? 'Expired' : 'Active'}</span>
                    </div>
                    <div className="text-[11.5px] text-dim">
                      Added {fmtDate(k.created_at)} ·{' '}
                      {k.expires_at
                        ? `${k.expired ? 'Expired' : 'Expires'} ${fmtDate(k.expires_at)}`
                        : 'Never expires'}{' '}
                      · Last used {k.last_used_at ? fmtDate(k.last_used_at) : 'never'}
                    </div>
                  </div>
                  <button
                    type="button"
                    className={btn('danger', 'sm')}
                    onClick={() => void revokeKey(k)}
                    disabled={revokingId === k.id || lastActive}
                    title={lastActive ? 'Add another active key or turn off require-key first' : 'Revoke this key'}
                  >
                    <Trash2 size={13} /> {revokingId === k.id ? 'Revoking...' : 'Revoke'}
                  </button>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
