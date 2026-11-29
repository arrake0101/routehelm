import { AlertTriangle, Loader2 } from 'lucide-react';
import { useState } from 'react';
import type * as React from 'react';
import { Alert, AlertDescription } from './alert';
import { Button } from './button';
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from './dialog';

export interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  detail?: React.ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  confirmVariant?: 'danger' | 'primary';
  busy?: boolean;
  error?: string | null;
  onConfirm: () => void | Promise<void>;
  testId?: string;
  closeLabel?: string;
}

export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  detail,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  confirmVariant = 'danger',
  busy,
  error,
  onConfirm,
  testId = 'confirm-dialog',
  closeLabel,
}: ConfirmDialogProps): React.ReactElement {
  const [internalBusy, setInternalBusy] = useState(false);
  const isBusy = Boolean(busy || internalBusy);

  const handleOpenChange = (nextOpen: boolean): void => {
    if (!nextOpen && isBusy) return;
    onOpenChange(nextOpen);
  };

  const handleConfirm = async (): Promise<void> => {
    if (isBusy) return;
    const res = onConfirm();
    if (res && typeof (res as Promise<void>).then === 'function') {
      setInternalBusy(true);
      try {
        await res;
      } finally {
        setInternalBusy(false);
      }
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogPopup
        className="max-w-[460px]"
        showCloseButton={!isBusy}
        closeLabel={closeLabel ?? cancelLabel}
        data-testid={testId}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            {confirmVariant === 'danger' && (
              <AlertTriangle className="h-4 w-4 shrink-0 text-[var(--rh-danger)]" />
            )}
            <span>{title}</span>
          </DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>

        {(detail || error) && (
          <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto px-4 py-3 text-[12px] text-[var(--rh-text-secondary)]">
            {detail}
            {error && (
              <Alert variant="danger" data-testid={`${testId}-error`}>
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            )}
          </div>
        )}

        <DialogFooter>
          <Button
            size="sm"
            variant="outline"
            disabled={isBusy}
            onClick={() => handleOpenChange(false)}
            data-testid={`${testId}-cancel`}
          >
            {cancelLabel}
          </Button>
          <Button
            size="sm"
            variant={confirmVariant}
            disabled={isBusy}
            onClick={() => void handleConfirm()}
            data-testid={`${testId}-confirm`}
          >
            {isBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
