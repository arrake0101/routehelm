import {
  AlertTriangleIcon,
  ArrowRightIcon,
  CheckCircle2Icon,
  ChevronDownIcon,
  ChevronRightIcon,
  CloudIcon,
  ExternalLinkIcon,
  InfoIcon,
  KeyRoundIcon,
  Loader2Icon,
  LockIcon,
  ServerIcon,
  ShieldAlertIcon,
  SparklesIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import {
  createContext,
  memo,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { Badge, Button, SecretInput } from '@/components/ui';
import type { UIMessagePart } from '@/lib/agent-types';
import {
  openExternalURL,
  ProbeApi,
  SettingsApi,
  type PanelHostEligibility,
  type SetupInboxItem,
  type SetupInboxStatus,
  type SetupProbePanelStatus,
  type SetupQuickAction,
  type VerifyConnectorKeyInput,
  type VerifyConnectorKeyResult,
} from '@/lib/bridge';
import { hasCjk, translate } from '@/lib/i18n';
import { isZhLocale, toStrictAsciiMono } from '@/lib/runbook-utils';
import type { ConfigDrawerOpenRequest } from './SetupInboxBar';

export interface SetupConfigActionsContextValue {
  openConfigDrawer: (req: ConfigDrawerOpenRequest) => void;
  openSettingsAi: () => void;
  openProbeHubSettings?: () => void;
  inbox?: SetupInboxStatus | null;
  onInboxUpdated?: (next: SetupInboxStatus) => void;
}

export const SetupConfigActionsContext = createContext<SetupConfigActionsContextValue | null>(null);

export function useSetupConfigActions(): SetupConfigActionsContextValue | null {
  return useContext(SetupConfigActionsContext);
}

export interface SetupWizardCardPayload {
  targetKind: 'connector' | 'probe_panel' | string;
  targetId: string;
  mode: 'setup' | 'rotate' | 'deploy' | 'migrate' | string;
  status: 'active' | 'completed' | 'cleared' | 'superseded' | string;
  outcome?: string;
  summary?: string;
  summaryEn?: string;
  completedAt?: string;
  item?: SetupInboxItem;
  probePanel?: SetupProbePanelStatus;
}

export function isSetupWizardCardPart(call: UIMessagePart, res?: UIMessagePart): boolean {
  const name = res?.toolName || call.toolName;
  if (name !== 'setup_wizard_card') return false;
  return Boolean(res && res.result && typeof res.result === 'object');
}

export function parseSetupWizardCardPayload(raw: unknown): SetupWizardCardPayload | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  const targetId = typeof obj.targetId === 'string' ? obj.targetId.trim() : '';
  const targetKind =
    typeof obj.targetKind === 'string' && obj.targetKind.trim()
      ? obj.targetKind.trim()
      : targetId === 'probe_panel'
        ? 'probe_panel'
        : 'connector';
  if (!targetId) return null;
  const rawPanel =
    obj.probePanel && typeof obj.probePanel === 'object'
      ? (obj.probePanel as Record<string, unknown>)
      : null;
  const normalizedPanel: SetupProbePanelStatus | undefined = rawPanel
    ? {
        configured: Boolean(rawPanel.configured),
        activeBackend: typeof rawPanel.activeBackend === 'string' ? rawPanel.activeBackend : '',
        targetLabel: typeof rawPanel.targetLabel === 'string' ? rawPanel.targetLabel : '',
        endpoint: typeof rawPanel.endpoint === 'string' ? rawPanel.endpoint : '',
        eligibleHosts: Array.isArray(rawPanel.eligibleHosts)
          ? (rawPanel.eligibleHosts as PanelHostEligibility[])
          : [],
        excludedHosts: Array.isArray(rawPanel.excludedHosts)
          ? (rawPanel.excludedHosts as PanelHostEligibility[])
          : [],
      }
    : undefined;

  return {
    targetKind,
    targetId,
    mode: typeof obj.mode === 'string' && obj.mode.trim() ? obj.mode.trim() : 'setup',
    status:
      typeof obj.status === 'string' && obj.status.trim()
        ? obj.status.trim()
        : obj.completed
          ? 'completed'
          : 'active',
    outcome: typeof obj.outcome === 'string' ? obj.outcome : undefined,
    summary: typeof obj.summary === 'string' ? obj.summary : undefined,
    summaryEn: typeof obj.summaryEn === 'string' ? obj.summaryEn : undefined,
    completedAt: typeof obj.completedAt === 'string' ? obj.completedAt : undefined,
    item: obj.item && typeof obj.item === 'object' ? (obj.item as SetupInboxItem) : undefined,
    probePanel: normalizedPanel,
  };
}

function pickLocalized(locale: string, zh?: string, en?: string): string {
  if (isZhLocale(locale)) return zh || en || '';
  return en || zh || '';
}

function hostDisplayName(h: PanelHostEligibility): string {
  return (h.hostName || h.name || h.hostId || '').trim();
}

function hostReason(locale: string, h: PanelHostEligibility): string {
  if (isZhLocale(locale)) {
    if (h.reason) return h.reason;
    if (Array.isArray(h.reasons) && h.reasons.length > 0) return h.reasons.join(' + ');
    return h.reasonEn || '';
  }
  if (h.reasonEn) return h.reasonEn;
  if (Array.isArray(h.reasonsEn) && h.reasonsEn.length > 0) return h.reasonsEn.join(' + ');
  return h.reason || '';
}

export interface InlineSetupWizardCardProps {
  resultPart?: UIMessagePart;
  sessionId?: string;
  locale: string;
  inbox?: SetupInboxStatus | null;
  onInboxUpdated?: (next: SetupInboxStatus) => void;
  onOpenSetupSession?: (req: ConfigDrawerOpenRequest) => void;
  onOpenProbeHubSettings?: () => void;
  onSendQuickPrompt?: (prompt: string) => void;
}

function InlineSetupWizardCardImpl({
  resultPart,
  sessionId,
  locale,
  inbox: propInbox,
  onInboxUpdated: propOnInboxUpdated,
  onOpenSetupSession: propOnOpenSetupSession,
  onOpenProbeHubSettings: propOnOpenProbeHubSettings,
  onSendQuickPrompt,
}: InlineSetupWizardCardProps): React.ReactElement | null {
  const ctx = useSetupConfigActions();
  const inbox = propInbox !== undefined ? propInbox : (ctx?.inbox ?? null);
  const onInboxUpdated = propOnInboxUpdated ?? ctx?.onInboxUpdated;
  const onOpenSetupSession = propOnOpenSetupSession ?? ctx?.openConfigDrawer;
  const onOpenProbeHubSettings = propOnOpenProbeHubSettings ?? ctx?.openProbeHubSettings;

  const payload = useMemo(() => parseSetupWizardCardPayload(resultPart?.result), [resultPart?.result]);
  const t = useCallback(
    (key: string, vars?: Record<string, string | number>) => translate(locale, key, vars),
    [locale],
  );

  const [keyDraft, setKeyDraft] = useState('');
  const [verifying, setVerifying] = useState(false);
  const [verifyResults, setVerifyResults] = useState<VerifyConnectorKeyResult[]>([]);
  const [deployingTarget, setDeployingTarget] = useState('');
  const [panelResult, setPanelResult] = useState<{
    ok: boolean;
    migrated: boolean;
    targetLabel: string;
    message: string;
  } | null>(null);
  const [expandedHistory, setExpandedHistory] = useState(false);

  const lastSubmittedSecretRef = useRef('');
  const stickyVerifyOptsRef = useRef<{
    useLocalProxy: boolean;
    acceptPartialScopes: boolean;
  }>({
    useLocalProxy: false,
    acceptPartialScopes: false,
  });

  // Always wipe in-memory draft and sticky verification options on unmount
  useEffect(() => {
    return () => {
      lastSubmittedSecretRef.current = '';
      stickyVerifyOptsRef.current = { useLocalProxy: false, acceptPartialScopes: false };
    };
  }, []);

  const isProbePanel = payload?.targetKind === 'probe_panel' || payload?.targetId === 'probe_panel';

  const connectorItem: SetupInboxItem | null = useMemo(() => {
    if (!payload || isProbePanel) return null;
    const live = inbox?.items.find((it) => it.id === payload.targetId);
    if (live && payload.item) {
      return {
        ...payload.item,
        ...live,
        guideSteps:
          live.guideSteps && live.guideSteps.length > 0
            ? live.guideSteps
            : payload.item.guideSteps,
        guideStepsEn:
          live.guideStepsEn && live.guideStepsEn.length > 0
            ? live.guideStepsEn
            : payload.item.guideStepsEn,
        quickActions:
          live.quickActions && live.quickActions.length > 0
            ? live.quickActions
            : payload.item.quickActions,
      };
    }
    return live ?? payload.item ?? null;
  }, [inbox, isProbePanel, payload]);

  const cloudflareItem: SetupInboxItem | null = useMemo(
    () => inbox?.items.find((it) => it.id === 'cloudflare') ?? null,
    [inbox],
  );

  const effectiveProbePanel: SetupProbePanelStatus | null = useMemo(() => {
    if (!payload) return null;
    return inbox?.probePanel ?? payload.probePanel ?? null;
  }, [inbox, payload]);

  const runVerifyConnectorKey = useCallback(
    async (overrideOpts?: Partial<VerifyConnectorKeyInput>) => {
      if (verifying || !payload || isProbePanel) return;
      const secretToUse =
        overrideOpts?.secret !== undefined
          ? overrideOpts.secret
          : keyDraft.trim() || lastSubmittedSecretRef.current;
      if (!secretToUse.trim()) return;

      const isFreshSecret = secretToUse !== lastSubmittedSecretRef.current;
      if (isFreshSecret) {
        stickyVerifyOptsRef.current = { useLocalProxy: false, acceptPartialScopes: false };
      }

      const nextUseLocalProxy =
        overrideOpts?.useLocalProxy !== undefined
          ? overrideOpts.useLocalProxy
          : stickyVerifyOptsRef.current.useLocalProxy;
      const nextAcceptPartialScopes =
        overrideOpts?.acceptPartialScopes !== undefined
          ? overrideOpts.acceptPartialScopes
          : stickyVerifyOptsRef.current.acceptPartialScopes;

      stickyVerifyOptsRef.current = {
        useLocalProxy: nextUseLocalProxy,
        acceptPartialScopes: nextAcceptPartialScopes,
      };
      lastSubmittedSecretRef.current = secretToUse;
      setVerifying(true);
      try {
        const res = await SettingsApi.verifyAndSaveConnectorKey({
          id: payload.targetId,
          secret: secretToUse,
          ...(sessionId ? { sessionId } : {}),
          ...(nextUseLocalProxy ? { useLocalProxy: true } : {}),
          ...(nextAcceptPartialScopes ? { acceptPartialScopes: true } : {}),
          ...(overrideOpts?.confirmAccountSwitch ? { confirmAccountSwitch: true } : {}),
          ...(overrideOpts?.saveAsNew ? { saveAsNew: true } : {}),
        });
        setVerifyResults((prev) => [...prev, res]);
        if (res.ok) {
          setKeyDraft('');
          lastSubmittedSecretRef.current = '';
          stickyVerifyOptsRef.current = { useLocalProxy: false, acceptPartialScopes: false };
          if (res.inbox) {
            onInboxUpdated?.(res.inbox);
          } else {
            const refreshed = await SettingsApi.getSetupInboxStatus().catch(() => null);
            if (refreshed) onInboxUpdated?.(refreshed);
          }
        }
      } catch (err) {
        setVerifyResults((prev) => [
          ...prev,
          {
            ok: false,
            outcome: 'error',
            message: err instanceof Error ? err.message : String(err),
          },
        ]);
      } finally {
        setVerifying(false);
      }
    },
    [isProbePanel, keyDraft, onInboxUpdated, payload, sessionId, verifying],
  );

  if (!payload) return null;

  const connectorDisplayName = isProbePanel
    ? t('setup.inbox.probePanelTitle')
    : connectorItem
      ? pickLocalized(locale, connectorItem.name, connectorItem.nameEn)
      : payload.targetId;

  const isHistorical =
    payload.status === 'completed' ||
    payload.status === 'cleared' ||
    payload.status === 'superseded';

  const historicalBadgeLabel =
    payload.status === 'cleared'
      ? t('setup.card.clearedBadge')
      : payload.status === 'superseded'
        ? t('setup.card.supersededBadge')
        : t('setup.card.completedBadge');
  const historicalBadgeVariant =
    payload.status === 'completed'
      ? 'success'
      : payload.status === 'cleared'
        ? 'warning'
        : 'neutral';
  const historicalSummaryText = pickLocalized(locale, payload.summary, payload.summaryEn);

  const handleDeployToHost = async (host: PanelHostEligibility) => {
    if (deployingTarget) return;
    const label = hostDisplayName(host);
    setDeployingTarget(host.hostId);
    const wasConfigured = Boolean(effectiveProbePanel?.configured);
    try {
      const res = await ProbeApi.deployHostHub({
        hostId: host.hostId,
        confirmCaddyInit: true,
      });
      const refreshed = await SettingsApi.getSetupInboxStatus().catch(() => null);
      if (refreshed) onInboxUpdated?.(refreshed);
      setPanelResult({
        ok: Boolean(res.ok),
        migrated: wasConfigured,
        targetLabel: label,
        message:
          res.message ||
          (wasConfigured
            ? t('setup.drawer.panelMigrateSuccess')
            : t('setup.drawer.panelDeploySuccess')),
      });
    } catch (err) {
      setPanelResult({
        ok: false,
        migrated: wasConfigured,
        targetLabel: label,
        message: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeployingTarget('');
    }
  };

  const handleDeployToCloudflare = async () => {
    const cfStatus = cloudflareItem?.status ?? 'unconfigured';
    if (cfStatus !== 'ready') {
      onOpenSetupSession?.({
        targetKind: 'connector',
        targetId: 'cloudflare',
        mode: cfStatus === 'partial' || cfStatus === 'expired' ? 'rotate' : 'setup',
      });
      return;
    }
    if (deployingTarget) return;
    setDeployingTarget('cloudflare');
    const wasConfigured = Boolean(effectiveProbePanel?.configured);
    try {
      const res = await ProbeApi.deployCFServerMonitor({
        tokenSecretRef: 'vault://connector/cloudflare',
        keepDeployToken: true,
      });
      const refreshed = await SettingsApi.getSetupInboxStatus().catch(() => null);
      if (refreshed) onInboxUpdated?.(refreshed);
      setPanelResult({
        ok: Boolean(res.ok),
        migrated: wasConfigured,
        targetLabel: res.panelUrl || 'Cloudflare Workers',
        message:
          res.message ||
          (wasConfigured
            ? t('setup.drawer.panelMigrateSuccess')
            : t('setup.drawer.panelDeploySuccess')),
      });
    } catch (err) {
      setPanelResult({
        ok: false,
        migrated: wasConfigured,
        targetLabel: 'Cloudflare Workers',
        message: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeployingTarget('');
    }
  };

  const handleQuickAction = (item: SetupInboxItem, action: SetupQuickAction) => {
    if (
      action.prompt === 'open:probe_panel' ||
      (item.id === 'cloudflare' &&
        (action.id === 'cf-deploy-panel' ||
          action.label.includes('探针') ||
          (action.labelEn ?? '').toLowerCase().includes('probe')))
    ) {
      onOpenSetupSession?.({
        targetKind: 'probe_panel',
        targetId: 'probe_panel',
        mode: effectiveProbePanel?.configured ? 'migrate' : 'setup',
      });
      return;
    }
    if (onSendQuickPrompt && action.prompt) {
      onSendQuickPrompt(action.prompt);
    }
  };

  // Compact historical summary for completed / cleared / superseded cards inside persistent session
  if (isHistorical && !expandedHistory) {
    return (
      <div
        data-testid="inline-setup-wizard-completed"
        data-target-id={payload.targetId}
        data-card-status={payload.status}
        className="flex flex-col gap-1.5 rounded-[10px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 px-3 py-2 text-[12px]"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
            <CheckCircle2Icon
              className={`h-3.5 w-3.5 shrink-0 ${
                payload.status === 'completed'
                  ? 'text-[var(--rh-success)]'
                  : 'text-[var(--rh-text-muted)]'
              }`}
              aria-hidden="true"
            />
            <span className="truncate">{connectorDisplayName}</span>
            <Badge variant={historicalBadgeVariant} className="text-[10px]">
              {historicalBadgeLabel}
            </Badge>
          </div>
          <button
            type="button"
            data-testid="inline-setup-wizard-expand-btn"
            onClick={() => setExpandedHistory(true)}
            className="inline-flex cursor-pointer items-center gap-0.5 text-[11px] font-medium text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
          >
            <ChevronRightIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>{t('setup.card.expandDetails')}</span>
          </button>
        </div>
        {historicalSummaryText && (
          <div className="text-[11.5px] leading-snug text-[var(--rh-text-secondary)]">
            {historicalSummaryText}
          </div>
        )}
      </div>
    );
  }

  const guideSteps = connectorItem
    ? isZhLocale(locale)
      ? connectorItem.guideSteps && connectorItem.guideSteps.length > 0
        ? connectorItem.guideSteps
        : (connectorItem.guideStepsEn ?? [])
      : connectorItem.guideStepsEn && connectorItem.guideStepsEn.length > 0
        ? connectorItem.guideStepsEn
        : (connectorItem.guideSteps ?? [])
    : [];
  const consoleLabel = connectorItem
    ? pickLocalized(locale, connectorItem.consoleLabel, connectorItem.consoleLabelEn)
    : '';
  const formatHint = connectorItem
    ? pickLocalized(locale, connectorItem.formatHint, connectorItem.formatHintEn)
    : '';

  const eligibleHosts = effectiveProbePanel?.eligibleHosts ?? [];
  const excludedHosts = effectiveProbePanel?.excludedHosts ?? [];
  const cfStatus = cloudflareItem?.status ?? 'unconfigured';
  const cfReady = cfStatus === 'ready';
  const cfPartial = cfStatus === 'partial';

  return (
    <div
      data-testid="inline-setup-wizard-card"
      data-target-id={payload.targetId}
      data-target-kind={payload.targetKind}
      data-mode={payload.mode}
      data-card-status={payload.status}
      className="flex flex-col gap-2.5 rounded-[12px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3 text-[12px]"
    >
      {/* Card Header */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-2">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-[10.5px] font-semibold text-[var(--rh-brand-text)]">
            <LockIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span className="truncate">
              {isProbePanel ? t('setup.drawer.modePanel') : t('setup.drawer.modeConnector')}
            </span>
          </div>
          <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[13px] font-semibold text-[var(--rh-text-primary)]">
            <span>
              {isProbePanel
                ? payload.mode === 'migrate'
                  ? t('setup.drawer.titlePanelMigrate')
                  : t('setup.drawer.titlePanelDeploy')
                : payload.mode === 'rotate'
                  ? t('setup.drawer.titleRotate', { name: connectorDisplayName })
                  : t('setup.drawer.titleSetup', { name: connectorDisplayName })}
            </span>
            {isHistorical && (
              <Badge variant={historicalBadgeVariant} className="text-[10px]">
                {historicalBadgeLabel}
              </Badge>
            )}
          </div>
        </div>
        {isHistorical && (
          <button
            type="button"
            data-testid="inline-setup-wizard-collapse-btn"
            onClick={() => setExpandedHistory(false)}
            className="inline-flex cursor-pointer items-center gap-0.5 text-[11px] font-medium text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
          >
            <ChevronDownIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>{t('setup.card.collapseDetails')}</span>
          </button>
        )}
      </div>

      {/* Connector Wizard Body */}
      {!isProbePanel && (
        <>
          <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
            {payload.mode === 'rotate'
              ? t('setup.drawer.introRotate', { name: connectorDisplayName })
              : t('setup.drawer.introSetup', { name: connectorDisplayName })}
          </p>

          {/* Step 1: Acquisition Guide */}
          {(guideSteps.length > 0 || connectorItem?.consoleUrl || formatHint) && (
            <div
              className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5"
              data-testid="setup-card-step1-guide"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                <span>{t('setup.drawer.step1Title', { name: connectorDisplayName })}</span>
                {connectorItem?.consoleUrl && (
                  <a
                    href={connectorItem.consoleUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    data-testid="setup-card-console-link"
                    onClick={(e) => {
                      e.preventDefault();
                      void openExternalURL(connectorItem.consoleUrl!);
                    }}
                    className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--rh-brand-text)] hover:underline"
                  >
                    <span>{consoleLabel || connectorItem.consoleUrl}</span>
                    <ExternalLinkIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
                  </a>
                )}
              </div>

              {guideSteps.length > 0 && (
                <ol className="m-0 flex list-none flex-col gap-1.5 p-0 text-[11.5px] text-[var(--rh-text-secondary)]">
                  {guideSteps.map((stepText, idx) => (
                    <li
                      key={idx}
                      className="flex items-start gap-2 rounded-[7px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5"
                    >
                      <span className="mono mt-0.5 inline-flex h-[17px] w-[17px] shrink-0 items-center justify-center rounded-full border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[10px] font-bold text-[var(--rh-brand-text)]">
                        {idx + 1}
                      </span>
                      <span className="min-w-0 flex-1 leading-snug">{stepText}</span>
                    </li>
                  ))}
                </ol>
              )}

              {formatHint && (
                <div className="text-[11px] leading-snug text-[var(--rh-text-muted)]">
                  <span>{t('setup.drawer.formatHintPrefix')}</span>
                  <span>{formatHint}</span>
                </div>
              )}
            </div>
          )}

          {/* Step 2: Local SecretInput (NEVER sent to LLM) */}
          {!isHistorical && (
            <div
              className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5"
              data-testid="setup-card-step2-input"
            >
              <div className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                <KeyRoundIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
                <span>{t('setup.drawer.step2Title')}</span>
              </div>

              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  void runVerifyConnectorKey();
                }}
                className="flex flex-wrap items-center gap-1.5"
              >
                <div className="min-w-[180px] flex-1">
                  <SecretInput
                    value={keyDraft}
                    onChange={(e) => {
                      setKeyDraft(e.target.value);
                      stickyVerifyOptsRef.current = {
                        useLocalProxy: false,
                        acceptPartialScopes: false,
                      };
                    }}
                    placeholder={t('setup.drawer.keyInputPlaceholder', {
                      name: connectorDisplayName,
                    })}
                    aria-label={t('setup.drawer.keyInputAria', { name: connectorDisplayName })}
                    showLabel={t('core.agent.secret.showSecret')}
                    hideLabel={t('core.agent.secret.hideSecret')}
                    data-testid="setup-card-key-input"
                    className={`h-8 text-[12px] ${hasCjk(keyDraft) ? '' : 'mono'}`}
                  />
                </div>
                <Button
                  type="submit"
                  size="sm"
                  variant="primary"
                  disabled={verifying || !keyDraft.trim()}
                  data-testid="setup-card-verify-btn"
                  className="h-8 shrink-0 gap-1.5 px-3 text-[12px]"
                >
                  {verifying && (
                    <Loader2Icon className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                  )}
                  <span>
                    {verifying ? t('setup.drawer.verifyingBtn') : t('setup.drawer.verifySaveBtn')}
                  </span>
                </Button>
              </form>
            </div>
          )}

          {/* E1-E8 Inline Outcome Cards */}
          {verifyResults.map((r, idx) => {
            const localizedMsg = pickLocalized(locale, r.message, r.messageEn);
            const outcome = r.outcome;

            if (outcome === 'format_error') {
              return (
                <div
                  key={idx}
                  data-testid="setup-card-outcome-format_error"
                  className="flex flex-col gap-1.5 rounded-[9px] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-danger)]">
                    <span className="flex items-center gap-1.5">
                      <XCircleIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      <span>{t('setup.drawer.e1Title')}</span>
                    </span>
                    <Badge variant="danger" className="text-[10px]">
                      {t('setup.drawer.e1Badge')}
                    </Badge>
                  </div>
                  {r.strippedPrefix && (
                    <div className="text-[11px] text-[var(--rh-text-muted)]">
                      {t('setup.drawer.strippedPrefixNote')}
                    </div>
                  )}
                  <div className="text-[var(--rh-text-primary)]">{localizedMsg}</div>
                </div>
              );
            }

            if (outcome === 'auth_failed') {
              return (
                <div
                  key={idx}
                  data-testid="setup-card-outcome-auth_failed"
                  className="flex flex-col gap-1.5 rounded-[9px] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-danger)]">
                    <span className="flex items-center gap-1.5">
                      <XCircleIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      <span>{t('setup.drawer.e2Title')}</span>
                    </span>
                    <Badge variant="danger" className="text-[10px]">
                      {t('setup.drawer.e2Badge')}
                    </Badge>
                  </div>
                  <div className="text-[var(--rh-text-primary)]">{localizedMsg}</div>
                  <div className="text-[var(--rh-text-secondary)]">
                    {t('setup.drawer.e2PreserveNote')}
                  </div>
                </div>
              );
            }

            if (outcome === 'partial_scopes') {
              return (
                <div
                  key={idx}
                  data-testid="setup-card-outcome-partial_scopes"
                  className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-warning)]">
                    <span className="flex items-center gap-1.5">
                      <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      <span>{t('setup.drawer.e3Title')}</span>
                    </span>
                    <Badge variant="warning" className="text-[10px]">
                      {t('setup.drawer.e3Badge')}
                    </Badge>
                  </div>
                  {localizedMsg && (
                    <div className="text-[var(--rh-text-secondary)]">{localizedMsg}</div>
                  )}
                  {(r.scopeChecks ?? []).length > 0 && (
                    <div className="flex flex-col gap-1 rounded-[7px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2">
                      {(r.scopeChecks ?? []).map((sc, sIdx) => {
                        const scLabel = pickLocalized(
                          locale,
                          sc.label || sc.name || sc.scope,
                          sc.labelEn || sc.label || sc.name || sc.scope,
                        );
                        const scDetail = pickLocalized(locale, sc.detail, sc.detailEn);
                        return (
                          <div key={sIdx} className="flex items-start gap-1.5 text-[11px]">
                            {sc.ok ? (
                              <CheckCircle2Icon
                                className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]"
                                aria-hidden="true"
                              />
                            ) : (
                              <XCircleIcon
                                className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]"
                                aria-hidden="true"
                              />
                            )}
                            <div className="min-w-0 flex-1">
                              <span
                                className={
                                  hasCjk(scLabel)
                                    ? 'font-medium text-[var(--rh-text-primary)]'
                                    : 'mono font-medium text-[var(--rh-text-primary)]'
                                }
                              >
                                {scLabel}
                              </span>
                              {scDetail && (
                                <span className="text-[var(--rh-text-secondary)]">
                                  {' — '}
                                  {scDetail}
                                </span>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}
                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      type="button"
                      size="xs"
                      variant="primary"
                      disabled={verifying}
                      data-testid="setup-card-save-partial-btn"
                      onClick={() => void runVerifyConnectorKey({ acceptPartialScopes: true })}
                    >
                      {t('setup.drawer.e3SavePartialBtn')}
                    </Button>
                    {connectorItem?.consoleUrl && (
                      <a
                        href={connectorItem.consoleUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        data-testid="setup-card-e3-console-link"
                        onClick={(e) => {
                          e.preventDefault();
                          void openExternalURL(connectorItem.consoleUrl!);
                        }}
                        className="inline-flex h-6 items-center gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2 text-[11px] font-medium text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                      >
                        <span>{t('setup.drawer.e3AddScopesLink')}</span>
                        <ExternalLinkIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
                      </a>
                    )}
                  </div>
                </div>
              );
            }

            if (outcome === 'network_timeout') {
              return (
                <div
                  key={idx}
                  data-testid="setup-card-outcome-network_timeout"
                  className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-warning)]">
                    <span className="flex items-center gap-1.5">
                      <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      <span>{t('setup.drawer.e4Title')}</span>
                    </span>
                    <Badge variant="warning" className="text-[10px]">
                      {t('setup.drawer.e4Badge')}
                    </Badge>
                  </div>
                  <div className="text-[var(--rh-text-primary)]">{localizedMsg}</div>
                  <div className="flex flex-wrap items-center gap-2">
                    {r.canRetryViaLocalProxy && (
                      <Button
                        type="button"
                        size="xs"
                        variant="primary"
                        disabled={verifying}
                        data-testid="setup-card-retry-proxy-btn"
                        onClick={() => void runVerifyConnectorKey({ useLocalProxy: true })}
                        className="gap-1.5"
                      >
                        <span>{t('setup.drawer.e4RetryProxyBtn')}</span>
                        {r.localProxyListen && (
                          <span className="mono text-[10.5px] opacity-90">
                            {toStrictAsciiMono(`(${r.localProxyListen})`)}
                          </span>
                        )}
                      </Button>
                    )}
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={verifying}
                      data-testid="setup-card-retry-direct-btn"
                      onClick={() => void runVerifyConnectorKey({ useLocalProxy: false })}
                    >
                      {t('setup.drawer.e4RetryDirectBtn')}
                    </Button>
                  </div>
                </div>
              );
            }

            if (outcome === 'account_conflict') {
              return (
                <div
                  key={idx}
                  data-testid="setup-card-outcome-account_conflict"
                  className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-warning)]">
                    <span className="flex items-center gap-1.5">
                      <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                      <span>{t('setup.drawer.e5Title')}</span>
                    </span>
                    <Badge variant="warning" className="text-[10px]">
                      {t('setup.drawer.e5Badge')}
                    </Badge>
                  </div>
                  <div className="text-[var(--rh-text-primary)]">
                    {r.prevAccountLabel && r.accountLabel
                      ? t('setup.drawer.e5AccountDiff', {
                          prev: r.prevAccountLabel,
                          next: r.accountLabel,
                        })
                      : localizedMsg}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      type="button"
                      size="xs"
                      variant="primary"
                      disabled={verifying}
                      data-testid="setup-card-confirm-overwrite-btn"
                      onClick={() => void runVerifyConnectorKey({ confirmAccountSwitch: true })}
                    >
                      {t('setup.drawer.e5OverwriteBtn')}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={verifying}
                      data-testid="setup-card-save-as-new-btn"
                      onClick={() => void runVerifyConnectorKey({ saveAsNew: true })}
                    >
                      {t('setup.drawer.e5SaveAsNewBtn')}
                    </Button>
                  </div>
                </div>
              );
            }

            if (outcome === 'unchanged') {
              return (
                <div
                  key={idx}
                  data-testid="setup-card-outcome-unchanged"
                  className="flex flex-col gap-1.5 rounded-[9px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-text-primary)]">
                    <span className="flex items-center gap-1.5">
                      <InfoIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
                      <span>{t('setup.drawer.e6Title')}</span>
                    </span>
                    <Badge variant="success" className="text-[10px]">
                      {t('setup.drawer.e6Badge')}
                    </Badge>
                  </div>
                  <div className="text-[var(--rh-text-secondary)]">{localizedMsg}</div>
                </div>
              );
            }

            if (
              r.ok &&
              (outcome === 'saved' || outcome === 'saved_partial' || outcome === 'saved_as_new')
            ) {
              const isPartialSaved = outcome === 'saved_partial';
              const isSavedAsNew = outcome === 'saved_as_new';
              const savedItem =
                inbox?.items.find((it) => it.id === (r.connectorId || payload.targetId)) ??
                connectorItem;
              const actions = savedItem?.quickActions ?? [];
              return (
                <div
                  key={idx}
                  data-testid={`setup-card-outcome-${outcome}`}
                  className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] p-2.5 text-[11.5px]"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 font-semibold text-[var(--rh-text-primary)]">
                    <span className="flex items-center gap-1.5">
                      <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" aria-hidden="true" />
                      <span>
                        {isSavedAsNew
                          ? t('setup.drawer.savedNewTitle')
                          : isPartialSaved
                            ? t('setup.drawer.savedPartialTitle', { name: connectorDisplayName })
                            : t('setup.drawer.savedTitle', { name: connectorDisplayName })}
                      </span>
                    </span>
                    {typeof r.keyVersion === 'number' && r.keyVersion > 0 && (
                      <Badge
                        variant={isPartialSaved ? 'warning' : 'success'}
                        className="mono text-[10px]"
                      >
                        {toStrictAsciiMono(`v${r.keyVersion}`)}
                      </Badge>
                    )}
                  </div>
                  {r.strippedPrefix && (
                    <div className="text-[11px] text-[var(--rh-brand-text)]">
                      {t('setup.drawer.strippedPrefixNote')}
                    </div>
                  )}
                  <div className="flex flex-col gap-0.5 text-[var(--rh-text-secondary)]">
                    {r.accountLabel && (
                      <div
                        className={
                          hasCjk(r.accountLabel)
                            ? ''
                            : 'mono text-[11px] text-[var(--rh-text-primary)]'
                        }
                      >
                        {r.accountLabel}
                      </div>
                    )}
                    <div>{localizedMsg || t('setup.drawer.savedVaultNote')}</div>
                  </div>
                  {(actions.length > 0 ||
                    (payload.targetId === 'cloudflare' &&
                      outcome === 'saved' &&
                      !effectiveProbePanel?.configured)) && (
                    <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                      {savedItem &&
                        actions.map((act) => (
                          <button
                            key={act.id}
                            type="button"
                            data-testid={`setup-card-quick-action-${act.id}`}
                            onClick={() => handleQuickAction(savedItem, act)}
                            className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary)] hover:text-[var(--rh-brand-text)]"
                          >
                            <SparklesIcon className="h-2.5 w-2.5 shrink-0" aria-hidden="true" />
                            <span>{pickLocalized(locale, act.label, act.labelEn)}</span>
                          </button>
                        ))}
                      {payload.targetId === 'cloudflare' &&
                        outcome === 'saved' &&
                        !effectiveProbePanel?.configured && (
                          <Button
                            type="button"
                            size="xs"
                            variant="primary"
                            data-testid="setup-card-shortcut-deploy-cf"
                            onClick={() =>
                              onOpenSetupSession?.({
                                targetKind: 'probe_panel',
                                targetId: 'probe_panel',
                                mode: 'setup',
                              })
                            }
                            className="h-6 gap-1 px-2.5 text-[11px]"
                          >
                            <span>{t('setup.drawer.deployCfPanelShortcut')}</span>
                            <ArrowRightIcon className="h-3 w-3" aria-hidden="true" />
                          </Button>
                        )}
                    </div>
                  )}
                </div>
              );
            }

            return (
              <div
                key={idx}
                data-testid="setup-card-outcome-error"
                className="rounded-[9px] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] p-2.5 text-[11.5px] text-[var(--rh-danger)]"
              >
                {localizedMsg || t('core.agent.drawer.execFailed')}
              </div>
            );
          })}
        </>
      )}

      {/* Probe Panel Deploy / Migrate Wizard Body */}
      {isProbePanel && (
        <>
          <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
            {payload.mode === 'migrate'
              ? t('setup.drawer.panelIntroMigrate', {
                  current: effectiveProbePanel?.targetLabel || 'Hub',
                })
              : t('setup.drawer.panelIntroDeploy')}
          </p>

          <div
            className="flex flex-col gap-2 rounded-[9px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5"
            data-testid="setup-card-panel-targets"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
              <span>{t('setup.drawer.panelCardTitle')}</span>
              {excludedHosts.length > 0 && (
                <Badge variant="success" className="text-[10px]">
                  {t('setup.drawer.panelBlockedCount', { count: excludedHosts.length })}
                </Badge>
              )}
            </div>

            {/* Cloudflare Workers Option */}
            <button
              type="button"
              disabled={Boolean(deployingTarget)}
              data-testid="setup-card-target-cloudflare"
              onClick={() => void handleDeployToCloudflare()}
              className={`flex w-full cursor-pointer items-center justify-between gap-2.5 rounded-[8px] border px-2.5 py-2 text-left transition-colors disabled:opacity-60 ${
                effectiveProbePanel?.activeBackend === 'cloudflare' ||
                effectiveProbePanel?.activeBackend === 'cfsm'
                  ? 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)]'
                  : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/40'
              }`}
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  <CloudIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
                  <span>{t('setup.drawer.panelCfTitle')}</span>
                </div>
                <div className="mt-0.5 text-[11px] text-[var(--rh-text-muted)]">
                  {cfReady
                    ? t('setup.drawer.panelCfReadyDesc')
                    : cfPartial
                      ? t('setup.drawer.panelCfPartialDesc')
                      : t('setup.drawer.panelCfMissingDesc')}
                </div>
              </div>
              <Badge
                variant={
                  effectiveProbePanel?.activeBackend === 'cloudflare' ||
                  effectiveProbePanel?.activeBackend === 'cfsm'
                    ? 'success'
                    : cfReady
                      ? 'primary'
                      : 'warning'
                }
                className="shrink-0 text-[10px]"
              >
                {deployingTarget === 'cloudflare'
                  ? t('setup.drawer.panelDeploying')
                  : effectiveProbePanel?.activeBackend === 'cloudflare' ||
                      effectiveProbePanel?.activeBackend === 'cfsm'
                    ? t('setup.drawer.panelCurrentBadge')
                    : cfReady
                      ? payload.mode === 'migrate'
                        ? t('setup.drawer.panelMigrateCta')
                        : t('setup.drawer.panelDeployCta')
                      : cfPartial
                        ? t('setup.drawer.panelUpgradeCfCta')
                        : t('setup.drawer.panelSetupCfCta')}
              </Badge>
            </button>

            {/* Eligible Public-IP Hosts */}
            {eligibleHosts.length > 0 ? (
              eligibleHosts.map((h) => {
                const name = hostDisplayName(h);
                const reasonText = hostReason(locale, h);
                const isDeployingThis = deployingTarget === h.hostId;
                return (
                  <button
                    key={h.hostId}
                    type="button"
                    disabled={Boolean(deployingTarget)}
                    data-testid={`setup-card-target-host-${h.hostId}`}
                    onClick={() => void handleDeployToHost(h)}
                    className="flex w-full cursor-pointer items-center justify-between gap-2.5 rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-left transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/40 disabled:opacity-60"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                        <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" aria-hidden="true" />
                        <span className="truncate">
                          {t('setup.drawer.panelVpsPrefix', { name })}
                        </span>
                      </div>
                      {reasonText && (
                        <div className="mt-0.5 text-[11px] text-[var(--rh-text-muted)]">
                          {reasonText}
                        </div>
                      )}
                    </div>
                    <Badge variant="primary" className="shrink-0 text-[10px]">
                      {isDeployingThis
                        ? t('setup.drawer.panelDeploying')
                        : payload.mode === 'migrate'
                          ? t('setup.drawer.panelMigrateCta')
                          : t('setup.drawer.panelDeployCta')}
                    </Badge>
                  </button>
                );
              })
            ) : (
              <div className="rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
                {t('setup.drawer.panelNoEligibleVps')}
              </div>
            )}

            {/* Excluded NAT / Low-Spec Hosts Box */}
            {excludedHosts.length > 0 && (
              <div
                className="rounded-[8px] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-2 text-[11px] text-[var(--rh-text-muted)]"
                data-testid="setup-card-excluded-hosts"
              >
                <div className="mb-1 flex items-center gap-1.5 font-semibold text-[var(--rh-text-secondary)]">
                  <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" aria-hidden="true" />
                  <span>{t('setup.drawer.panelExcludedTitle')}</span>
                </div>
                <div className="flex flex-col gap-0.5">
                  {excludedHosts.map((h) => (
                    <div key={h.hostId} data-testid={`setup-card-excluded-${h.hostId}`}>
                      <span className="font-medium text-[var(--rh-text-primary)]">
                        {hostDisplayName(h)}
                      </span>
                      <span>{': '}</span>
                      <span>{hostReason(locale, h)}</span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {onOpenProbeHubSettings && (
              <div className="flex justify-end pt-0.5">
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="setup-card-open-probe-settings"
                  onClick={onOpenProbeHubSettings}
                  className="gap-1 text-[11px] text-[var(--rh-text-secondary)]"
                >
                  <span>{t('setup.drawer.panelOpenSettingsBtn')}</span>
                  <ArrowRightIcon className="h-3 w-3" aria-hidden="true" />
                </Button>
              </div>
            )}
          </div>

          {panelResult && (
            <div
              data-testid={panelResult.ok ? 'setup-card-panel-success' : 'setup-card-panel-error'}
              className={`flex flex-col gap-1 rounded-[9px] border p-2.5 text-[11.5px] ${
                panelResult.ok
                  ? 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)]'
                  : 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)]'
              }`}
            >
              <div className="flex items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                {panelResult.ok ? (
                  <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" aria-hidden="true" />
                ) : (
                  <XCircleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" aria-hidden="true" />
                )}
                <span>
                  {panelResult.ok
                    ? panelResult.migrated
                      ? t('setup.drawer.panelMigrateSuccess')
                      : t('setup.drawer.panelDeploySuccess')
                    : panelResult.targetLabel}
                </span>
              </div>
              <div className="text-[var(--rh-text-secondary)]">{panelResult.message}</div>
            </div>
          )}
        </>
      )}
    </div>
  );
}

export const InlineSetupWizardCard = memo(InlineSetupWizardCardImpl);
InlineSetupWizardCard.displayName = 'InlineSetupWizardCard';
