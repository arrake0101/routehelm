import { BotIcon, ExternalLinkIcon, Loader2, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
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
  FlowApi,
  HostsApi,
  LogsApi,
  type FlowRunRecord,
  type HostLogRecord,
  type HostRecord,
} from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

const TERMINAL_OR_CHOICE_EVENTS = new Set([
  'flow:run_finished',
  'flow:choice_required',
  'flow:rescue_required',
  'flow:canary_paused',
]);

const TERMINAL_OR_CHOICE_STATUSES = new Set([
  'passed',
  'succeeded',
  'failed',
  'partial',
  'degraded',
  'needs_rescue',
  'waiting_choice',
  'waiting_gate',
  'waiting_hitl',
  'aborted',
  'canceled',
  'cancelled',
  'rolled_back',
  'interrupted',
  'error',
  'circuit_broken',
]);

export interface HostFlowsLogsTabProps {
  host: HostRecord;
  locale: string;
  onAskAgent: (payload: { hostIds: string[]; prompt: string }) => void;
  onOpenWorkflowRun?: (slug: string, runId: string, hostId: string) => void;
}

export function HostFlowsLogsTab({
  host,
  locale,
  onAskAgent,
  onOpenWorkflowRun,
}: HostFlowsLogsTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [runs, setRuns] = useState<FlowRunRecord[]>([]);
  const [logs, setLogs] = useState<HostLogRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState('');
  const requestSeqRef = useRef(0);
  const prevHostIdRef = useRef(host.id);

  const loadHostData = useCallback(async (hostId: string, resetState: boolean) => {
    const seq = ++requestSeqRef.current;
    if (resetState) {
      setRuns([]);
      setLogs([]);
      setErrorMsg('');
      setLoading(true);
    }
    try {
      const [r, l] = await Promise.all([
        FlowApi.listHostRuns(hostId, 50),
        HostsApi.listLogs(hostId, 100),
      ]);
      if (seq !== requestSeqRef.current) return;
      setRuns(r);
      setLogs(l);
      setErrorMsg('');
    } catch (err) {
      if (seq !== requestSeqRef.current) return;
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      if (seq === requestSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    const hostChanged = prevHostIdRef.current !== host.id;
    prevHostIdRef.current = host.id;
    void loadHostData(host.id, hostChanged || requestSeqRef.current === 0);
    return () => {
      requestSeqRef.current += 1;
    };
  }, [host.id, host.updatedAt, loadHostData]);

  useEffect(() => {
    let timer: number | null = null;
    const unrelatedRunIds = new Set<string>();

    const scheduleRefresh = () => {
      if (timer !== null) {
        window.clearTimeout(timer);
      }
      timer = window.setTimeout(() => {
        timer = null;
        void loadHostData(host.id, false);
      }, 150);
    };

    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (ev !== 'flow:run' || !data || typeof data !== 'object') return;
        const rec = data as Record<string, unknown>;
        const evKind =
          typeof rec.event === 'string'
            ? rec.event
            : typeof rec.eventType === 'string'
              ? rec.eventType
              : '';
        const runId = typeof rec.runId === 'string' ? rec.runId : '';
        const status = typeof rec.status === 'string' ? rec.status.toLowerCase() : '';
        const hostIds = Array.isArray(rec.hostIds)
          ? rec.hostIds.filter((id): id is string => typeof id === 'string')
          : null;
        const singleHostId = typeof rec.hostId === 'string' ? rec.hostId : '';

        if (evKind === 'flow:run_started' && runId) {
          if (hostIds && !hostIds.includes(host.id)) {
            unrelatedRunIds.add(runId);
          }
          return;
        }

        const isTerminalOrChoice =
          TERMINAL_OR_CHOICE_EVENTS.has(evKind) || TERMINAL_OR_CHOICE_STATUSES.has(status);
        if (!isTerminalOrChoice) return;

        if (hostIds !== null) {
          if (!hostIds.includes(host.id)) return;
        } else if (singleHostId) {
          if (singleHostId !== host.id) return;
        } else if (runId && unrelatedRunIds.has(runId)) {
          unrelatedRunIds.delete(runId);
          return;
        }
        if (runId) {
          unrelatedRunIds.delete(runId);
        }
        scheduleRefresh();
      },
      { events: ['flow:run'] },
    );

    return () => {
      if (timer !== null) {
        window.clearTimeout(timer);
      }
      unsub();
    };
  }, [host.id, loadHostData]);

  const runStatusBadge = (status: string): 'success' | 'warning' | 'danger' | 'neutral' => {
    if (status === 'passed' || status === 'succeeded') return 'success';
    if (
      status === 'partial' ||
      status === 'degraded' ||
      status === 'running' ||
      status === 'waiting_choice' ||
      status === 'waiting_gate' ||
      status === 'waiting_hitl' ||
      status === 'paused' ||
      status === 'pending'
    ) {
      return 'warning';
    }
    if (
      status === 'failed' ||
      status === 'needs_rescue' ||
      status === 'aborted' ||
      status === 'canceled' ||
      status === 'cancelled' ||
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
                {runs.map((run) => {
                  const displayName = run.flowName || run.slug;
                  return (
                    <TableRow key={run.id}>
                      <TableCell className="font-medium">{displayName}</TableCell>
                      <TableCell>
                        <Badge variant={runStatusBadge(run.status)}>
                          {(() => {
                            const key = `host.logs.runStatus.${run.status}`;
                            const resolved = t(key);
                            if (resolved !== key) return resolved;
                            const flowKey = `flow.run.status.${run.status}`;
                            const flowResolved = t(flowKey);
                            return flowResolved === flowKey ? run.status : flowResolved;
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
                              aria-label={`${t('workflow.action.openReplay')} ${displayName}`}
                              data-testid={`host-run-open-${run.id}`}
                              onClick={() => onOpenWorkflowRun(run.slug, run.id, host.id)}
                            >
                              <ExternalLinkIcon className="h-3 w-3" />
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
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
