import { useEffect, useState } from 'react';
import { Empty, useToast } from '../../components/ui';
import { api } from '../../lib/api';
import type { Job } from '../../lib/types';
import { tableWrapCls, thCls, tdCls } from '../../lib/ui';
import { cn, fmtDate } from '../../lib/utils';

export default function JobsTab() {
  const { toast } = useToast();
  const [jobs, setJobs] = useState<Job[]>([]);

  useEffect(() => {
    api<{ jobs: Job[] }>('/jobs')
      .then((d) => setJobs(d.jobs || []))
      .catch((err) => toast(err instanceof Error ? err.message : 'Failed to load jobs', 'err'));
  }, [toast]);

  return (
    <div className="mt-3">
      <div className={tableWrapCls}>
        <table className="w-full border-collapse text-[12.5px]">
          <thead>
            <tr>
              <th className={thCls}>ID</th>
              <th className={thCls}>Status</th>
              <th className={thCls}>Total</th>
              <th className={thCls}>Valid</th>
              <th className={thCls}>Invalid</th>
              <th className={thCls}>Keyword</th>
              <th className={thCls}>Started</th>
              <th className={thCls}>Finished</th>
            </tr>
          </thead>
          <tbody>
            {jobs.length === 0 ? (
              <tr>
                <td colSpan={8}>
                  <Empty>No jobs yet.</Empty>
                </td>
              </tr>
            ) : (
              jobs.map((j) => (
                <tr key={j.id}>
                  <td className={tdCls}>#{j.id}</td>
                  <td className={tdCls}>
                    <span
                      className={cn(
                        'inline-flex px-2 py-0.5 rounded-full border text-[11px] font-bold uppercase',
                        j.status === 'completed' && 'border-ok/30 bg-ok/10 text-ok',
                        j.status === 'running' && 'border-warn/30 bg-warn/10 text-warn',
                        j.status !== 'completed' && j.status !== 'running' && 'border-line2 bg-white/5 text-muted',
                      )}
                    >
                      {j.status}
                    </span>
                  </td>
                  <td className={tdCls}>{j.total}</td>
                  <td className={tdCls}>{j.valid}</td>
                  <td className={tdCls}>{j.invalid}</td>
                  <td className={tdCls}>
                    {j.valid_with_keyword} / {j.valid_no_keyword}
                  </td>
                  <td className={cn(tdCls, 'text-dim')}>{fmtDate(j.started_at)}</td>
                  <td className={cn(tdCls, 'text-dim')}>{fmtDate(j.finished_at)}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
