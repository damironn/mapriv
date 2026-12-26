import { ExternalLink, KeyRound, Paperclip, Trash2 } from 'lucide-react';
import type { MessageDetail } from '../lib/types';
import { fmtDate } from '../lib/utils';
import { btn } from '../lib/ui';
import { Modal, ModalClose } from './ui';

export default function EmailReader({
  msg,
  onClose,
  onDelete,
}: {
  msg: MessageDetail | null;
  onClose: () => void;
  onDelete?: () => void;
}) {
  if (!msg) return null;
  const from =
    msg.from_name && msg.from_addr && msg.from_name !== msg.from_addr
      ? `${msg.from_name} <${msg.from_addr}>`
      : msg.from_addr || msg.from_name || '(unknown)';
  const to = (msg.to || []).map((t) => t.addr).join(', ');
  const attachments = msg.attachments || [];
  const links = msg.links || [];

  return (
    <Modal onClose={onClose} reader>
      <div className="flex items-start justify-between gap-3">
        <h2 className="text-[18px] font-bold leading-snug">{msg.subject || '(no subject)'}</h2>
        <div className="flex items-center gap-2 shrink-0">
          {onDelete && (
            <button type="button" onClick={onDelete} className={btn('danger', 'sm')}>
              <Trash2 size={13} /> Delete
            </button>
          )}
          <ModalClose onClose={onClose} />
        </div>
      </div>

      <div className="mt-2.5 pb-3 mb-3.5 border-b border-line flex flex-col gap-1 text-[12.5px] text-muted">
        <span>From: {from}</span>
        {to && <span>To: {to}</span>}
        <span>{fmtDate(msg.date) !== '-' ? fmtDate(msg.date) : msg.date_raw || ''}</span>
      </div>

      {msg.otp && (
        <div className="mb-3 inline-flex items-center gap-2 px-3 py-1.5 rounded-lg border border-warn/30 bg-warn/10 text-warn text-[13px] font-semibold">
          <KeyRound size={14} /> OTP: <span className="font-mono tracking-wider">{msg.otp}</span>
        </div>
      )}

      <div className="reader-body">
        {msg.body_html ? (
          <iframe
            sandbox="allow-popups allow-popups-to-escape-sandbox"
            srcDoc={msg.body_html}
            title="message body"
            className="w-full min-h-[380px] border-0 bg-white rounded-lg"
          />
        ) : (
          <pre className="whitespace-pre-wrap break-words font-mono text-[12.5px] text-ink">
            {msg.body_text || '(empty)'}
          </pre>
        )}
      </div>

      {links.length > 0 && (
        <div className="mt-3.5 flex flex-col gap-1.5">
          {links.map((l) => (
            <a
              key={l}
              href={l}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1.5 text-[12px] text-accent2 hover:underline break-all"
            >
              <ExternalLink size={12} className="shrink-0" /> {l}
            </a>
          ))}
        </div>
      )}

      {attachments.length > 0 && (
        <div className="mt-3.5 flex flex-wrap gap-2">
          {attachments.map((a, i) => (
            <span key={i} className="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full border border-line2 bg-white/5 text-muted text-[11px]">
              <Paperclip size={11} /> {a.filename} · {Math.max(1, Math.round(a.size / 1024))} KB
            </span>
          ))}
        </div>
      )}
    </Modal>
  );
}
