import { useCallback, useEffect, useState } from 'react';
import { Plus, RefreshCw, Pencil, Trash2 } from 'lucide-react';
import { Empty, Modal, ModalClose, useToast } from '../../components/ui';
import { api, qs } from '../../lib/api';
import type { User } from '../../lib/types';
import { btn, fieldCls, inputCls, tableWrapCls, thCls, tdCls } from '../../lib/ui';
import { cn, fmtDate } from '../../lib/utils';

const PER_PAGE = 25;

interface UserForm {
  id?: number;
  username: string;
  name: string;
  email: string;
  role: string;
  password: string;
  daily_quota: string;
  is_active: boolean;
  unlimited: boolean;
  reset_quota: boolean;
}

function emptyForm(): UserForm {
  return {
    username: '',
    name: '',
    email: '',
    role: 'user',
    password: '',
    daily_quota: '',
    is_active: true,
    unlimited: false,
    reset_quota: false,
  };
}

export default function UsersTab() {
  const { toast } = useToast();
  const [draft, setDraft] = useState({ q: '', role: '' });
  const [filters, setFilters] = useState({ q: '', role: '' });
  const [page, setPage] = useState(1);
  const [users, setUsers] = useState<User[]>([]);
  const [total, setTotal] = useState(0);
  const [form, setForm] = useState<UserForm | null>(null);

  const load = useCallback(
    async (p: number, f: typeof filters) => {
      try {
        const d = await api<{ users: User[]; total: number }>(
          '/admin/users' + qs({ page: p, per_page: PER_PAGE, q: f.q.trim(), role: f.role }),
        );
        setUsers(d.users || []);
        setTotal(d.total || 0);
      } catch (err) {
        toast(err instanceof Error ? err.message : 'Failed to load users', 'err');
      }
    },
    [toast],
  );

  useEffect(() => {
    void load(page, filters);
  }, [page, filters, load]);

  const apply = () => {
    setPage(1);
    setFilters({ ...draft });
  };

  const editUser = (u: User) => {
    setForm({
      id: u.id,
      username: u.username,
      name: u.name || '',
      email: u.email || '',
      role: u.role,
      password: '',
      daily_quota: String(u.daily_quota ?? ''),
      is_active: u.is_active,
      unlimited: u.unlimited,
      reset_quota: false,
    });
  };

  const saveUser = async () => {
    if (!form) return;
    const isEdit = !!form.id;
    const body: Record<string, unknown> = {
      username: form.username.trim(),
      name: form.name.trim(),
      email: form.email.trim(),
      role: form.role,
    };
    if (form.password) body.password = form.password;
    if (form.daily_quota.trim() !== '') body.daily_quota = Number(form.daily_quota);
    if (isEdit) {
      body.is_active = form.is_active;
      body.unlimited = form.unlimited;
      if (form.reset_quota) body.reset_quota = true;
    }
    try {
      if (isEdit) await api('/admin/users/' + form.id, { method: 'PATCH', body });
      else await api('/admin/users', { method: 'POST', body });
      setForm(null);
      toast(isEdit ? 'User saved' : 'User created', 'ok');
      void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to save', 'err');
    }
  };

  const deleteUser = async (u: User) => {
    if (!window.confirm(`Delete user "${u.username}"?`)) return;
    try {
      await api('/admin/users/' + u.id, { method: 'DELETE' });
      toast('User deleted', 'ok');
      if (users.length === 1 && page > 1) setPage(page - 1);
      else void load(page, filters);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Failed to delete', 'err');
    }
  };

  const pages = Math.max(1, Math.ceil(total / PER_PAGE));
  const isEdit = !!form?.id;

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2.5 my-3">
        <input
          className={cn(inputCls, 'max-w-[240px]')}
          placeholder="Search username / name / email"
          value={draft.q}
          onChange={(e) => setDraft({ ...draft, q: e.target.value })}
          onKeyDown={(e) => {
            if (e.key === 'Enter') apply();
          }}
        />
        <select
          className={cn(inputCls, 'max-w-[150px]')}
          value={draft.role}
          onChange={(e) => setDraft({ ...draft, role: e.target.value })}
        >
          <option value="">All roles</option>
          <option value="admin">admin</option>
          <option value="user">user</option>
        </select>
        <button type="button" className={btn('default', 'sm')} onClick={apply}>
          <RefreshCw size={13} /> Apply
        </button>
        <button type="button" className={btn('primary', 'sm')} onClick={() => setForm(emptyForm())}>
          <Plus size={14} /> New user
        </button>
        <span className="text-xs text-dim">{total} users</span>
      </div>

      <div className="md:hidden flex flex-col gap-2">
        {users.length === 0 ? (
          <Empty>No users.</Empty>
        ) : (
          users.map((u) => (
            <div key={u.id} className="rounded-xl border border-line bg-panel p-3">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="font-mono text-[12.5px] break-all">{u.username}</div>
                  <div className="text-[11.5px] text-dim mt-0.5 break-all">
                    {u.name || '-'} · quota {u.unlimited ? '∞' : `${u.quota_used_today}/${u.daily_quota}`}
                  </div>
                </div>
                <div className="flex items-center gap-1.5 shrink-0">
                  <span
                    className={cn(
                      'inline-flex px-2 py-0.5 rounded-full border text-[11px] font-bold uppercase',
                      u.role === 'admin'
                        ? 'border-accent/25 bg-accent/15 text-accent2'
                        : 'border-line2 bg-white/5 text-muted',
                    )}
                  >
                    {u.role}
                  </span>
                  <span
                    className={cn(
                      'inline-flex px-2 py-0.5 rounded-full border text-[11px] font-bold uppercase',
                      u.is_active ? 'border-ok/30 bg-ok/10 text-ok' : 'border-bad/30 bg-bad/10 text-bad',
                    )}
                  >
                    {u.is_active ? 'active' : 'suspended'}
                  </span>
                </div>
              </div>
              <div className="mt-1.5 text-[11.5px] text-dim">Last login {fmtDate(u.last_login_at)}</div>
              <div className="grid grid-cols-2 gap-1.5 mt-2.5">
                <button type="button" className={cn(btn('default', 'sm'), 'w-full')} onClick={() => editUser(u)}>
                  <Pencil size={12} /> Edit
                </button>
                <button type="button" className={cn(btn('danger', 'sm'), 'w-full')} onClick={() => deleteUser(u)}>
                  <Trash2 size={12} /> Delete
                </button>
              </div>
            </div>
          ))
        )}
      </div>

      <div className={cn('hidden md:block', tableWrapCls)}>
        <table className="w-full border-collapse text-[12.5px]">
          <thead>
            <tr>
              <th className={thCls}>Username</th>
              <th className={thCls}>Name</th>
              <th className={thCls}>Role</th>
              <th className={thCls}>Status</th>
              <th className={thCls}>Quota</th>
              <th className={thCls}>Last login</th>
              <th className={thCls} />
            </tr>
          </thead>
          <tbody>
            {users.length === 0 ? (
              <tr>
                <td colSpan={7}>
                  <Empty>No users.</Empty>
                </td>
              </tr>
            ) : (
              users.map((u) => (
                <tr key={u.id}>
                  <td className={cn(tdCls, 'font-mono')}>{u.username}</td>
                  <td className={tdCls}>{u.name || '-'}</td>
                  <td className={tdCls}>
                    <span
                      className={cn(
                        'inline-flex px-2 py-0.5 rounded-full border text-[11px] font-bold uppercase',
                        u.role === 'admin'
                          ? 'border-accent/25 bg-accent/15 text-accent2'
                          : 'border-line2 bg-white/5 text-muted',
                      )}
                    >
                      {u.role}
                    </span>
                  </td>
                  <td className={tdCls}>
                    <span
                      className={cn(
                        'inline-flex px-2 py-0.5 rounded-full border text-[11px] font-bold uppercase',
                        u.is_active ? 'border-ok/30 bg-ok/10 text-ok' : 'border-bad/30 bg-bad/10 text-bad',
                      )}
                    >
                      {u.is_active ? 'active' : 'suspended'}
                    </span>
                  </td>
                  <td className={tdCls}>{u.unlimited ? '∞' : `${u.quota_used_today}/${u.daily_quota}`}</td>
                  <td className={cn(tdCls, 'text-dim')}>{fmtDate(u.last_login_at)}</td>
                  <td className={cn(tdCls, 'whitespace-nowrap')}>
                    <div className="flex items-center gap-1.5">
                      <button type="button" className={btn('default', 'sm')} onClick={() => editUser(u)}>
                        <Pencil size={12} /> Edit
                      </button>
                      <button type="button" className={btn('danger', 'sm')} onClick={() => deleteUser(u)}>
                        <Trash2 size={12} /> Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      <div className="flex items-center justify-between mt-3 text-[12.5px] text-muted">
        <button type="button" className={btn('default', 'sm')} disabled={page <= 1} onClick={() => setPage(page - 1)}>
          ← Prev
        </button>
        <span>
          Page {page} / {pages}
        </span>
        <button type="button" className={btn('default', 'sm')} disabled={page >= pages} onClick={() => setPage(page + 1)}>
          Next →
        </button>
      </div>

      {form && (
        <Modal onClose={() => setForm(null)}>
          <div className="flex items-center justify-between mb-3">
            <h3 className="text-[17px] font-bold">{isEdit ? 'Edit user' : 'New user'}</h3>
            <ModalClose onClose={() => setForm(null)} />
          </div>
          <div className="flex flex-col gap-3">
            <div className="grid grid-cols-2 max-[520px]:grid-cols-1 gap-2.5">
              <label className={fieldCls}>
                Username
                <input
                  className={inputCls}
                  value={form.username}
                  onChange={(e) => setForm({ ...form, username: e.target.value })}
                />
              </label>
              <label className={fieldCls}>
                Name
                <input className={inputCls} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
              </label>
              <label className={fieldCls}>
                Email
                <input className={inputCls} value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} />
              </label>
              <label className={fieldCls}>
                Role
                <select className={inputCls} value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })}>
                  <option value="user">user</option>
                  <option value="admin">admin</option>
                </select>
              </label>
              <label className={fieldCls}>
                Password {isEdit ? '(leave blank to keep)' : ''}
                <input
                  className={inputCls}
                  type="password"
                  autoComplete="new-password"
                  value={form.password}
                  onChange={(e) => setForm({ ...form, password: e.target.value })}
                />
              </label>
              <label className={fieldCls}>
                Daily quota
                <input
                  className={inputCls}
                  type="number"
                  min={0}
                  placeholder="default"
                  value={form.daily_quota}
                  onChange={(e) => setForm({ ...form, daily_quota: e.target.value })}
                />
              </label>
            </div>
            {isEdit && (
              <div className="flex flex-wrap items-center gap-4 text-[13px] text-muted">
                <label className="inline-flex items-center gap-2">
                  <input type="checkbox" checked={form.is_active} onChange={(e) => setForm({ ...form, is_active: e.target.checked })} /> Active
                </label>
                <label className="inline-flex items-center gap-2">
                  <input type="checkbox" checked={form.unlimited} onChange={(e) => setForm({ ...form, unlimited: e.target.checked })} /> Unlimited
                </label>
                <label className="inline-flex items-center gap-2">
                  <input type="checkbox" checked={form.reset_quota} onChange={(e) => setForm({ ...form, reset_quota: e.target.checked })} /> Reset today's quota
                </label>
              </div>
            )}
            <div className="flex justify-end gap-2 mt-1">
              <button type="button" className={btn('ghost')} onClick={() => setForm(null)}>
                Cancel
              </button>
              <button type="button" className={btn('primary')} onClick={saveUser}>
                {isEdit ? 'Save' : 'Create user'}
              </button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}
