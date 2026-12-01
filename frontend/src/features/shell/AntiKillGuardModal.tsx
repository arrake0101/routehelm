import type * as React from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  HitlCard,
} from '@/components/ui';
import type { GuardChoice, QuitGuardStatus } from '@/lib/bridge';
import { translate } from '@/lib/i18n';

export interface AntiKillGuardModalProps {
  open: boolean;
  locale: string;
  guardStatus: QuitGuardStatus | null;
  waiting: boolean;
  busy?: boolean;
  error?: string;
  onClose: () => void;
  onChoose: (choice: Exclude<GuardChoice, ''>) => void;
  onCancelWait: () => void;
  onMinimizeToTray?: () => void;
}

export function AntiKillGuardModal({
  open,
  locale,
  guardStatus,
  waiting,
  busy = false,
  error = '',
  onClose,
  onChoose,
  onCancelWait,
  onMinimizeToTray,
}: AntiKillGuardModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const counts = guardStatus?.counts;

  const activeRows: Array<{ id: string; label: string; count: number }> = [];
  if (counts) {
    if (counts.sshSessions > 0) {
      activeRows.push({ id: 'ssh', label: t('core.updater.guardSshLabel'), count: counts.sshSessions });
    }
    if (counts.sftpTransfers > 0) {
      activeRows.push({ id: 'sftp', label: t('core.updater.guardSftpLabel'), count: counts.sftpTransfers });
    }
    if (counts.workflowRuns > 0) {
      activeRows.push({ id: 'workflow', label: t('core.updater.guardWorkflowLabel'), count: counts.workflowRuns });
    }
    if (counts.agentRuns > 0) {
      activeRows.push({ id: 'agent', label: t('core.updater.guardAgentLabel'), count: counts.agentRuns });
    }
    if (counts.pendingHitl > 0) {
      activeRows.push({ id: 'hitl', label: t('core.updater.guardHitlLabel'), count: counts.pendingHitl });
    }
    if (counts.updaterDownloading) {
      activeRows.push({ id: 'dl', label: t('core.updater.guardDownloadingLabel'), count: 1 });
    }
  }

  return (
    <Dialog open={open} onOpenChange={(nextOpen) => !nextOpen && onClose()}>
      <DialogPopup
        data-testid="anti-kill-guard-modal"
        aria-label={t('core.updater.guardTitle')}
        closeLabel={t('core.updater.cancelBtn')}
      >
        <DialogHeader>
          <DialogTitle>{t('core.updater.guardTitle')}</DialogTitle>
          <DialogDescription>{t('core.updater.guardDesc')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3 px-4 py-3">
          <HitlCard tone="warning" className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong className="text-[12.5px] text-[var(--rh-text-primary)]">
                {t('core.updater.guardTitle')}
              </strong>
              <Badge variant="warning" className="mono">
                blocking={counts?.totalBlocking ?? guardStatus?.reasons?.length ?? 0}
              </Badge>
            </div>

            {activeRows.length > 0 && (
              <div className="flex flex-wrap gap-1.5" data-testid="guard-active-counts">
                {activeRows.map((row) => (
                  <Badge key={row.id} variant="neutral">
                    <span>{row.label}</span>
                    <span className="mono ml-1">({row.count})</span>
                  </Badge>
                ))}
              </div>
            )}

            {guardStatus?.reasons && guardStatus.reasons.length > 0 && (
              <ul className="m-0 list-disc pl-4 text-[12px] text-[var(--rh-text-secondary)]">
                {guardStatus.reasons.map((r) => (
                  <li key={r}>{r}</li>
                ))}
              </ul>
            )}
          </HitlCard>

          {waiting && (
            <Alert variant="warning" data-testid="guard-waiting-alert">
              <div className="flex w-full items-center justify-between gap-2">
                <div>
                  <AlertTitle>{t('core.updater.statusWaitingGuard')}</AlertTitle>
                  <AlertDescription>{t('core.updater.guardWaitingHint')}</AlertDescription>
                </div>
                <Button
                  size="xs"
                  variant="outline"
                  aria-label={t('core.updater.guardCancelWaitBtn')}
                  data-testid="guard-cancel-wait-btn"
                  onClick={onCancelWait}
                >
                  {t('core.updater.guardCancelWaitBtn')}
                </Button>
              </div>
            </Alert>
          )}

          {error && (
            <Alert variant="danger" data-testid="guard-error-alert">
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          )}
        </div>

        <DialogFooter className="flex-wrap">
          {onMinimizeToTray && (
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              aria-label={t('core.updater.guardMinimizeTrayBtn')}
              data-testid="guard-minimize-tray-btn"
              onClick={onMinimizeToTray}
            >
              {t('core.updater.guardMinimizeTrayBtn')}
            </Button>
          )}
          <Button
            size="sm"
            variant="danger"
            disabled={busy}
            aria-label={t('core.updater.guardForceBtn')}
            data-testid="guard-force-restart-btn"
            onClick={() => onChoose('force_snapshot_restart')}
          >
            {t('core.updater.guardForceBtn')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={busy}
            aria-label={t('core.updater.guardQuitBtn')}
            data-testid="guard-install-on-quit-btn"
            onClick={() => onChoose('install_on_quit')}
          >
            {t('core.updater.guardQuitBtn')}
          </Button>
          <Button
            size="sm"
            variant="default"
            disabled={busy || waiting}
            aria-label={t('core.updater.guardWaitBtn')}
            data-testid="guard-wait-btn"
            onClick={() => onChoose('wait_completion')}
          >
            {t('core.updater.guardWaitBtn')}
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
