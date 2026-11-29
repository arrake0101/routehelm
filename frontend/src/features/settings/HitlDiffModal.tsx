import { Loader2 } from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import {
  Alert,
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
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { HITLApprovalCard } from '@/lib/settings-schema';

export interface HitlDiffModalProps {
  card: HITLApprovalCard | null;
  locale: string;
  error?: string;
  busy?: boolean;
  onApprove: (token: string) => void | Promise<void>;
  onReject: (token: string) => void | Promise<void>;
  onForceClose?: () => void;
}

export function HitlDiffModal({
  card,
  locale,
  error,
  busy = false,
  onApprove,
  onReject,
  onForceClose,
}: HitlDiffModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [submitting, setSubmitting] = useState<'approve' | 'reject' | null>(null);
  const isBusy = busy || submitting !== null;

  const runAction = async (action: 'approve' | 'reject', token: string) => {
    if (isBusy) return;
    setSubmitting(action);
    try {
      if (action === 'approve') {
        await onApprove(token);
      } else {
        await onReject(token);
      }
    } finally {
      setSubmitting(null);
    }
  };

  return (
    <Dialog
      open={Boolean(card)}
      onOpenChange={(open) => {
        if (!open && card) {
          if (isBusy) return;
          if (error && onForceClose) {
            onForceClose();
          } else {
            void runAction('reject', card.token);
          }
        }
      }}
    >
      <DialogPopup
        showCloseButton={!isBusy}
        closeLabel={t('core.settings.hitl.close')}
        data-testid="hitl-diff-modal"
      >
        <DialogHeader>
          <DialogTitle>{t('core.settings.hitl.title')}</DialogTitle>
          <DialogDescription>{t('core.settings.hitl.description')}</DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
          {error && (
            <Alert variant="danger" data-testid="hitl-diff-error">
              <span>{error}</span>
            </Alert>
          )}
          {card && (
            <HitlCard tone="warning" className="min-w-0">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="min-w-0 break-words text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  {card.summary}
                </span>
                <Badge variant="warning">{t('core.settings.hitl.badge')}</Badge>
              </div>
              <div className="rh-term max-h-[45vh] overflow-y-auto">
                <pre>{stripCjkInMono(card.unifiedDiff)}</pre>
              </div>
            </HitlCard>
          )}
        </div>

        <DialogFooter>
          {card && (
            <>
              <Button
                size="sm"
                variant="ghost"
                disabled={isBusy}
                aria-label={t('core.settings.hitl.reject')}
                onClick={() => void runAction('reject', card.token)}
                data-testid="hitl-reject-btn"
              >
                {submitting === 'reject' && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.settings.hitl.reject')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                disabled={isBusy}
                aria-label={t('core.settings.hitl.approve')}
                onClick={() => void runAction('approve', card.token)}
                data-testid="hitl-approve-btn"
              >
                {submitting === 'approve' && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.settings.hitl.approve')}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
