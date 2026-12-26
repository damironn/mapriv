import { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import { copyText } from '../lib/utils';
import { cn } from '../lib/utils';

export function CopyButton({ text, className }: { text: string; className?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      onClick={async () => {
        const ok = await copyText(text);
        if (!ok) return;
        setDone(true);
        window.setTimeout(() => setDone(false), 1400);
      }}
      className={cn(
        'inline-flex items-center gap-1 px-2 py-1 rounded-md border border-line2 text-[11px] text-muted hover:text-ink hover:border-accent cursor-pointer transition-colors',
        className,
      )}
      aria-label="Copy"
    >
      {done ? <Check size={12} className="text-ok" /> : <Copy size={12} />}
      {done ? 'Copied' : 'Copy'}
    </button>
  );
}

export function CodeBlock({ label, code }: { label?: string; code: string }) {
  return (
    <div className="rounded-xl border border-line bg-[#0b0e14] overflow-hidden">
      <div className="flex items-center justify-between px-3.5 py-2 border-b border-line bg-white/[0.03]">
        <span className="text-[11px] uppercase tracking-wider text-dim font-bold">{label || 'code'}</span>
        <CopyButton text={code} />
      </div>
      <pre className="m-0 px-3.5 py-3 overflow-x-auto font-mono text-[12px] leading-relaxed text-[#cfd6e6]">{code}</pre>
    </div>
  );
}
