import type * as React from 'react';
import { ConfirmDialog } from '@/components/ui';
import { translate } from '@/lib/i18n';
import type { ForkConfirmTarget } from './agentDrawerHelpers';

export interface AgentForkConfirmDialogProps {
  locale: string;
  target: ForkConfirmTarget | null;
  busy: boolean;
  error: string;
  onDismiss: () => void;
  onConfirm: (sessionId: string, messageId: string) => Promise<void>;
}

export function AgentForkConfirmDialog({
  locale,
  target,
  busy,
  error,
  onDismiss,
  onConfirm,
}: AgentForkConfirmDialogProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  return (
    <ConfirmDialog
      open={Boolean(target)}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !busy) {
          onDismiss();
        }
      }}
      title={t('agent.fork.confirmTitle')}
      description={t('agent.fork.confirmDesc')}
      detail={
        target ? (
          <div
            data-testid="agent-fork-confirm-preview"
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5 text-[12px]"
          >
            {target.preview && (
              <p className="m-0 line-clamp-3 break-words leading-relaxed text-[var(--rh-text-primary)]">
                {target.preview}
              </p>
            )}
            <div className="text-[11px] text-[var(--rh-text-muted)]">
              {t('agent.fork.keptHint')}
            </div>
          </div>
        ) : undefined
      }
      confirmLabel={t('agent.fork.confirmBtn')}
      cancelLabel={t('core.confirm.cancel')}
      confirmVariant="primary"
      busy={busy}
      error={error || null}
      testId="agent-fork-confirm-dialog"
      onConfirm={async () => {
        if (!target) return;
        await onConfirm(target.sessionId, target.messageId);
      }}
    />
  );
}
