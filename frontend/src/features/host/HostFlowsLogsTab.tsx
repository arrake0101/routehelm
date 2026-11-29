import { BotIcon, ExternalLinkIcon, Loader2, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui';
import {
  HostsApi,
  type HostLogRecord,
  type HostRecord,
  type HostWorkflowRunRecord,
} from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface HostFlowsLogsTabProps {
  host: HostRecord;
  locale: string;
  onAskAgent: (payload: { hostIds: string[]; prompt: string }) => void;
  onOpenWorkflowRun?: (workflowId: string, runId: string, hostId: string) => void;
}

export function HostFlowsLogsTab({
  host,
  locale,
  onAskAgent,
  onOpenWorkflowRun,
}: HostFlowsLogsTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [runs, setRuns] = useState<HostWorkflowRunRecord[]>([]);
  const [logs, setLogs] = useState<HostLogRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState('');

  useEffect(() => {
    let cancelled = false;
    setRuns([]);
    setLogs([]);
    setErrorMsg('');
    setLoading(true);
    void Promise.all([HostsApi.listWorkflowRuns(host.id, 50), HostsApi.listLogs(host.id, 100)])
      .then(([r, l]) => {
        if (cancelled) return;
        setRuns(r);
        setLogs(l);
      })
      .catch((err) => {
        if (cancelled) return;
        setErrorMsg(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [host.id, host.updatedAt]);

  const runStatusBadge = (status: string): 'success' | 'warning' | 'danger' | 'neutral' => {
    if (status === 'passed' || status === 'succeeded') return 'success';
    if (
      status === 'partial' ||
      status === 'running' ||
      status === 'waiting_gate' ||
      status === 'waiting_hitl' ||
      status === 'paused' ||
      status === 'pending'
    ) {
      return 'warning';
    }
    if (
      status === 'failed' ||
      status === 'aborted' ||
      status === 'circuit_broken' ||
      status === 'rolled_back' ||
      status === 'interrupted' ||
      status === 'error'
    ) {
      return 'danger';
    }
    return 'neutral';
  };

  return (
    <div className="flex flex-col gap-3 p-3.5" data-testid="host-logs-tab">
      {errorMsg && (
        <Alert variant="danger" data-testid="host-logs-error-alert">
          <span className="min-w-0 flex-1">{errorMsg}</span>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setErrorMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}

      <Card>
        <CardHeader>
          <CardTitle>{t('host.logs.runsTitle')}</CardTitle>
          <Badge variant="neutral" className="mono">
            {runs.length}
          </Badge>
        </CardHeader>
        <CardContent>
          {loading && runs.length === 0 ? (
            <div className="flex items-center justify-center gap-1.5 py-4 text-[12px] text-[var(--rh-text-muted)]">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              <span>{t('host.logs.loading')}</span>
            </div>
          ) : runs.length === 0 ? (
            <div className="py-4 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('host.logs.emptyRuns')}
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('host.logs.colWorkflow')}</TableHead>
                  <TableHead>{t('host.logs.colStatus')}</TableHead>
                  <TableHead>{t('host.logs.colSummary')}</TableHead>
                  <TableHead>{t('host.logs.colActions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {runs.map((run) => (
                  <TableRow key={run.id}>
                    <TableCell className="font-medium">{run.workflowName}</TableCell>
                    <TableCell>
                      <Badge variant={runStatusBadge(run.status)}>
                        {(() => {
                          const key = `host.logs.runStatus.${run.status}`;
                          const resolved = t(key);
                          return resolved === key ? run.status : resolved;
                        })()}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-[11.5px] text-[var(--rh-text-secondary)]">
                      {run.summary}
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-1">
                        {onOpenWorkflowRun && (
                          <Button
                            size="xs"
                            variant="outline"
                            aria-label={`${t('workflow.action.openReplay')} ${run.workflowName}`}
                            data-testid={`host-run-open-${run.id}`}
                            onClick={() =>
                              onOpenWorkflowRun(run.workflowId, run.workflowRunId || run.id, host.id)
                            }
                          >
                            <ExternalLinkIcon className="h-3 w-3" />
                          </Button>
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('host.logs.streamTitle')}</CardTitle>
          <Button
            size="xs"
            variant="agent"
            aria-label={t('host.ssh.sendToAgent')}
            onClick={() => {
              const snippet = logs
                .slice(0, 10)
                .map((l) => `[${l.level}] ${l.source}: ${l.message}`)
                .join('\n');
              onAskAgent({
                hostIds: [host.id],
                prompt: `@${host.name} host logs:\n${snippet}`,
              });
            }}
          >
            <BotIcon className="h-3 w-3" />
            <span>{t('host.ssh.sendToAgent')}</span>
          </Button>
        </CardHeader>
        <CardContent>
          {loading && logs.length === 0 ? (
            <div className="flex items-center justify-center gap-1.5 py-4 text-[12px] text-[var(--rh-text-muted)]">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              <span>{t('host.logs.loading')}</span>
            </div>
          ) : logs.length === 0 ? (
            <div className="py-4 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('host.logs.emptyLogs')}
            </div>
          ) : (
            <div
              className="rh-term"
              role="log"
              aria-label={t('host.logs.streamAria', { name: host.name })}
            >
              <pre>
                {logs
                  .map((l) =>
                    stripCjkInMono(`${l.createdAt.slice(11, 19)} [${l.level}] ${l.source}: ${l.message}`),
                  )
                  .join('\n')}
              </pre>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
