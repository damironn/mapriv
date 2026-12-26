import { useCallback, useEffect, useState } from 'react';
import { Save } from 'lucide-react';
import { Stat, useToast } from '../../components/ui';
import { api } from '../../lib/api';
import type { AppStats, SettingItem } from '../../lib/types';
import { btn, cardCls, fieldCls, inputCls } from '../../lib/ui';
import { cn } from '../../lib/utils';

const LABELS: Record<string, [string, string]> = {
  default_daily_quota: ['Default daily quota', 'Daily checks for new users'],
  max_threads: ['Max threads', 'Parallel IMAP workers (1–100)'],
  mailbox_session_minutes: ['Mailbox session timeout', 'Idle minutes before mailbox sessions expire (5–1440)'],
  allow_self_register: ['Allow self-register', 'Users can sign up themselves'],
  auto_publish: ['Auto publish', 'Valid results go straight to the pool'],
  public_session_minutes: ['Public session TTL', 'Public mailbox lease minutes (1–1440)'],
  public_claim_per_minute: ['Claim rate limit', 'Claims per minute per IP (0 = unlimited)'],
};

export default function SettingsTab() {
  const { toast } = useToast();
  const [stats, setStats] = useState<AppStats | null>(null);
  const [items, setItems] = useState<SettingItem[]>([]);
  const [values, setValues] = useState<Record<string, number | boolean | string>>({});
  const [msg, setMsg] = useState('');

  const load = useCallback(async () => {
    try {
      const [s, st] = await Promise.all([
        api<{ stats: AppStats }>('/admin/stats'),
        api<{ settings: SettingItem[] }>('/admin/settings'),
      ]);
      setStats(s.stats);
      setItems(st.settings);
      const v: Record<string, number | boolean | string> = {};
      for (const it of st.settings) {
        v[it.key] = it.value === null || it.value === undefined ? '' : it.value;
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
      if (it.type === 'bool') body[it.key] = !!v;
      else if (v !== '' && v !== undefined) body[it.key] = Number(v);
    }
    try {
      await api('/admin/settings', { method: 'PATCH', body });
      setMsg('Saved.');
      toast('Settings saved', 'ok');
    } catch (err) {
      const m = err instanceof Error ? err.message : 'Failed to save';
      setMsg(m);
      toast(m, 'err');
    }
  };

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
