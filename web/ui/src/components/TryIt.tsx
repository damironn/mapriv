import { useState } from 'react';
import { Play } from 'lucide-react';
import { btn } from '../lib/ui';
import { cn } from '../lib/utils';
import { CopyButton } from './Code';

export interface TryParam {
  name: string;
  desc: string;
}

interface TryResult {
  status: number;
  ms: number;
  body: string;
}

/**
 * Runs the documented endpoint against the live API from this browser.
 * Endpoints with {token} reuse the session stored by the free mail page
 * (or claim a fresh one); {uid} resolves to the newest inbox message.
 */
export default function TryIt({
  method,
  path,
  params,
}: {
  method: 'GET' | 'POST';
  path: string;
  params?: TryParam[];
}) {
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<TryResult | null>(null);
  const [error, setError] = useState('');

  const run = async () => {
    setBusy(true);
    setError('');
    setResult(null);
    try {
      let accessKey = '';
      try {
        accessKey = (localStorage.getItem('mapriv_access_key') || '').trim();
      } catch {
        accessKey = '';
      }
      let token = '';
      if (path.includes('{token}')) {
        try {
          token = localStorage.getItem('mapriv_session') || '';
        } catch {
          token = '';
        }
        let valid = false;
        if (token) {
          const check = await fetch('/api/public/session/' + token);
          valid = check.ok;
        }
        if (!valid) {
          const claimHeaders: Record<string, string> = { Accept: 'application/json' };
          if (accessKey) claimHeaders['X-Access-Key'] = accessKey;
          const claim = await fetch('/api/public/session', { method: 'POST', headers: claimHeaders });
          const data = (await claim.json().catch(() => null)) as { token?: string; error?: string } | null;
          if (!claim.ok || !data?.token) throw new Error(data?.error || 'Could not claim a mailbox');
          token = data.token;
          try {
            localStorage.setItem('mapriv_session', token);
          } catch {
            /* private mode */
          }
        }
      }

      let url = path.replace('{token}', token);
      if (url.includes('{uid}')) {
        const list = await fetch(`/api/public/session/${token}/messages`);
        const data = (await list.json().catch(() => null)) as { messages?: Array<{ uid: number }> } | null;
        const first = data?.messages?.[0];
        if (!first) throw new Error('This mailbox has no messages yet, so there is no uid to use.');
        url = url.replace('{uid}', String(first.uid));
      }

      const q = new URLSearchParams();
      for (const p of params || []) {
        const v = (values[p.name] || '').trim();
        if (v !== '') q.set(p.name, v);
      }
      const query = q.toString();
      const full = url + (query ? '?' + query : '');

      const headers: Record<string, string> = { Accept: 'application/json' };
      if (accessKey) headers['X-Access-Key'] = accessKey;
      const init: RequestInit = { method, headers };
      if (method === 'POST') {
        headers['Content-Type'] = 'application/json';
        init.body = path.endsWith('/release') ? JSON.stringify({ permanent: false }) : '{}';
      }

      const started = performance.now();
      const res = await fetch(full, init);
      const text = await res.text();
      let pretty = text;
      try {
        pretty = JSON.stringify(JSON.parse(text), null, 2);
      } catch {
        /* keep raw */
      }
      setResult({ status: res.status, ms: Math.round(performance.now() - started), body: pretty });
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="px-4 pb-4 mt-3 pt-3 border-t border-line">
      <div className="flex flex-wrap items-center gap-2">
        {params?.map((p) => (
          <input
            key={p.name}
            value={values[p.name] || ''}
            onChange={(e) => setValues({ ...values, [p.name]: e.target.value })}
            placeholder={`${p.name} (optional)`}
            aria-label={p.name}
            className="w-[132px] px-2 py-1 bg-[#0d1017] border border-line rounded-md font-mono text-[11.5px] text-ink outline-none focus:border-accent"
          />
        ))}
        <button type="button" onClick={run} disabled={busy} className={btn('primary', 'sm')}>
          <Play size={12} /> {busy ? 'Running...' : 'Try it'}
        </button>
        <span className="text-[11px] text-dim">Sends a real request using a mailbox session from this browser</span>
      </div>

      {error && <div className="mt-2 text-xs text-bad">{error}</div>}

      {result && (
        <div className="mt-2.5">
          <div className="flex items-center gap-2 mb-1.5">
            <span
              className={cn(
                'font-mono text-[11px] font-bold px-2 py-0.5 rounded-md border',
                result.status < 400 ? 'text-ok border-ok/30 bg-ok/10' : 'text-bad border-bad/30 bg-bad/10',
              )}
            >
              {result.status}
            </span>
            <span className="text-[11px] text-dim">{result.ms} ms</span>
            <CopyButton text={result.body} className="ml-auto" />
          </div>
          <pre className="max-h-[280px] overflow-auto rounded-lg border border-line bg-[#0b0e14] px-3 py-2.5 font-mono text-[11.5px] leading-relaxed text-[#cfd6e6]">
            {result.body}
          </pre>
        </div>
      )}
    </div>
  );
}
