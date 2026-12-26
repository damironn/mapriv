import { useCallback, useEffect, useRef, useState } from 'react';
import { Mail, RefreshCw, LogOut } from 'lucide-react';
import EmailReader from '../../components/EmailReader';
import { Empty, useToast } from '../../components/ui';
import { api, qs } from '../../lib/api';
import type { Envelope, Folder, MessageDetail } from '../../lib/types';
import { btn, cardCls, inputCls } from '../../lib/ui';
import { cn, fmtDate } from '../../lib/utils';

interface LoginReq {
  email: string;
  pass: string;
  id: number;
}

export default function MailboxTab({ loginRequest }: { loginRequest: LoginReq | null }) {
  const { toast } = useToast();
  const [token, setToken] = useState('');
  const [email, setEmail] = useState('');
  const [server, setServer] = useState('');
  const [folders, setFolders] = useState<Folder[]>([]);
  const [folder, setFolder] = useState('INBOX');
  const [messages, setMessages] = useState<Envelope[]>([]);
  const [total, setTotal] = useState(0);
  const [search, setSearch] = useState('');
  const [activeMsg, setActiveMsg] = useState<MessageDetail | null>(null);
  const [formEmail, setFormEmail] = useState('');
  const [formPass, setFormPass] = useState('');
  const [who, setWho] = useState('');
  const lastReq = useRef(0);

  const mbLogin = useCallback(
    async (emailAddr: string, password: string) => {
      setWho('Connecting...');
      try {
        const d = await api<{ token: string; email: string; server: string }>('/mailbox/login', {
          method: 'POST',
          body: { email: emailAddr, password },
        });
        setToken(d.token);
        setEmail(d.email);
        setServer(d.server);
        setWho(`${d.email} · ${d.server}`);
        setActiveMsg(null);
        const ov = await api<{ folders: Folder[]; initial: { messages: Envelope[]; total: number } }>('/mailbox/overview', {
          auth: d.token,
        });
        setFolders(ov.folders || []);
        const inbox = (ov.folders || []).find((f) => f.slug === 'inbox');
        const fname = inbox ? inbox.name : 'INBOX';
        setFolder(fname);
        setMessages(ov.initial?.messages || []);
        setTotal(ov.initial?.total || 0);
        setSearch('');
      } catch (err) {
        setWho('');
        toast(err instanceof Error ? err.message : 'Mailbox login failed', 'err');
      }
    },
    [toast],
  );

  useEffect(() => {
    if (loginRequest && loginRequest.id !== lastReq.current) {
      lastReq.current = loginRequest.id;
      setFormEmail(loginRequest.email);
      setFormPass(loginRequest.pass);
      void mbLogin(loginRequest.email, loginRequest.pass);
    }
  }, [loginRequest, mbLogin]);

  const loadMessages = useCallback(
    async (f: string, q: string) => {
      if (!token) return;
      try {
        const d = await api<{ messages: Envelope[]; total: number }>(
          '/mailbox/messages' + qs({ folder: f, limit: 50, q: q.trim() }),
          { auth: token },
        );
        setMessages(d.messages || []);
        setTotal(d.total || 0);
      } catch (err) {
        toast(err instanceof Error ? err.message : 'Failed to load messages', 'err');
      }
    },
    [token, toast],
  );

  const openMessage = async (uid: number) => {
    try {
      const d = await api<{ message: MessageDetail }>('/mailbox/message/' + uid + qs({ folder }), { auth: token });
      setActiveMsg(d.message);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to open message', 'err');
    }
  };

  const deleteActive = async () => {
    if (!activeMsg) return;
    const uid = Number(activeMsg.uid);
    try {
      const d = await api<{ target?: string | null }>('/mailbox/delete', {
        method: 'POST',
        auth: token,
        body: { folder, uids: [uid], permanent: false },
      });
      toast(d.target ? `Moved to ${d.target}` : 'Message deleted', 'ok');
      setActiveMsg(null);
      void loadMessages(folder, search);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to delete', 'err');
    }
  };

  const logout = async () => {
    try {
      await api('/mailbox/logout', { method: 'POST', body: {}, auth: token });
    } catch {
      /* ignore */
    }
    setToken('');
    setEmail('');
    setServer('');
    setWho('');
    setFolders([]);
    setMessages([]);
    setTotal(0);
    setActiveMsg(null);
    setFormPass('');
  };

  return (
    <div>
      <div className={cn(cardCls, 'p-4 flex flex-col gap-3')}>
        <h3 className="text-[15px] font-bold">Open IMAP inbox</h3>
        <div className="flex flex-wrap items-center gap-2.5">
          <input
            className={cn(inputCls, 'max-w-[280px]')}
            placeholder="email@domain.com"
            value={formEmail}
            onChange={(e) => setFormEmail(e.target.value)}
          />
          <input
            className={cn(inputCls, 'max-w-[220px]')}
            type="password"
            placeholder="password"
            value={formPass}
            onChange={(e) => setFormPass(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && formEmail && formPass) void mbLogin(formEmail.trim(), formPass);
            }}
          />
          <button
            type="button"
            className={btn('primary')}
            onClick={() => {
              if (!formEmail.trim() || !formPass) {
                toast('Email and password are required', 'err');
                return;
              }
              void mbLogin(formEmail.trim(), formPass);
            }}
          >
            Open
          </button>
          {token && (
            <button type="button" className={btn('ghost')} onClick={logout}>
              <LogOut size={14} /> Close session
            </button>
          )}
          <span className="text-xs text-dim">{who}</span>
        </div>
      </div>

      {token && (
        <div className="flex flex-col gap-3 mt-3.5">
          <div className="flex flex-wrap items-center gap-2.5">
            <select
              className={cn(inputCls, 'max-w-[240px]')}
              value={folder}
              onChange={(e) => {
                const f = e.target.value;
                setFolder(f);
                setActiveMsg(null);
                void loadMessages(f, search);
              }}
            >
              {folders.map((f) => (
                <option key={f.name} value={f.name}>
                  {f.label} ({f.count})
                </option>
              ))}
            </select>
            <input
              className={cn(inputCls, 'max-w-[260px]')}
              placeholder="Search messages..."
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void loadMessages(folder, search);
              }}
            />
            <button type="button" className={btn('default', 'sm')} onClick={() => void loadMessages(folder, search)}>
              <RefreshCw size={13} />
            </button>
            <span className="text-xs text-dim">{total} messages</span>
          </div>

          <div className="grid grid-cols-[340px_1fr] max-[900px]:grid-cols-1 gap-3.5 items-start">
            <div className={cn(cardCls, 'min-h-[420px] overflow-hidden')}>
              <div className="max-h-[70vh] overflow-y-auto">
                {messages.length === 0 ? (
                  <Empty>No messages.</Empty>
                ) : (
                  messages.map((m) => (
                    <button
                      key={m.uid}
                      type="button"
                      onClick={() => void openMessage(m.uid)}
                      className={cn(
                        'block w-full text-left px-3 py-2.5 border-0 border-b border-white/5 bg-transparent text-ink hover:bg-white/[0.03] cursor-pointer',
                        activeMsg && Number(activeMsg.uid) === m.uid && 'bg-accent/10',
                      )}
                    >
                      <div className="flex justify-between gap-2 text-[13px] font-semibold">
                        <span className="truncate">{m.from_name || m.from_addr || '(unknown)'}</span>
                        <span className="text-[11px] text-dim font-normal whitespace-nowrap">{fmtDate(m.date)}</span>
                      </div>
                      <div className="text-[12.5px] text-muted truncate">{m.subject || '(no subject)'}</div>
                    </button>
                  ))
                )}
              </div>
            </div>

            <article className={cn(cardCls, 'min-h-[420px] p-4')}>
              {activeMsg ? (
                <div>
                  <h2 className="text-[17px] font-bold">{activeMsg.subject || '(no subject)'}</h2>
                  <div className="text-[12.5px] text-muted mt-1.5">
                    From: {activeMsg.from_addr} · {fmtDate(activeMsg.date)}
                  </div>
                  <div className="mt-3">
                    {activeMsg.body_html ? (
                      <iframe
                        sandbox="allow-popups allow-popups-to-escape-sandbox"
                        srcDoc={activeMsg.body_html}
                        title="message body"
                        className="w-full min-h-[320px] border-0 bg-white rounded-lg"
                      />
                    ) : (
                      <pre className="whitespace-pre-wrap break-words font-mono text-[12.5px]">{activeMsg.body_text}</pre>
                    )}
                  </div>
                  <div className="mt-3">
                    <button type="button" className={btn('danger', 'sm')} onClick={deleteActive}>
                      Delete message
                    </button>
                  </div>
                </div>
              ) : (
                <Empty>
                  <Mail size={20} className="mx-auto mb-2 opacity-60" />
                  Pick a message.
                </Empty>
              )}
            </article>
          </div>
        </div>
      )}

      <EmailReader msg={activeMsg} onClose={() => setActiveMsg(null)} onDelete={deleteActive} />
    </div>
  );
}
