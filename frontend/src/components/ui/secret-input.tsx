import { Eye, EyeOff } from 'lucide-react';
import { useState } from 'react';
import type * as React from 'react';
import { cn } from './cn';
import { Input } from './input';

export interface SecretInputProps
  extends Omit<React.ComponentProps<typeof Input>, 'type'> {
  revealed?: boolean;
  onRevealedChange?: (revealed: boolean) => void;
  showLabel?: string;
  hideLabel?: string;
  toggleTestId?: string;
  wrapperClassName?: string;
}

export function SecretInput({
  className,
  wrapperClassName,
  revealed,
  onRevealedChange,
  showLabel = 'Show secret',
  hideLabel = 'Hide secret',
  toggleTestId,
  autoComplete = 'new-password',
  spellCheck = false,
  disabled,
  ...props
}: SecretInputProps): React.ReactElement {
  const [internalRevealed, setInternalRevealed] = useState(false);
  const isRevealed = revealed ?? internalRevealed;

  const toggle = (): void => {
    const next = !isRevealed;
    if (revealed === undefined) {
      setInternalRevealed(next);
    }
    onRevealedChange?.(next);
  };

  return (
    <div className={cn('relative w-full min-w-0', wrapperClassName)}>
      <Input
        {...props}
        type={isRevealed ? 'text' : 'password'}
        autoComplete={autoComplete}
        spellCheck={spellCheck}
        disabled={disabled}
        className={cn('pr-8', className)}
      />
      <button
        type="button"
        disabled={disabled}
        onClick={toggle}
        aria-label={isRevealed ? hideLabel : showLabel}
        aria-pressed={isRevealed}
        data-testid={toggleTestId}
        className="absolute top-1/2 right-1.5 inline-flex h-6 w-6 -translate-y-1/2 cursor-pointer items-center justify-center rounded-[var(--rh-radius-xs)] text-[var(--rh-text-muted)] transition-colors hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)] disabled:pointer-events-none disabled:opacity-45"
      >
        {isRevealed ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
      </button>
    </div>
  );
}
