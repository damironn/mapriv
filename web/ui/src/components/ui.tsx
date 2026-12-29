import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { X } from 'lucide-react';
import { cn } from '../lib/utils';
import { cardCls } from '../lib/ui';

/* ── Toast ─────────────────────────────────────────────────────────── */

type ToastKind = 'ok' | 'err' | '';
interface ToastMsg {
  id: number;
  text: string;
  kind: ToastKind;
}
interface ToastCtx {
  toast: (text: string, kind?: ToastKind) => void;
}
const ToastContext = createContext<ToastCtx>({ toast: () => {} });

export function useToast(): ToastCtx {
  return useContext(ToastContext);
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [msg, setMsg] = useState<ToastMsg | null>(null);
  const timer = useRef<number | null>(null);

  const toast = useCallback((text: string, kind: ToastKind = '') => {
    setMsg({ id: Date.now(), text, kind });
    if (timer.current) window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setMsg(null), 2800);
  }, []);

  useEffect(
    () => () => {
      if (timer.current) window.clearTimeout(timer.current);
    },
    [],
  );

  const value = useMemo(() => ({ toast }), [toast]);
  return (
    <ToastContext.Provider value={value}>
      {children}
      {msg && (
        <div
          key={msg.id}
          className={cn(
            'anim-in fixed bottom-5 left-1/2 -translate-x-1/2 z-[80] px-4 py-2.5 rounded-[10px] text-[13px] border shadow-[0_12px_30px_rgba(0,0,0,.45)]',
            'bg-[#1c2230] text-ink border-line2',
            msg.kind === 'err' && 'border-[#6b2f2f] text-[#ffc9c9]',
            msg.kind === 'ok' && 'border-[#22604a] text-[#a8f5d8]',
          )}
        >
          {msg.text}
        </div>
      )}
    </ToastContext.Provider>
  );
}

/* ── Modal ─────────────────────────────────────────────────────────── */

export function Modal({
  onClose,
  children,
  className,
  reader = false,
}: {
  onClose: () => void;
  children: ReactNode;
  className?: string;
  reader?: boolean;
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-[#04060a]/75 backdrop-blur-[3px]"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className={cn(
          cardCls,
          'w-full max-h-[90vh] overflow-y-auto p-4 anim-in',
          reader ? 'max-w-[820px]' : 'max-w-[460px]',
          className,
        )}
      >
        {children}
      </div>
    </div>
  );
}

export function ModalClose({ onClose }: { onClose: () => void }) {
  return (
    <button type="button" onClick={onClose} className="text-muted hover:text-ink cursor-pointer" aria-label="Close">
      <X size={18} />
    </button>
  );
}

/* ── Topbar ─────────────────────────────────────────────────────────── */

export function Topbar({ badgeText, right }: { badgeText: string; right?: ReactNode }) {
  return (
    <header className="sticky top-0 z-20 flex items-center justify-between gap-2 px-3.5 sm:px-5 py-2.5 sm:py-3 border-b border-line bg-bg/80 backdrop-blur-md">
      <a href="/" className="flex items-center gap-2 sm:gap-2.5 font-extrabold text-[14px] sm:text-[15px] text-ink no-underline min-w-0 shrink-0">
        <img src="/static/favicon.svg" alt="" className="w-[22px] h-[22px] sm:w-[26px] sm:h-[26px]" />
        <span>Mapriv</span>
        <span className="inline-flex items-center px-1.5 sm:px-2 py-0.5 rounded-full border border-accent/25 bg-accent/15 text-accent2 text-[10px] sm:text-[11px] font-bold uppercase tracking-wide">
          {badgeText}
        </span>
      </a>
      <div className="flex items-center justify-end gap-1.5 sm:gap-2 flex-wrap min-w-0">{right}</div>
    </header>
  );
}

/* ── Small building blocks ─────────────────────────────────────────── */

export function Stat({ label, value, tone }: { label: string; value: ReactNode; tone?: 'ok' | 'bad' | 'warn' }) {
  return (
    <div className="rounded-xl border border-line bg-panel px-3.5 py-3">
      <div className="text-[11px] uppercase tracking-wider text-dim font-bold">{label}</div>
      <div
        className={cn(
          'text-[22px] font-extrabold mt-0.5 tabular-nums',
          tone === 'ok' && 'text-ok',
          tone === 'bad' && 'text-bad',
          tone === 'warn' && 'text-warn',
        )}
      >
        {value}
      </div>
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="text-center text-dim px-4 py-8">{children}</div>;
}
