import { useMemo, useState } from 'react';
import { Copy, Filter } from 'lucide-react';
import { useToast } from '../../components/ui';
import { btn, cardCls, inputCls } from '../../lib/ui';
import { cn, copyText } from '../../lib/utils';

type DedupeMode = 'email' | 'combo' | 'line' | 'none';

const EMAIL_RE = /[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/;

// Domains always removed from the combo output while filtering.
const HARDCODED_DELETE_DOMAINS = [
  'libero.it',
  'live.com',
  'virgilio.it',
  'telefonica.net',
  'freenet.de',
  't-online.de',
  'tiscali.it',
  'outlook.com',
  'msn.com',
  'hotmail.com',
  'suddenlink.net',
  'aliyun.com',
  'gotoc.cc',
  'centurylink.net',
  'windstream.net',
  'floppymail.com',
  'buzzlemail.com',
  '6ip.us',
];

const HARDCODED_DELETE_LABEL = HARDCODED_DELETE_DOMAINS.map((d) => '@' + d).join(', ');

function parseDeleteDomains(extra: string): Set<string> {
  const domains = new Set<string>(HARDCODED_DELETE_DOMAINS);
  for (const raw of extra.split(/[,;\r\n]+/)) {
    let d = raw.trim().toLowerCase().replace(/^@+/, '').replace(/\.+$/, '');
    if (!d || !/^[a-z0-9.-]+$/.test(d)) continue;
    domains.add(d);
  }
  return domains;
}

/** Match the sender/account domain exactly or on a subdomain boundary. */
function isBlockedEmailDomain(email: string, blocked: Set<string>): boolean {
  const at = email.lastIndexOf('@');
  if (at < 0 || at === email.length - 1) return false;
  let host = email.slice(at + 1).toLowerCase();
  while (host) {
    if (blocked.has(host)) return true;
    const dot = host.indexOf('.');
    if (dot < 0) break;
    host = host.slice(dot + 1);
  }
  return false;
}

export interface FilterResult {
  output: string;
  inCount: number;
  outCount: number;
  dupCount: number;
  invalidCount: number;
  deletedCount: number;
}

/**
 * Clean a pasted combo list without ever sending it anywhere.
 * Output is always `email:password`.
 */
export function filterCombos(
  input: string,
  dedupe: DedupeMode,
  dropInvalid: boolean,
  stripJunk: boolean,
  extraDeleteDomains = '',
): FilterResult {
  const rawLines = input.split(/\r?\n/);
  const seen = new Set<string>();
  const blocked = parseDeleteDomains(extraDeleteDomains);
  const out: string[] = [];
  let inCount = 0;
  let dupCount = 0;
  let invalidCount = 0;
  let deletedCount = 0;

  for (const rawLine of rawLines) {
    const line = rawLine.trim();
    if (!line) continue;
    inCount++;

    const match = EMAIL_RE.exec(line);
    if (!match) {
      if (dropInvalid) {
        invalidCount++;
        continue;
      }
      out.push(line);
      continue;
    }

    const email = match[0];
    if (isBlockedEmailDomain(email, blocked)) {
      deletedCount++;
      continue;
    }
    let rest = line.slice(match.index + email.length).replace(/^[\s:;|,]+/, '');
    if (stripJunk) {
      // keep only the first token after the email: drops captcha answers, tags, notes
      rest = (rest.split(/[\s|;,]+/)[0] || '').trim();
    }

    if (!rest) {
      if (dropInvalid) {
        invalidCount++;
        continue;
      }
    }

    const combo = rest ? `${email}:${rest}` : email;
    let key = email.toLowerCase();
    if (dedupe === 'combo') key = combo.toLowerCase();
    else if (dedupe === 'line') key = line;

    if (dedupe !== 'none') {
      if (seen.has(key)) {
        dupCount++;
        continue;
      }
      seen.add(key);
    }
    out.push(combo);
  }

  return { output: out.join('\n'), inCount, outCount: out.length, dupCount, invalidCount, deletedCount };
}

const SAMPLE = `john@example.com:Secret123
mary@example.com:pass:word
john@example.com:OtherPass
not-an-email
bob@example.com:Qwerty|9898
alice@example.com:pass space captcha=xyz
mary@example.com:pass:word`;

export default function FilterTab() {
  const { toast } = useToast();
  const [input, setInput] = useState('');
  const [dedupe, setDedupe] = useState<DedupeMode>('email');
  const [dropInvalid, setDropInvalid] = useState(true);
  const [stripJunk, setStripJunk] = useState(true);
  const [deleteDomains, setDeleteDomains] = useState('');

  const result = useMemo(
    () => filterCombos(input, dedupe, dropInvalid, stripJunk, deleteDomains),
    [input, dedupe, dropInvalid, stripJunk, deleteDomains],
  );

  const copyAll = async () => {
    if (!result.output) {
      toast('Nothing to copy', 'err');
      return;
    }
    const done = await copyText(result.output + '\n');
    toast(done ? `${result.outCount} combos copied` : 'Copy failed', done ? 'ok' : 'err');
  };

  return (
    <div>
      <div className="flex items-start justify-between gap-3 flex-wrap mt-3 mb-2.5">
        <div>
          <h2 className="text-[17px] font-bold">Mail filter</h2>
          <p className="text-xs text-dim mt-0.5">
            Clean pasted combos into <span className="font-mono">email:password</span>. Runs in this browser only, nothing is sent or stored.
          </p>
        </div>
        <button type="button" className={btn('ghost', 'sm')} onClick={() => setInput(SAMPLE)}>
          Load sample
        </button>
      </div>

      <div className={cn(cardCls, 'px-4 py-3 flex flex-wrap items-center gap-x-5 gap-y-2.5 mb-3')}>
        <label className="inline-flex items-center gap-2 text-[12.5px] text-muted">
          Duplicates:
          <select
            className={cn(inputCls, 'w-auto py-1.5 text-[12.5px]')}
            value={dedupe}
            onChange={(e) => setDedupe(e.target.value as DedupeMode)}
          >
            <option value="email">by email</option>
            <option value="combo">by email + password</option>
            <option value="line">by exact line</option>
            <option value="none">off</option>
          </select>
        </label>
        <label className="inline-flex items-center gap-2 text-[12.5px] text-muted">
          <input type="checkbox" checked={dropInvalid} onChange={(e) => setDropInvalid(e.target.checked)} />
          Drop invalid lines
        </label>
        <label className="inline-flex items-center gap-2 text-[12.5px] text-muted">
          <input type="checkbox" checked={stripJunk} onChange={(e) => setStripJunk(e.target.checked)} />
          Strip extra tokens (captcha, tags, spaces)
        </label>
        <label className="flex items-center gap-2 text-[12.5px] text-muted basis-full">
          Auto delete mail domains:
          <input
            className={cn(inputCls, 'flex-1 min-w-[200px] max-w-[620px] py-1.5 text-[12.5px]')}
            placeholder="@gmail.com, @yahoo.com (pisahkan dengan koma)"
            value={deleteDomains}
            onChange={(e) => setDeleteDomains(e.target.value)}
          />
        </label>
      </div>
      <p className="text-[11.5px] text-dim -mt-1.5 mb-3">
        Hardcoded auto-delete: <span className="font-mono">{HARDCODED_DELETE_LABEL}</span>
        <br />
        Extra domains from the field above are also removed (comma separated, subdomains included).
      </p>

      <div className="grid grid-cols-2 max-[900px]:grid-cols-1 gap-3">
        <div className={cn(cardCls, 'overflow-hidden flex flex-col')}>
          <div className="flex items-center justify-between px-3.5 py-2 border-b border-line">
            <span className="text-[11px] uppercase tracking-wider text-dim font-bold">Input</span>
            <span className="text-[11.5px] text-dim">{result.inCount} lines</span>
          </div>
          <textarea
            className="w-full min-h-[430px] max-h-[60vh] resize-y bg-transparent border-0 outline-none px-3.5 py-3 font-mono text-[12px] text-ink leading-relaxed"
            spellCheck={false}
            placeholder={'user@example.com:password\nanother@example.com:secret|captcha'}
            value={input}
            onChange={(e) => setInput(e.target.value)}
          />
        </div>

        <div className={cn(cardCls, 'overflow-hidden flex flex-col')}>
          <div className="flex items-center justify-between gap-2 px-3.5 py-2 border-b border-line">
            <span className="text-[11px] uppercase tracking-wider text-dim font-bold">Output</span>
            <div className="flex items-center gap-2 text-[11.5px] text-dim">
              <span className="text-ok font-semibold">{result.outCount} combos</span>
              {result.deletedCount > 0 && <span className="text-bad">{result.deletedCount} deleted</span>}
              {result.dupCount > 0 && <span>{result.dupCount} dupes</span>}
              {result.invalidCount > 0 && <span>{result.invalidCount} invalid</span>}
              <button type="button" className={btn('primary', 'sm')} onClick={copyAll} disabled={!result.output}>
                <Copy size={13} /> Copy all
              </button>
            </div>
          </div>
          {result.output ? (
            <textarea
              readOnly
              className="w-full min-h-[430px] max-h-[60vh] resize-y bg-transparent border-0 outline-none px-3.5 py-3 font-mono text-[12px] text-[#cfd6e6] leading-relaxed"
              value={result.output}
              spellCheck={false}
              onFocus={(e) => e.currentTarget.select()}
            />
          ) : (
            <div className="flex-1 flex flex-col items-center justify-center gap-2 text-dim text-[13px] py-16 px-6 text-center">
              <Filter size={20} className="opacity-60" />
              Paste your list on the left. Clean results appear here, one <span className="font-mono">email:password</span> per line.
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
