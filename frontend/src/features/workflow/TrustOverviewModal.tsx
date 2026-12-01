import {
  AlertTriangleIcon,
  CheckCircle2Icon,
  Loader2,
  PlayIcon,
  ServerIcon,
  SettingsIcon,
  ShieldCheckIcon,
  ShieldOffIcon,
  SkipForwardIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  ScrollArea,
  Switch,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type {
  PreFlightCheckItem,
  TrustOverview,
  TrustStepSummary,
} from '@/lib/workflow-types';
import { formatWorkflowText, isZhLocale } from './workflowLocalization';

export interface TrustOverviewModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  overview: TrustOverview | null;
  busy?: boolean;
  error?: string | null;
  onConfirmAndRun: (
    trustVersion: boolean,
    opts?: { skipProbeIfUnready?: boolean },
  ) => void | Promise<void>;
  onTrustOnly?: () => void | Promise<void>;
  onRevokeTrust?: () => void | Promise<void>;
  /** Wave 26: 3-way fallback actions when Step 5 Probe Hub is unready. */
  onOpenProbeHubSettings?: () => void;
  onInitFallbackProbeHub?: (hostId: string) => void | Promise<void>;
  initFallbackHubBusy?: boolean;
  onConfirmSkipProbeAndRun?: (trustVersion: boolean) => void | Promise<void>;
}

function stepRiskLabel(step: TrustStepSummary, isZh: boolean): {
  label: string;
  variant: 'warning' | 'primary' | 'danger' | 'neutral';
} {
  if (step.drifted) {
    return { label: isZh ? '脚本已变更' : 'Script Changed', variant: 'danger' };
  }
  if (step.targetKind === 'local' || step.riskLevel === 'local_confirm') {
    return { label: isZh ? '本机执行' : 'Local', variant: 'primary' };
  }
  if (step.riskLevel === 'write_confirm') {
    return { label: isZh ? '远端写入' : 'Write', variant: 'warning' };
  }
  return { label: isZh ? '检查' : 'Step', variant: 'neutral' };
}

/**
 * Wave 25 Modal C: First-Time / Modified / Drifted Trust Digest Review Dialog.
 * Lists all mutating/local actions in plain language, displays content digest, and lets the user
 * trust this version so future manual / AI / Cron runs execute automatically with zero prompts.
 * Route A compliant; zero CJK inside `.mono`.
 */
export function TrustOverviewModal({
  open,
  onOpenChange,
  locale,
  overview,
  busy = false,
  error = null,
  onConfirmAndRun,
  onTrustOnly,
  onRevokeTrust,
  onOpenProbeHubSettings,
  onInitFallbackProbeHub,
  initFallbackHubBusy = false,
  onConfirmSkipProbeAndRun,
}: TrustOverviewModalProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);

  const [rememberTrust, setRememberTrust] = useState(true);
  const [submitting, setSubmitting] = useState<'run' | 'skip_run' | 'trust' | 'revoke' | 'fallback' | null>(null);
  const [localError, setLocalError] = useState<string | null>(null);
  const [confirmFallbackOpen, setConfirmFallbackOpen] = useState(false);

  useEffect(() => {
    if (open) {
      setRememberTrust(true);
      setSubmitting(null);
      setLocalError(null);
      setConfirmFallbackOpen(false);
    }
  }, [open, overview?.currentDigest]);

  const effectiveBusy = busy || initFallbackHubBusy || submitting !== null;
  const effectiveError = error || localError;
  const preFlightChecks = overview?.preFlightChecks ?? [];
  const serverChecks = useMemo(
    () => preFlightChecks.filter((c) => c.scope === 'server'),
    [preFlightChecks],
  );
  const targetChecks = useMemo(
    () => preFlightChecks.filter((c) => c.scope !== 'server'),
    [preFlightChecks],
  );
  const fallbackHostId = overview?.probeFallbackHostId || '';
  const fallbackHostName = useMemo(() => {
    if (!fallbackHostId) return '';
    return (
      overview?.resolvedHosts.find((h) => h.id === fallbackHostId)?.name ||
      fallbackHostId
    );
  }, [overview?.resolvedHosts, fallbackHostId]);
  const showFallbackInitBtn = Boolean(
    overview?.probeHubUnready &&
      fallbackHostId &&
      overview?.probeFallbackEligible !== false &&
      onInitFallbackProbeHub,
  );

  const mutatingSteps = useMemo(() => {
    if (!overview) return [];
    const filtered = overview.steps.filter(
      (s) =>
        s.drifted ||
        s.riskLevel !== 'read_only' ||
        s.targetKind === 'local',
    );
    return filtered.length > 0 ? filtered : overview.steps;
  }, [overview]);

  const hostSummaryText = useMemo(() => {
    const hosts = overview?.resolvedHosts ?? [];
    if (hosts.length === 0) {
      return t('workflow.hostsBar.unbound');
    }
    const preview = hosts
      .slice(0, 3)
      .map((h) => (h.address ? `${h.name} (${h.address})` : h.name))
      .join(isZh ? '、' : ', ');
    if (hosts.length <= 3) return preview;
    return isZh
      ? `${preview} 等共 ${hosts.length} 台主机`
      : `${preview} + ${hosts.length - 3} more (${hosts.length} hosts)`;
  }, [overview, isZh]);

  const shortDigestAscii = useMemo(() => {
    const raw = (overview?.currentDigest || '').trim();
    if (!raw) return 'sha256:pending';
    const clean = stripCjkInMono(raw);
    return clean.startsWith('sha256:')
      ? clean.slice(0, 19)
      : `sha256:${clean.slice(0, 12)}`;
  }, [overview?.currentDigest]);

  const handleConfirmRun = async () => {
    if (effectiveBusy || !overview) return;
    setLocalError(null);
    setSubmitting('run');
    try {
      await onConfirmAndRun(rememberTrust);
      onOpenChange(false);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(null);
    }
  };

  const handleConfirmSkipProbeAndRun = async () => {
    if (effectiveBusy || !overview) return;
    setLocalError(null);
    setSubmitting('skip_run');
    try {
      if (onConfirmSkipProbeAndRun) {
        await onConfirmSkipProbeAndRun(rememberTrust);
      } else {
        await onConfirmAndRun(rememberTrust, { skipProbeIfUnready: true });
      }
      onOpenChange(false);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(null);
    }
  };

  const handleConfirmInitFallbackHub = async () => {
    if (!fallbackHostId || !onInitFallbackProbeHub) return;
    setLocalError(null);
    setSubmitting('fallback');
    try {
      await onInitFallbackProbeHub(fallbackHostId);
      setConfirmFallbackOpen(false);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
      setConfirmFallbackOpen(false);
    } finally {
      setSubmitting(null);
    }
  };

  const renderPreFlightRow = (item: PreFlightCheckItem) => {
    const badgeVariant =
      item.status === 'ready'
        ? 'success'
        : item.status === 'warn'
          ? 'warning'
          : 'danger';
    const badgeLabel =
      item.status === 'ready'
        ? t('workflow.preflight.ready')
        : item.status === 'warn'
          ? t('workflow.preflight.warn')
          : t('workflow.preflight.blocked');
    const Icon =
      item.status === 'ready'
        ? CheckCircle2Icon
        : item.status === 'warn'
          ? AlertTriangleIcon
          : XCircleIcon;
    const iconColor =
      item.status === 'ready'
        ? 'text-[var(--rh-success)]'
        : item.status === 'warn'
          ? 'text-[var(--rh-warning)]'
          : 'text-[var(--rh-danger)]';

    return (
      <div
        key={`${item.scope}:${item.key}`}
        data-testid={`trust-overview-preflight-item-${item.key}`}
        className="flex flex-col gap-0.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] px-2.5 py-2 text-[11.5px]"
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5">
            <Icon className={`h-3.5 w-3.5 shrink-0 ${iconColor}`} />
            <span className="truncate font-medium text-[var(--rh-text-primary)]">
              {item.title}
            </span>
          </div>
          <Badge variant={badgeVariant} className="shrink-0 px-1.5 py-0 text-[10px]">
            {badgeLabel}
          </Badge>
        </div>
        <p className="pl-5 text-[11px] leading-snug text-[var(--rh-text-secondary)]">
          {item.detail}
        </p>
        {item.remediation && (
          <p className="pl-5 text-[11px] leading-snug text-[var(--rh-text-muted)]">
            {item.remediation}
          </p>
        )}
      </div>
    );
  };

  const handleTrustOnly = async () => {
    if (effectiveBusy || !overview || !onTrustOnly) return;
    setLocalError(null);
    setSubmitting('trust');
    try {
      await onTrustOnly();
      onOpenChange(false);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(null);
    }
  };

  const handleRevoke = async () => {
    if (effectiveBusy || !overview || !onRevokeTrust) return;
    setLocalError(null);
    setSubmitting('revoke');
    try {
      await onRevokeTrust();
      onOpenChange(false);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(null);
    }
  };

  return (
    <>
      <Dialog open={open} onOpenChange={(next) => !effectiveBusy && onOpenChange(next)}>
      <DialogPopup
        className="flex max-h-[86vh] w-[min(600px,94vw)] flex-col overflow-hidden"
        data-testid="trust-overview-modal"
        aria-label={t('workflow.trust.modalTitle')}
        closeLabel={t('core.confirm.cancel')}
      >
        <DialogHeader className="shrink-0">
          <DialogTitle className="flex items-center gap-2">
            <ShieldCheckIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <span>{t('workflow.trust.modalTitle')}</span>
          </DialogTitle>
          <DialogDescription>{t('workflow.trust.modalDesc')}</DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3">
          {effectiveError && (
            <Alert variant="danger" data-testid="trust-overview-error">
              {effectiveError}
            </Alert>
          )}

          {overview?.scriptDrifted && (
            <Alert variant="warning" data-testid="trust-overview-drift-alert">
              <div className="flex items-start gap-2">
                <AlertTriangleIcon className="mt-0.5 h-4 w-4 shrink-0" />
                <div className="flex flex-col gap-0.5">
                  <span>{t('workflow.trust.driftWarning')}</span>
                  {(overview.warnings ?? []).map((w, idx) => (
                    <span key={idx} className="text-[11.5px] opacity-90">
                      {w}
                    </span>
                  ))}
                </div>
              </div>
            </Alert>
          )}

          {/* Target host scope + pure-ASCII content digest */}
          <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-3.5 py-2.5 text-[12px]">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[11.5px] text-[var(--rh-text-muted)]">
                {t('workflow.trust.hostScopeLabel')}
              </span>
              <span
                className="mono rounded border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-muted)]"
                title={t('workflow.trust.digestLabel')}
                data-testid="trust-overview-digest"
              >
                {shortDigestAscii}
              </span>
            </div>
            <div
              className="font-medium text-[var(--rh-text-primary)]"
              data-testid="trust-overview-host-scope"
            >
              {hostSummaryText}
            </div>
          </div>

          {/* Wave 26: Step 5 Pre-Flight Checks (Server Probe Hub + Target Host) */}
          {preFlightChecks.length > 0 && (
            <div
              className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3"
              data-testid="trust-overview-preflight-card"
            >
              <div className="flex items-center justify-between gap-2 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                <span>{t('workflow.preflight.title')}</span>
                <Badge
                  variant={
                    overview?.probeHubUnready
                      ? 'danger'
                      : preFlightChecks.some((c) => c.status === 'blocked')
                        ? 'danger'
                        : preFlightChecks.some((c) => c.status === 'warn')
                          ? 'warning'
                          : 'success'
                  }
                  className="px-1.5 py-0 text-[10px]"
                >
                  {overview?.probeHubUnready || preFlightChecks.some((c) => c.status === 'blocked')
                    ? t('workflow.preflight.blocked')
                    : preFlightChecks.some((c) => c.status === 'warn')
                      ? t('workflow.preflight.warn')
                      : t('workflow.preflight.ready')}
                </Badge>
              </div>

              {serverChecks.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  <span className="text-[11px] font-medium text-[var(--rh-text-muted)]">
                    {t('workflow.preflight.serverGroup')}
                  </span>
                  {serverChecks.map(renderPreFlightRow)}
                </div>
              )}

              {targetChecks.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  <span className="text-[11px] font-medium text-[var(--rh-text-muted)]">
                    {t('workflow.preflight.targetGroup')}
                  </span>
                  {targetChecks.map(renderPreFlightRow)}
                </div>
              )}
            </div>
          )}

          {/* Wave 26: Explicit 3-Way Fallback when Probe Hub is unready */}
          {overview?.probeHubUnready && (
            <Alert variant="warning" data-testid="trust-overview-probe-unready-panel">
              <div className="flex flex-col gap-2.5">
                <div className="flex flex-col gap-0.5">
                  <span className="text-[12px] font-semibold">
                    {t('workflow.preflight.unreadyBannerTitle')}
                  </span>
                  <span className="text-[11.5px] leading-relaxed opacity-90">
                    {t('workflow.preflight.unreadyBannerDesc')}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {onOpenProbeHubSettings && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={effectiveBusy}
                      data-testid="trust-overview-goto-probe-hub-btn"
                      onClick={() => {
                        onOpenChange(false);
                        onOpenProbeHubSettings();
                      }}
                    >
                      <SettingsIcon className="h-3 w-3" />
                      <span>{t('workflow.preflight.gotoHubSettingsBtn')}</span>
                    </Button>
                  )}
                  {showFallbackInitBtn && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={effectiveBusy}
                      data-testid="trust-overview-init-fallback-hub-btn"
                      onClick={() => setConfirmFallbackOpen(true)}
                    >
                      {submitting === 'fallback' || initFallbackHubBusy ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <ServerIcon className="h-3 w-3" />
                      )}
                      <span>{t('workflow.preflight.initFallbackHubBtn')}</span>
                    </Button>
                  )}
                  <Button
                    type="button"
                    size="xs"
                    variant="primary"
                    disabled={effectiveBusy}
                    data-testid="trust-overview-skip-probe-run-btn"
                    onClick={() => void handleConfirmSkipProbeAndRun()}
                  >
                    {submitting === 'skip_run' ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <SkipForwardIcon className="h-3 w-3" />
                    )}
                    <span>{t('workflow.preflight.skipAndTagBtn')}</span>
                  </Button>
                </div>
              </div>
            </Alert>
          )}

          {/* Mutating / Local Steps List */}
          <div className="flex flex-col gap-2">
            <div className="text-[12px] font-medium text-[var(--rh-text-secondary)]">
              {t('workflow.trust.mutatingListTitle', {
                count: overview?.mutatingStepCount ?? mutatingSteps.length,
              })}
            </div>
            <ScrollArea className="max-h-[34vh]">
              <div className="flex flex-col gap-2 pr-1" data-testid="trust-overview-steps">
                {mutatingSteps.map((step, idx) => {
                  const risk = stepRiskLabel(step, isZh);
                  const hintAscii =
                    step.commandHint && !hasCjk(step.commandHint)
                      ? step.commandHint
                      : step.scriptPath && !hasCjk(step.scriptPath)
                        ? step.scriptPath
                        : '';
                  return (
                    <div
                      key={step.nodeId}
                      data-testid={`trust-overview-step-${step.nodeId}`}
                      className="flex flex-col gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] p-3 text-[12px]"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
                          {idx + 1}. {step.label}
                        </span>
                        <Badge
                          variant={risk.variant}
                          className="shrink-0 px-1.5 py-0 text-[10px]"
                        >
                          {risk.label}
                        </Badge>
                      </div>
                      <p className="text-[11.5px] leading-relaxed text-[var(--rh-text-secondary)]">
                        {step.summary}
                      </p>
                      {hintAscii && (
                        <div className="mono truncate rounded bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(hintAscii)}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </ScrollArea>
          </div>

          {/* Remember version trust switch */}
          <label className="flex cursor-pointer items-start justify-between gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 px-3.5 py-2.5">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-[12px] font-medium text-[var(--rh-text-primary)]">
                {t('workflow.trust.trustCheckboxTitle')}
              </span>
              <span className="text-[11px] leading-snug text-[var(--rh-text-muted)]">
                {t('workflow.trust.trustCheckboxDesc')}
              </span>
            </div>
            <Switch
              checked={rememberTrust}
              disabled={effectiveBusy}
              aria-label={t('workflow.trust.trustCheckboxTitle')}
              data-testid="trust-overview-remember-switch"
              onCheckedChange={setRememberTrust}
              className="mt-0.5 shrink-0"
            />
          </label>
        </div>

        <DialogFooter className="shrink-0 flex-wrap justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-4 py-3">
          <div className="flex items-center gap-2">
            {overview?.isTrusted && onRevokeTrust && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={effectiveBusy}
                data-testid="trust-overview-revoke-btn"
                onClick={() => void handleRevoke()}
                className="text-[var(--rh-danger)]"
              >
                {submitting === 'revoke' ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <ShieldOffIcon className="h-3.5 w-3.5" />
                )}
                <span>{t('workflow.trust.revokeBtn')}</span>
              </Button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={effectiveBusy}
              data-testid="trust-overview-cancel-btn"
              onClick={() => onOpenChange(false)}
            >
              {t('core.confirm.cancel')}
            </Button>
            {onTrustOnly && !overview?.isTrusted && rememberTrust && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={effectiveBusy || !overview}
                data-testid="trust-overview-trust-only-btn"
                onClick={() => void handleTrustOnly()}
              >
                {submitting === 'trust' && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>{t('workflow.trust.trustOnlyBtn')}</span>
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="primary"
              disabled={effectiveBusy || !overview}
              data-testid="trust-overview-confirm-run-btn"
              onClick={() => void handleConfirmRun()}
            >
              {submitting === 'run' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <PlayIcon className="h-3.5 w-3.5" />
              )}
              <span>{t('workflow.trust.confirmAndRunBtn')}</span>
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>

    <ConfirmDialog
      testId="trust-overview-fallback-confirm-dialog"
      open={confirmFallbackOpen}
      onOpenChange={(next) => {
        if (submitting !== 'fallback' && !initFallbackHubBusy) {
          setConfirmFallbackOpen(next);
        }
      }}
      title={t('workflow.preflight.initFallbackConfirmTitle')}
      description={t('workflow.preflight.initFallbackConfirmDesc', {
        host: fallbackHostName || fallbackHostId,
      })}
      confirmLabel={t('workflow.preflight.initFallbackConfirmBtn')}
      cancelLabel={t('core.confirm.cancel')}
      busy={submitting === 'fallback' || initFallbackHubBusy}
      onConfirm={handleConfirmInitFallbackHub}
    />
    </>
  );
}
