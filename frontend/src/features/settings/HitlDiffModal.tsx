import type * as React from 'react';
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
  onApprove: (token: string) => void;
  onReject: (token: string) => void;
  onForceClose?: () => void;
}

export function HitlDiffModal({
  card,
  locale,
  error,
  onApprove,
  onReject,
  onForceClose,
}: HitlDiffModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  return (
    <Dialog
      open={Boolean(card)}
      onOpenChange={(open) => {
        if (!open && card) {
          if (error && onForceClose) {
            onForceClose();
          } else {
            onReject(card.token);
          }
        }
      }}
    >
      <DialogPopup closeLabel={t('core.settings.hitl.close')} data-testid="hitl-diff-modal">
        <DialogHeader>
          <DialogTitle>{t('core.settings.hitl.title')}</DialogTitle>
          <DialogDescription>{t('core.settings.hitl.description')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3 p-4">
          {error && (
            <Alert variant="danger" data-testid="hitl-diff-error">
              <span>{error}</span>
            </Alert>
          )}
          {card && (
            <HitlCard tone="warning">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  {card.summary}
                </span>
                <Badge variant="warning">HITL REQUIRED</Badge>
              </div>
              <div className="rh-term">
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
                aria-label={t('core.settings.hitl.reject')}
                onClick={() => onReject(card.token)}
                data-testid="hitl-reject-btn"
              >
                {t('core.settings.hitl.reject')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                aria-label={t('core.settings.hitl.approve')}
                onClick={() => onApprove(card.token)}
                data-testid="hitl-approve-btn"
              >
                {t('core.settings.hitl.approve')}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
