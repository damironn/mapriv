// Tailwind class helpers so buttons/inputs stay consistent across pages.

const baseBtn =
  'inline-flex items-center justify-center gap-1.5 border font-semibold whitespace-nowrap cursor-pointer transition-colors disabled:opacity-50 disabled:cursor-not-allowed disabled:cursor-not-allowed';

const variantCls: Record<string, string> = {
  default: 'border-line2 bg-panel2 text-ink hover:bg-[#1d2331] hover:border-[#3a445c]',
  primary: 'border-accent bg-gradient-to-b from-[#7492ff] to-[#5a7bf0] text-[#070912] hover:from-[#86a0ff] hover:to-[#6485f5]',
  ghost: 'border-line bg-transparent text-muted hover:text-ink hover:bg-white/5',
  danger: 'border-[#5a2a2a] bg-[#221417] text-[#ffb3b3] hover:bg-[#2e1a1e] hover:border-[#7a3535]',
  green: 'border-[#1f5c46] bg-[#0f241d] text-[#7ff0c8]',
  amber: 'border-[#5c4a1f] bg-[#241f0f] text-[#ffe1a0]',
};

export function btn(variant: keyof typeof variantCls = 'default', size: 'md' | 'sm' | 'xs' = 'md'): string {
  const sizes = {
    md: 'px-3.5 py-2 text-[13px] rounded-[9px]',
    sm: 'px-2.5 py-1 text-xs rounded-[7px]',
    xs: 'px-2 py-0.5 text-[11px] rounded-md',
  };
  return `${baseBtn} ${sizes[size]} ${variantCls[variant]}`;
}

export const inputCls =
  'w-full px-2.5 py-2 bg-[#0d1017] text-ink border border-line rounded-[9px] text-[13px] outline-none transition-colors focus:border-accent focus:ring-[3px] focus:ring-accent/15';

export const cardCls = 'rounded-xl border border-line bg-gradient-to-b from-panel to-bg2';

export const fieldCls = 'flex flex-col gap-1.5 text-xs font-semibold text-muted';

export const badgeCls =
  'inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[11px] font-bold tracking-wide uppercase';

export function badge(kind: 'accent' | 'ok' | 'bad' | 'warn' | 'muted' = 'accent'): string {
  const map = {
    accent: 'bg-accent/15 text-accent2 border-accent/25',
    ok: 'bg-ok/10 text-ok border-ok/30',
    bad: 'bg-bad/10 text-bad border-bad/30',
    warn: 'bg-warn/10 text-warn border-warn/30',
    muted: 'bg-white/5 text-muted border-line2',
  };
  return `${badgeCls} ${map[kind]}`;
}

export const thCls =
  'text-left px-3 py-2.5 text-[11px] uppercase tracking-wider text-dim font-bold border-b border-line bg-white/[0.02] whitespace-nowrap';
export const tdCls = 'px-3 py-2 border-b border-white/5 align-middle text-[12.5px]';
export const tableWrapCls = 'overflow-x-auto rounded-xl border border-line bg-panel';
