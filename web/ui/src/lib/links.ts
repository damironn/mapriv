// Shared access link TTL helpers for the admin Accounts and Links tabs.

export type LinkUnit = 'min' | 'hour' | 'day';

export const UNIT_MINUTES: Record<LinkUnit, number> = { min: 1, hour: 60, day: 1440 };

export const LINK_PRESETS: Array<[string, number, LinkUnit]> = [
  ['10 min', 10, 'min'],
  ['1 hour', 1, 'hour'],
  ['1 day', 1, 'day'],
  ['7 days', 7, 'day'],
  ['30 days', 30, 'day'],
];

export function fmtSpan(minutes: number): string {
  if (minutes >= 1440 && minutes % 1440 === 0) return `${minutes / 1440} day${minutes === 1440 ? '' : 's'}`;
  if (minutes >= 60 && minutes % 60 === 0) return `${minutes / 60} hour${minutes === 60 ? '' : 's'}`;
  return `${minutes} min`;
}

export function linkMinutes(value: string, unit: LinkUnit): number {
  const n = Math.round((Number(value) || 10) * UNIT_MINUTES[unit]);
  return Math.max(1, Math.min(43200, n));
}

export function fmtRemaining(expiresAt: string): string {
  const ms = new Date(expiresAt).getTime() - Date.now();
  if (!Number.isFinite(ms) || ms <= 0) return 'expired';
  return `${fmtSpan(Math.max(1, Math.round(ms / 60000)))} left`;
}

/** Split a remaining TTL (minutes) into the cleanest value + unit pair. */
export function splitRemaining(minutes: number): { value: string; unit: LinkUnit } {
  const m = Math.max(1, Math.min(43200, Math.round(minutes)));
  if (m % 1440 === 0) return { value: String(m / 1440), unit: 'day' };
  if (m % 60 === 0) return { value: String(m / 60), unit: 'hour' };
  return { value: String(m), unit: 'min' };
}
