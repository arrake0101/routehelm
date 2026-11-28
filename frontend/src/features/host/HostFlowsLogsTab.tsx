import { BotIcon, CopyIcon, ExternalLinkIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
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
  refundTicketLocale: string;
  onAskAgent: (payload: { hostIds: string[]; prompt: string }) => void;
  onOpenWorkflowRun?: (workflowId: string, runId: string, hostId: string) => void;
}

export function HostFlowsLogsTab({
  host,
  locale,
  refundTicketLocale,
  onAskAgent,
  onOpenWorkflowRun,
}: HostFlowsLogsTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [runs, setRuns] = useState<HostWorkflowRunRecord[]>([]);
  const [logs, setLogs] = useState<HostLogRecord[]>([]);

  useEffect(() => {
    let cancelled = false;
    void Promise.all([HostsApi.listWorkflowRuns(host.id, 50), HostsApi.listLogs(host.id, 100)]).then(
      ([r, l]) => {
        if (cancelled) return;
        setRuns(r);
        setLogs(l);
      },
    );
    return () => {
      cancelled = true;
    };
  }, [host.id, host.updatedAt]);

  const handleCopyRefund = async () => {
    const ev = await HostsApi.refundEvidence(host.id, refundTicketLocale || 'en-US', '');
    try {
      await navigator.clipboard?.writeText(ev.plainText);
    } catch {
      // ignore headless clipboard errors
    }
  };

  return (
    <div className="flex flex-col gap-3 p-3.5" data-testid="host-logs-tab">
      <Card>
        <CardHeader>
          <CardTitle>{t('host.logs.runsTitle')}</CardTitle>
          <Badge variant="neutral" className="mono">
            {runs.length}
          </Badge>
        </CardHeader>
        <CardContent>
          {runs.length === 0 ? (
            <div className="py-4 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('host.logs.emptyRuns')}
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('host.logs.colWorkflow')}</TableHead>
                  <TableHead>{t('host.logs.colStatus')}</TableHead>
                  <TableHead>{t('host.logs.colZeroWrite')}</TableHead>
                  <TableHead>{t('host.logs.colSummary')}</TableHead>
                  <TableHead>{t('host.logs.colActions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {runs.map((run) => (
                  <TableRow key={run.id}>
                    <TableCell className="font-medium">{run.workflowName}</TableCell>
                    <TableCell>
                      <Badge variant={run.status === 'passed' ? 'success' : 'danger'}>
                        {run.status}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <Badge variant={run.zeroWrite ? 'success' : 'warning'}>
                        {run.zeroWrite ? t('host.overview.zeroWriteClean') : t('host.overview.zeroWriteMutated')}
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
                        <Button
                          size="xs"
                          variant="outline"
                          aria-label={t('host.overview.copyEn')}
                          onClick={() => void handleCopyRefund()}
                        >
                          <CopyIcon className="h-3 w-3" />
                        </Button>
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
          {logs.length === 0 ? (
            <div className="py-4 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('host.logs.emptyLogs')}
            </div>
          ) : (
            <div className="rh-term" role="log" aria-label={`Redacted logs for ${host.name}`}>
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
