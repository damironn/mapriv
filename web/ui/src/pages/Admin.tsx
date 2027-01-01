import { useEffect, useRef, useState, type FormEvent } from 'react';
import { LogOut } from 'lucide-react';
import { Topbar, useToast, Empty } from '../components/ui';
import { api } from '../lib/api';
import type { User } from '../lib/types';
import { btn, cardCls, inputCls } from '../lib/ui';
import { cn } from '../lib/utils';
import CheckerTab from './admin/CheckerTab';
import AccountsTab from './admin/AccountsTab';
import LinksTab from './admin/LinksTab';
import MailboxTab from './admin/MailboxTab';
import UsersTab from './admin/UsersTab';
import SettingsTab from './admin/SettingsTab';
import JobsTab from './admin/JobsTab';
import FilterTab from './admin/FilterTab';

type Tab = 'checker' | 'accounts' | 'links' | 'mailbox' | 'filter' | 'users' | 'settings' | 'jobs';

const TABS: Array<[Tab, string]> = [
  ['checker', 'Checker'],
  ['accounts', 'Accounts'],
  ['links', 'Links'],
  ['mailbox', 'Mailbox'],
  ['filter', 'Filter'],
  ['users', 'Users'],
  ['settings', 'Settings'],
  ['jobs', 'Jobs'],
];

interface LoginReq {
  email: string;
  pass: string;
  id: number;
}

export default function Admin() {
  const { toast } = useToast();

  useEffect(() => {
    document.title = 'Mapriv · Admin';
  }, []);
  const [user, setUser] = useState<User | null>(null);
  const [booting, setBooting] = useState(true);
  const [tab, setTab] = useState<Tab>('checker');
  const [loginReq, setLoginReq] = useState<LoginReq | null>(null);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [loginErr, setLoginErr] = useState('');
  const reqCounter = useRef(0);

  useEffect(() => {
    let cancelled = false;
    api<{ user: User }>('/auth/me')
      .then((d) => {
        if (!cancelled) setUser(d.user);
      })
      .catch(() => {
        if (!cancelled) setUser(null);
      })
      .finally(() => {
        if (!cancelled) setBooting(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const submitLogin = async (e: FormEvent) => {
    e.preventDefault();
    setLoginErr('');
    try {
      const d = await api<{ user: User }>('/auth/login', { method: 'POST', body: { username, password } });
      setUser(d.user);
      setPassword('');
      setTab('checker');
    } catch (err) {
      setLoginErr(err instanceof Error ? err.message : 'Login failed');
    }
  };

  const logout = async () => {
    try {
      await api('/auth/logout', { method: 'POST', body: {} });
    } catch {
      /* ignore */
    }
    setUser(null);
    setLoginReq(null);
  };

  const openInbox = (email: string, pass: string) => {
    reqCounter.current += 1;
    setLoginReq({ email, pass, id: reqCounter.current });
    setTab('mailbox');
  };

  return (
    <div className="min-h-screen">
      <Topbar
        badgeText="admin"
        right={
          <>
            <a href="/" className={btn('ghost', 'sm')}>
              Free mail
            </a>
            <a href="/docs" target="_blank" rel="noopener" className={btn('ghost', 'sm')}>
              Docs
            </a>
            {user && (
              <>
                <span className="hidden sm:inline text-xs text-dim">
                  {user.username}
                  {user.role === 'admin' ? ' · admin' : ''}
                </span>
                <button type="button" className={btn('default', 'sm')} onClick={logout}>
                  <LogOut size={13} /> Logout
                </button>
              </>
            )}
          </>
        }
      />

      {booting ? (
        <Empty>Loading...</Empty>
      ) : !user ? (
        <div className="flex items-center justify-center min-h-[calc(100vh-160px)] p-4 sm:p-5">
          <form onSubmit={submitLogin} className={cn(cardCls, 'w-full max-w-[380px] p-4 flex flex-col gap-3')}>
            <div>
              <h1 className="text-[22px] font-bold">Admin sign in</h1>
              <p className="text-muted text-[13px] mt-1">Sign in to manage the checker.</p>
            </div>
            <label className="flex flex-col gap-1.5 text-xs font-semibold text-muted">
              Username
              <input
                className={inputCls}
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                required
              />
            </label>
            <label className="flex flex-col gap-1.5 text-xs font-semibold text-muted">
              Password
              <input
                className={inputCls}
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
            </label>
            <div className="text-bad text-[12.5px] min-h-[18px]">{loginErr}</div>
            <button type="submit" className={btn('primary')}>
              Sign in
            </button>
          </form>
        </div>
      ) : (
        <>
          <nav className="flex flex-wrap gap-x-1 px-2 sm:px-5 border-b border-line bg-bg/60 sticky top-[48px] sm:top-[49px] z-10 backdrop-blur-md">
            {TABS.map(([key, label]) => (
              <button
                key={key}
                type="button"
                onClick={() => setTab(key)}
                className={cn(
                  'px-2.5 sm:px-3.5 py-2.5 sm:py-3 bg-transparent border-0 border-b-2 text-[12.5px] sm:text-[13px] font-semibold cursor-pointer whitespace-nowrap',
                  tab === key ? 'text-ink border-accent' : 'text-muted border-transparent hover:text-ink',
                )}
              >
                {label}
              </button>
            ))}
          </nav>

          <main className="max-w-[1200px] mx-auto px-3.5 sm:px-5 pt-2 pb-16">
            {tab === 'checker' && <CheckerTab onOpenInbox={openInbox} />}
            {tab === 'accounts' && <AccountsTab onOpenInbox={openInbox} />}
            {tab === 'links' && <LinksTab />}
            {tab === 'mailbox' && <MailboxTab loginRequest={loginReq} />}
            {tab === 'filter' && <FilterTab />}
            {tab === 'users' && <UsersTab />}
            {tab === 'settings' && <SettingsTab />}
            {tab === 'jobs' && <JobsTab />}
          </main>
        </>
      )}
    </div>
  );
}
