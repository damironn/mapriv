// Tiny typed fetch wrapper around the Go JSON API.

export class ApiError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

interface ReqOpts {
  method?: string;
  body?: unknown;
  auth?: string; // mailbox Bearer token
  signal?: AbortSignal;
}

export async function api<T>(path: string, opts: ReqOpts = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  const init: RequestInit = {
    method: opts.method || 'GET',
    credentials: 'same-origin',
    headers,
    signal: opts.signal,
  };
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(opts.body);
  }
  if (opts.auth) headers.Authorization = 'Bearer ' + opts.auth;
  const res = await fetch(path, init);
  let data: unknown = null;
  try {
    data = await res.json();
  } catch {
    /* non-json */
  }
  const obj = (data ?? {}) as Record<string, unknown>;
  if (!res.ok || obj.success === false) {
    throw new ApiError(String(obj.error || `HTTP ${res.status}`), res.status);
  }
  return obj as T;
}

export function qs(params: Record<string, string | number | undefined | null>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') p.set(k, String(v));
  }
  const s = p.toString();
  return s ? '?' + s : '';
}
