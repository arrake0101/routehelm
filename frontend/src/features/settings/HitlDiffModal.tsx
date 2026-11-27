import type * as React from 'react';
import {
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
  onApprove: (token: string) => void;
  onReject: (token: string) => void;
}

export function HitlDiffModal({
  card,
  locale,
  onApprove,
  onReject,
}: HitlDiffModalProps): React.ReactElement {
  if (!card) return <></>;
  const t = (k: string) => translate(locale, k);

  return (
    <Dialog open={Boolean(card)} onOpenChange={(open) => !open && onReject(card.token)}>
      <DialogPopup closeLabel="Close HITL approval dialog" data-testid="hitl-diff-modal">
        <DialogHeader>
          <DialogTitle>{t('core.settings.hitl.title')}</DialogTitle>
          <DialogDescription>{t('core.settings.hitl.description')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3 p-4">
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
        </div>

        <DialogFooter>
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
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
