import { useCallback, useEffect, useState } from 'react';
import { Copy, Save } from 'lucide-react';
import { Stat, useToast } from '../../components/ui';
import { api } from '../../lib/api';
import type { AppStats, SettingItem } from '../../lib/types';
import { btn, cardCls, fieldCls, inputCls } from '../../lib/ui';
import { cn, fmtDate } from '../../lib/utils';

const LABELS: Record<string, [string, string]> = {
  default_daily_quota: ['Default daily quota', 'Daily checks for new users'],
  max_threads: ['Max threads', 'Parallel IMAP workers (1–100)'],
  mailbox_session_minutes: ['Mailbox session timeout', 'Idle minutes before mailbox sessions expire (5–1440)'],
  allow_self_register: ['Allow self-register', 'Users can sign up themselves'],
  auto_publish: ['Auto publish', 'Valid results go straight to the pool'],
  public_session_minutes: ['Public session TTL', 'Free-mail lease (10 min, 3 days, 7 days, up to 30 days)'],
  public_only_meta: ['Free mail: Only Meta messages', 'Free-mail sessions only show messages from Meta sender domains'],
  public_require_key: ['Free mail: require access key', 'Only visitors with the access key can claim a new free mailbox'],
  public_claim_per_minute: ['Claim rate limit', 'Claims per minute per IP (0 = unlimited)'],
};

function generateAccessKey(): string {
  const bytes = new Uint8Array(24);
  crypto.getRandomValues(bytes);
  let binary = '';
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

// Expiry options for a newly generated or rotated access key (minutes).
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
  public_access_key_set?: boolean;
  public_access_key_expires_at?: string | null;
  public_access_key_expired?: boolean;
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
  const [keyConfigured, setKeyConfigured] = useState(false);
  const [keyExpiresAt, setKeyExpiresAt] = useState<string | null>(null);
  const [keyExpired, setKeyExpired] = useState(false);
  const [keyTtl, setKeyTtl] = useState(10080);
  const [newKey, setNewKey] = useState('');
  const [revealedKey, setRevealedKey] = useState('');
  const [keyBusy, setKeyBusy] = useState(false);
  const [showKey, setShowKey] = useState(false);
  const [msg, setMsg] = useState('');

  const load = useCallback(async () => {
    try {
      const [s, st] = await Promise.all([
        api<{ stats: AppStats }>('/admin/stats'),
        api<SettingsResponse>('/admin/settings'),
      ]);
      setStats(s.stats);
      setItems(st.settings || []);
      setKeyConfigured(!!st.public_access_key_set);
      setKeyExpiresAt(st.public_access_key_expires_at ?? null);
      setKeyExpired(!!st.public_access_key_expired);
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

  const applyKeyMeta = (res: SettingsResponse) => {
    setKeyConfigured(!!res.public_access_key_set);
    setKeyExpiresAt(res.public_access_key_expires_at ?? null);
    setKeyExpired(!!res.public_access_key_expired);
  };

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
    const key = newKey.trim();
    if (key) {
      body.public_access_key = key;
      body.public_access_key_ttl_minutes = keyTtl;
    }
    try {
      const res = await api<SettingsResponse>('/admin/settings', { method: 'PATCH', body });
      applyKeyMeta(res);
      if (key) {
        setRevealedKey(key);
        setNewKey('');
        setShowKey(true);
        setMsg('Saved. Copy the access key now. Only its hash is stored and it will not be shown again after reload.');
        toast('Access key saved', 'ok');
      } else {
        setMsg('Saved.');
        toast('Settings saved', 'ok');
      }
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to save';
      setMsg(m);
      toast(m, 'err');
    }
  };

  // Generate rotates the key and activates it immediately, so the value shown
  // is valid for the next claim without an extra Save settings click.
  const generateNewKey = async () => {
    if (keyConfigured && !window.confirm('Generate a new access key? The current key stops working immediately.')) return;
    const key = generateAccessKey();
    setKeyBusy(true);
    try {
      const res = await api<SettingsResponse>('/admin/settings', {
        method: 'PATCH',
        body: { public_access_key: key, public_access_key_ttl_minutes: keyTtl },
      });
      applyKeyMeta(res);
      setRevealedKey(key);
      setNewKey('');
      setShowKey(true);
      setMsg('New access key generated and active. Copy it now. Only its hash is stored and it will not be shown again after reload.');
      toast('Access key generated and active', 'ok');
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to generate access key';
      setMsg(m);
      toast(m, 'err');
    } finally {
      setKeyBusy(false);
    }
  };

  const copyKey = async () => {
    const key = (revealedKey || newKey).trim();
    if (!key) return;
    try {
      await navigator.clipboard.writeText(key);
      toast('Access key copied', 'ok');
    } catch {
      toast('Copy failed', 'err');
    }
  };

  const keyExpiryLabel = keyExpiresAt ? `${keyExpired ? 'Expired' : 'Expires'} ${fmtDate(keyExpiresAt)}` : 'No expiry';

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
          if (it.key === 'public_require_key') {
            return (
              <div key={it.key} className="flex flex-col gap-2.5 rounded-lg border border-line p-3">
                <label className="flex items-start gap-2.5 text-[13px] text-muted">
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
                <div className="flex flex-wrap items-center gap-2">
                  <input
                    type={showKey ? 'text' : 'password'}
                    className={cn(inputCls, 'flex-1 min-w-[220px] max-w-[440px] font-mono text-[12px]')}
                    placeholder={keyConfigured ? 'Enter a new key or leave blank' : 'Enter access key or generate one'}
                    value={newKey}
                    onChange={(e) => setNewKey(e.target.value)}
                    autoComplete="new-password"
                    aria-label="Free mail access key"
                  />
                  <button
                    type="button"
                    className={btn('default', 'sm')}
                    onClick={() => void generateNewKey()}
                    disabled={keyBusy}
                  >
                    {keyBusy ? 'Generating...' : 'Generate & activate'}
                  </button>
                  <button type="button" className={btn('default', 'sm')} onClick={() => setShowKey((v) => !v)}>
                    {showKey ? 'Hide' : 'Show'}
                  </button>
                  {(revealedKey || newKey.trim()) && (
                    <button type="button" className={btn('default', 'sm')} onClick={() => void copyKey()}>
                      <Copy size={13} /> Copy
                    </button>
                  )}
                </div>
                <label className="flex flex-wrap items-center gap-2 text-[12px] text-muted">
                  <span>Expiry for new key</span>
                  <select
                    className={cn(inputCls, 'max-w-[150px] py-1.5')}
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
                {revealedKey && (
                  <div className="rounded-lg border border-line bg-[#0b0e14] p-2.5">
                    <div className="text-[11px] uppercase tracking-wider text-dim font-bold mb-1">
                      New access key (shown once)
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <code className="font-mono text-[12px] text-accent2 break-all">
                        {showKey ? revealedKey : '•'.repeat(revealedKey.length)}
                      </code>
                      <button type="button" className={btn('default', 'sm')} onClick={() => void copyKey()}>
                        <Copy size={13} /> Copy
                      </button>
                    </div>
                  </div>
                )}
                <span className={cn('text-[11.5px]', keyExpired ? 'text-bad' : 'text-dim')}>
                  {keyConfigured
                    ? `${keyExpired ? 'Access key expired' : 'Access key configured'} (stored hashed). ${keyExpiryLabel}.`
                    : 'Access key not set.'}
                  {newKey.trim() ? ' The typed key replaces the current one when you save.' : ''}
                  {' '}Generate & activate rotates the key immediately; minimum 8 characters.
                </span>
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
    </div>
  );
}
