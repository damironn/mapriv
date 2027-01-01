// Shared API types (mirror of the Go handlers).

export interface User {
  id: number;
  username: string;
  name: string;
  email: string;
  role: string;
  is_admin: boolean;
  is_active: boolean;
  unlimited: boolean;
  daily_quota?: number;
  quota_used_today?: number;
  quota_remaining?: number | null;
  created_at?: string;
  last_login_at?: string;
}

export interface ValidRow {
  id: number;
  email: string;
  password: string;
  status: string;
  server: string;
  message_count: number;
  keyword_found: boolean;
  total_keyword: number;
  match: string;
  error: string;
  is_public: boolean;
  slug: string;
  saved?: boolean;
  timestamp: string;
}

export interface CheckerStatus {
  running: boolean;
  job_id: number;
  total: number;
  valid_count: number;
  invalid_count: number;
  valid_with_keyword: number;
  valid_no_keyword: number;
  total_checked: number;
  valid_emails: ValidRow[];
}

export interface Account {
  id: number;
  email: string;
  password: string;
  server: string;
  host: string;
  port: number;
  status: string;
  message_count: number;
  keyword_found: boolean;
  total_keyword: number;
  match: string;
  error: string;
  job_id: number;
  is_public: boolean;
  slug: string;
  in_use: boolean;
  retired: boolean;
  use_count: number;
  leased_at: string;
  lease_expires_at: string;
  first_checked_at: string;
  last_checked_at: string;
}

export interface AccessLink {
  token: string;
  url: string;
  account_id: number;
  email: string;
  created_at: string;
  last_used_at: string;
  expires_at: string;
  expires_in: number;
  only_meta: boolean;
}

export interface Job {
  id: number;
  status: string;
  total: number;
  valid: number;
  invalid: number;
  valid_with_keyword: number;
  valid_no_keyword: number;
  keywords: string;
  started_at: string;
  finished_at: string | null;
}

export interface SettingItem {
  key: string;
  type: 'int' | 'bool';
  value: number | boolean | null;
  min?: number;
  max?: number;
}

export interface AppStats {
  users: { total: number; active: number; admins: number; unlimited: number };
  jobs: { last_24h: number; last_7d: number; total: number };
  checks: { valid_total: number; invalid_total: number; checked_total: number };
}

export interface Envelope {
  uid: number;
  subject: string;
  from_name: string;
  from_addr: string;
  to: string;
  date: string;
  size: number;
  unread: boolean;
  flags: string;
  message_id: string;
}

export interface Address {
  name?: string;
  addr: string;
}

export interface Attachment {
  filename: string;
  content_type: string;
  size: number;
}

export interface MessageDetail {
  uid: number | string;
  subject: string;
  from_name: string;
  from_addr: string;
  to: Address[];
  cc?: Address[];
  date: string;
  date_raw?: string;
  body_text: string;
  body_html: string;
  attachments: Attachment[] | null;
  otp?: string;
  codes?: string[];
  links?: string[];
  flags?: string;
}

export interface Folder {
  name: string;
  slug: string;
  label: string;
  count: number;
}

export interface PublicSession {
  token: string;
  email: string;
  expires_at: string;
  expires_in: number;
  available: number;
  only_meta?: boolean;
  endpoints: Record<string, string>;
}

export interface PublicStats {
  pool: { total: number; available: number; in_use: number };
  claimed: number;
  jobs: number;
  checks: { valid: number; invalid: number; total: number };
  uptime_s: number;
  require_key?: boolean;
}
