import {
  CheckCircle2Icon,
  ChevronDownIcon,
  ChevronUpIcon,
  CpuIcon,
  Loader2,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  TerminalSquareIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  Input,
  SecretInput,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsList,
  TabsTab,
} from '@/components/ui';
import type { MagpieStatus, ModelsDevCatalog, ProviderModelProbeResult } from '@/lib/agent-types';
import { AgentApi, VaultApi } from '@/lib/bridge';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  normalizeAgentAutonomy,
  type AgentCapabilities,
  type ProviderConfig,
  type Settings,
} from '@/lib/settings-schema';

function tFallback(locale: string, key: string, zh: string, en: string): string {
  const resolved = translate(locale, key);
  if (resolved !== key) return resolved;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zh : en;
}

export interface HighRiskPatchOptions {
  orphanSecretRefOnReject?: string;
}

export interface AgentSettingsTabProps {
  settings: Settings;
  locale: string;
  onProposeHighRiskPatch: (
    ops: Array<{ path: string; value: unknown }>,
    options?: HighRiskPatchOptions,
  ) => void | Promise<void>;
  onLowRiskPatch?: (ops: Array<{ path: string; value: unknown }>) => void | Promise<void>;
}

const ROUTE_NONE = '__none__';
const CATALOG_COLLAPSED_LIMIT = 8;

const PROVIDER_KINDS: ProviderConfig['kind'][] = [
  'opencode-go',
  'ollama-cloud',
  'openai-compat',
  'anthropic-compat',
  'magpie',
];

const CAPABILITY_ITEMS: Array<{
  key: keyof AgentCapabilities;
  labelKey: string;
  riskKey: string;
  riskTone: 'success' | 'primary' | 'warning' | 'danger';
}> = [
  { key: 'uiNav', labelKey: 'core.agent.cap.uiNav', riskKey: 'core.agent.cap.risk.lowImpact', riskTone: 'success' },
  { key: 'settingsPatch', labelKey: 'core.agent.cap.settingsPatch', riskKey: 'core.agent.cap.risk.hitlGated', riskTone: 'warning' },
  { key: 'vpsRead', labelKey: 'core.agent.cap.vpsRead', riskKey: 'core.agent.cap.risk.readOnly', riskTone: 'success' },
  { key: 'vpsManage', labelKey: 'core.agent.cap.vpsManage', riskKey: 'core.agent.cap.risk.vaultGated', riskTone: 'warning' },
  { key: 'vaultInput', labelKey: 'core.agent.cap.vaultInput', riskKey: 'core.agent.cap.risk.zeroTrust', riskTone: 'primary' },
  { key: 'logSearch', labelKey: 'core.agent.cap.logSearch', riskKey: 'core.agent.cap.risk.readOnly', riskTone: 'success' },
  { key: 'workflowEdit', labelKey: 'core.agent.cap.workflowEdit', riskKey: 'core.agent.cap.risk.preview', riskTone: 'primary' },
  { key: 'workflowDispatch', labelKey: 'core.agent.cap.workflowDispatch', riskKey: 'core.agent.cap.risk.hitlGated', riskTone: 'warning' },
  { key: 'sshExec', labelKey: 'core.agent.cap.sshExec', riskKey: 'core.agent.cap.risk.hitlGated', riskTone: 'warning' },
  { key: 'sftpTransfer', labelKey: 'core.agent.cap.sftpTransfer', riskKey: 'core.agent.cap.risk.highRisk', riskTone: 'danger' },
  { key: 'apiConnectors', labelKey: 'core.agent.cap.apiConnectors', riskKey: 'core.agent.cap.manualOptInBadge', riskTone: 'danger' },
  { key: 'subscriptionRead', labelKey: 'core.agent.cap.subscriptionRead', riskKey: 'core.agent.cap.risk.readOnly', riskTone: 'success' },
  { key: 'subscriptionManage', labelKey: 'core.agent.cap.subscriptionManage', riskKey: 'core.agent.cap.risk.hitlGated', riskTone: 'warning' },
];

export function AgentSettingsTab({
  settings,
  locale,
  onProposeHighRiskPatch,
  onLowRiskPatch,
}: AgentSettingsTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const [magpie, setMagpie] = useState<MagpieStatus | null>(null);
  const [catalog, setCatalog] = useState<ModelsDevCatalog | null>(null);
  const [probingMagpie, setProbingMagpie] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [savingProvider, setSavingProvider] = useState(false);
  const [savingRouting, setSavingRouting] = useState(false);
  const [catalogSearch, setCatalogSearch] = useState('');
  const [catalogExpanded, setCatalogExpanded] = useState(false);

  // Provider editor state
  const [showAddProvider, setShowAddProvider] = useState(false);
  const [editingProviderId, setEditingProviderId] = useState<string | null>(null);
  const [provId, setProvId] = useState('custom-anth');
  const [provKind, setProvKind] = useState<ProviderConfig['kind']>('anthropic-compat');
  const [provEndpoint, setProvEndpoint] = useState('https://api.anthropic.com/v1');
  const [provModels, setProvModels] = useState('claude-sonnet-4');
  const [provApiKey, setProvApiKey] = useState('');
  const [provError, setProvError] = useState('');
  const [probingModels, setProbingModels] = useState(false);
  const [probeResult, setProbeResult] = useState<ProviderModelProbeResult | null>(null);
  const [probeError, setProbeError] = useState('');

  // Sub-tab grouping keeps the (large) settings surface scannable instead of
  // stacking providers + routing + catalog + policy + 13 capabilities on one page.
  const [subTab, setSubTab] = useState<'providers' | 'runtime' | 'catalog' | 'advanced'>('providers');

  // Delete provider confirm state
  const [deleteProviderId, setDeleteProviderId] = useState<string | null>(null);

  // Routing editor state
  const [primaryRoute, setPrimaryRoute] = useState(settings.agent.routing.primary);
  const [fallbackRoute, setFallbackRoute] = useState(settings.agent.routing.fallback || '');
  const [patrolRoute, setPatrolRoute] = useState(settings.agent.routing.patrolModel || '');

  // Tool loop cap state (0 = unlimited DSH mode, RiskLow)
  const committedMaxToolRounds = settings.agent.maxToolRounds ?? 0;
  const [maxToolRoundsInput, setMaxToolRoundsInput] = useState(String(committedMaxToolRounds));
  const [maxToolRoundsError, setMaxToolRoundsError] = useState('');
  const [savingMaxToolRounds, setSavingMaxToolRounds] = useState(false);

  useEffect(() => {
    setPrimaryRoute(settings.agent.routing.primary);
    setFallbackRoute(settings.agent.routing.fallback || '');
    setPatrolRoute(settings.agent.routing.patrolModel || '');
  }, [settings.agent.routing]);

  useEffect(() => {
    setMaxToolRoundsInput(String(committedMaxToolRounds));
    setMaxToolRoundsError('');
  }, [committedMaxToolRounds]);

  // Wipe transient API key on unmount
  useEffect(() => {
    return () => {
      setProvApiKey('');
    };
  }, []);

  useEffect(() => {
    let active = true;
    void (async () => {
      try {
        const [mp, cat] = await Promise.all([
          AgentApi.probeMagpie(),
          AgentApi.listCatalogProviders(),
        ]);
        if (!active) return;
        setMagpie(mp);
        setCatalog(cat);
      } catch {
        // ignore initial offline probe
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  const providerKindLabel = (kind: string): string => {
    const key = `core.agent.settings.kind.${kind}`;
    const resolved = t(key);
    return resolved === key ? kind : resolved;
  };

  const routeLabel = (val: string): string => {
    if (!val) return t('core.agent.settings.routeNone');
    return val;
  };

  const totalCapCount = CAPABILITY_ITEMS.length;
  const activeCapCount = CAPABILITY_ITEMS.filter((item) => Boolean(settings.agent.capabilities[item.key])).length;

  const sortedProviders = useMemo(() => {
    const entries = Object.entries(settings.agent.providers);
    return entries.sort(([idA, a], [idB, b]) => {
      const pinA = a.kind === 'magpie' && magpie?.detected ? -1 : 0;
      const pinB = b.kind === 'magpie' && magpie?.detected ? -1 : 0;
      if (pinA !== pinB) return pinA - pinB;
      if (a.priority !== b.priority) return a.priority - b.priority;
      return idA.localeCompare(idB);
    });
  }, [settings.agent.providers, magpie]);

  const filteredCatalogProviders = useMemo(() => {
    if (!catalog) return [];
    const q = catalogSearch.trim().toLowerCase();
    if (!q) return catalog.providers;
    return catalog.providers.filter(
      (p) =>
        p.id.toLowerCase().includes(q) ||
        p.name.toLowerCase().includes(q) ||
        p.models.some((m) => m.id.toLowerCase().includes(q) || m.name.toLowerCase().includes(q)),
    );
  }, [catalog, catalogSearch]);

  const closeProviderForm = () => {
    setShowAddProvider(false);
    setEditingProviderId(null);
    setProbeResult(null);
    setProbeError('');
    setProvApiKey('');
  };

  const openEditProvider = (id: string, p: ProviderConfig) => {
    setProbeResult(null);
    setProbeError('');
    setEditingProviderId(id);
    setProvId(id);
    setProvKind(p.kind);
    setProvEndpoint(p.endpoint);
    setProvModels((p.models ?? []).join(', '));
    setProvApiKey('');
    setProvError('');
    setShowAddProvider(true);
  };

  const handleToggleProviderEnabled = async (id: string, nextEnabled: boolean) => {
    const target = settings.agent.providers[id];
    if (!target) return;
    const nextProviders: Record<string, ProviderConfig> = {
      ...settings.agent.providers,
      [id]: { ...target, enabled: nextEnabled },
    };
    await onProposeHighRiskPatch([{ path: 'agent.providers', value: nextProviders }]);
  };

  const handleConfirmDeleteProvider = async () => {
    if (!deleteProviderId) return;
    const id = deleteProviderId;
    const nextProviders: Record<string, ProviderConfig> = { ...settings.agent.providers };
    delete nextProviders[id];
    const ops: Array<{ path: string; value: unknown }> = [
      { path: 'agent.providers', value: nextProviders },
    ];
    const remainingIds = Object.keys(nextProviders);
    const nextRouting = { ...settings.agent.routing };
    let routingChanged = false;
    if (nextRouting.primary === id) {
      nextRouting.primary = remainingIds[0] || '';
      routingChanged = true;
    }
    if (nextRouting.fallback === id) {
      nextRouting.fallback = '';
      routingChanged = true;
    }
    if (nextRouting.patrolModel === id) {
      nextRouting.patrolModel = '';
      routingChanged = true;
    }
    if (routingChanged) {
      ops.push({ path: 'agent.routing', value: nextRouting });
    }
    setDeleteProviderId(null);
    await onProposeHighRiskPatch(ops);
  };

  const handleProbeMagpie = async () => {
    if (probingMagpie) return;
    setProvError('');
    setProbingMagpie(true);
    try {
      const res = await AgentApi.probeMagpie();
      setMagpie(res);
    } catch (e) {
      setProvError(e instanceof Error ? e.message : String(e));
    } finally {
      setProbingMagpie(false);
    }
  };

  const handleSyncModelsDev = async () => {
    if (syncing) return;
    setSyncing(true);
    setProvError('');
    try {
      const res = await AgentApi.syncModelsDev();
      setCatalog(res);
    } catch (e) {
      setProvError(e instanceof Error ? e.message : String(e));
    } finally {
      setSyncing(false);
    }
  };

  const handleProbeModels = async () => {
    if (probingModels) return;
    setProbeError('');
    setProbeResult(null);
    const ep = provEndpoint.trim();
    if (!ep) {
      setProbeError(t('core.agent.settings.probeModelsNoEndpoint'));
      return;
    }
    setProbingModels(true);
    try {
      // Uses the transient key typed above if present; otherwise falls back to the
      // stored vault ref (edit mode) so a saved provider can be re-probed without
      // retyping the secret.
      const input = {
        endpoint: ep,
        kind: provKind,
        ...(provApiKey.trim() ? { apiKey: provApiKey.trim() } : {}),
        ...(!provApiKey.trim() && editingProviderId
          ? { secretRef: settings.agent.providers[editingProviderId]?.secretRef || '' }
          : {}),
      };
      const res = await AgentApi.probeProviderModels(input);
      setProbeResult(res);
      if (res.ok && res.models.length > 0) {
        setProvModels(res.models.join(', '));
      }
    } catch (e) {
      setProbeError(e instanceof Error ? e.message : String(e));
    } finally {
      setProbingModels(false);
    }
  };

  const probeHintText = (hint?: string): string => {
    switch (hint) {
      case 'auth_rejected':
        return t('core.agent.settings.probeModelsHintAuth');
      case 'models_endpoint_not_found':
        return t('core.agent.settings.probeModelsHint404');
      case 'ssrf_blocked':
        return t('core.agent.settings.probeModelsHintSsrf');
      case 'network_error':
        return t('core.agent.settings.probeModelsHintNet');
      case 'malformed_response':
        return t('core.agent.settings.probeModelsHintBad');
      default:
        return '';
    }
  };

  const handleProposeProvider = async () => {
    if (savingProvider) return;
    setProvError('');
    const id = (editingProviderId ?? provId).trim();
    const ep = provEndpoint.trim();
    if (!id) {
      setProvError(t('core.agent.settings.errProviderIdRequired'));
      return;
    }
    if (!/^https?:\/\/.+/.test(ep)) {
      setProvError(t('core.agent.settings.errEndpointInvalid'));
      return;
    }

    setSavingProvider(true);
    let newlyCreatedRef = '';
    try {
      let secretRef = settings.agent.providers[id]?.secretRef || '';
      if (provApiKey.trim()) {
        const meta = await VaultApi.create({
          scope: 'providers',
          label: `API Key: ${id}`,
          kind: 'llm_api_key',
          secret: provApiKey.trim(),
        });
        secretRef = meta.ref;
        newlyCreatedRef = meta.ref;
        setProvApiKey('');
      }

      const models = provModels
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);

      const existing = settings.agent.providers[id];
      const nextProviders: Record<string, ProviderConfig> = {
        ...settings.agent.providers,
        [id]: {
          kind: provKind,
          endpoint: ep,
          ...(secretRef ? { secretRef } : {}),
          enabled: existing ? existing.enabled : true,
          priority: existing?.priority ?? Object.keys(settings.agent.providers).length + 1,
          models: models.length > 0 ? models : ['default'],
        },
      };
      await onProposeHighRiskPatch(
        [{ path: 'agent.providers', value: nextProviders }],
        newlyCreatedRef ? { orphanSecretRefOnReject: newlyCreatedRef } : undefined,
      );
      closeProviderForm();
    } catch (e) {
      if (newlyCreatedRef) {
        await VaultApi.delete(newlyCreatedRef).catch(() => {});
      }
      setProvError(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingProvider(false);
    }
  };

  const handleSaveRouting = async () => {
    if (savingRouting) return;
    setSavingRouting(true);
    try {
      await onProposeHighRiskPatch([
        {
          path: 'agent.routing',
          value: {
            primary: primaryRoute,
            fallback: fallbackRoute,
            patrolModel: patrolRoute,
          },
        },
      ]);
    } finally {
      setSavingRouting(false);
    }
  };

  const handleSaveMaxToolRounds = async () => {
    if (savingMaxToolRounds) return;
    const raw = maxToolRoundsInput.trim();
    if (!/^\d+$/.test(raw)) {
      setMaxToolRoundsError(t('core.agent.maxToolRoundsErrRange'));
      return;
    }
    const parsed = Number(raw);
    if (!Number.isInteger(parsed) || parsed < 0 || parsed > 500) {
      setMaxToolRoundsError(t('core.agent.maxToolRoundsErrRange'));
      return;
    }
    setMaxToolRoundsError('');
    setSavingMaxToolRounds(true);
    try {
      const applyLowRisk = onLowRiskPatch ?? onProposeHighRiskPatch;
      await applyLowRisk([{ path: 'agent.maxToolRounds', value: parsed }]);
    } finally {
      setSavingMaxToolRounds(false);
    }
  };

  const providerIds = Object.keys(settings.agent.providers);
  const magpieSourceLabel = (() => {
    const src = magpie?.discoverySource?.trim();
    if (!src) return '';
    const key = `core.agent.settings.magpieSource.${src}`;
    const resolved = t(key);
    return resolved === key ? '' : resolved;
  })();
  const magpieVersionLabel = (() => {
    const raw = (magpie?.version || '').trim();
    if (!raw) return '';
    const prefixed = raw.startsWith('v') || raw.startsWith('V') ? raw : `v${raw}`;
    return stripCjkInMono(prefixed);
  })();

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="agent-settings-tab">
      {/* Sub-tab navigation: the settings surface is too large for one scroll page. */}
      <Tabs value={subTab} onValueChange={(v) => v && setSubTab(v as typeof subTab)}>
        <TabsList variant="segmented" aria-label={t('core.agent.settings.subtab.providers')}>
          <TabsTab value="providers" variant="segmented" data-testid="agent-subtab-providers">
            {t('core.agent.settings.subtab.providers')}
          </TabsTab>
          <TabsTab value="runtime" variant="segmented" data-testid="agent-subtab-runtime">
            {t('core.agent.settings.subtab.runtime')}
          </TabsTab>
          <TabsTab value="catalog" variant="segmented" data-testid="agent-subtab-catalog">
            {t('core.agent.settings.subtab.catalog')}
          </TabsTab>
          <TabsTab value="advanced" variant="segmented" data-testid="agent-subtab-advanced">
            {t('core.agent.settings.subtab.advanced')}
          </TabsTab>
        </TabsList>
      </Tabs>

      {/* === Providers sub-tab: Magpie discovery + provider table + routing === */}
      <div className="flex flex-col gap-3" hidden={subTab !== 'providers'} data-testid="agent-pane-providers">
      {/* 1. Magpie Discovery + Provider Table + Routing */}
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center gap-2">
            <CpuIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
            <CardTitle>{t('core.agent.providers')}</CardTitle>
            {magpie?.detected ? (
              <>
                <Badge variant="success" data-testid="agent-magpie-status-badge">
                  {t('core.agent.settings.magpieDetected')}
                </Badge>
                {magpieSourceLabel && (
                  <Badge variant="neutral" className="text-[10.5px]" data-testid="agent-magpie-source-badge">
                    {magpieSourceLabel}
                  </Badge>
                )}
                {magpieVersionLabel && (
                  <Badge variant="neutral" className="mono text-[10.5px]" data-testid="agent-magpie-version-badge">
                    {magpieVersionLabel}
                  </Badge>
                )}
              </>
            ) : (
              <Badge variant="neutral" data-testid="agent-magpie-status-badge">
                {t('core.agent.settings.magpieOffline')}
              </Badge>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant="outline"
              disabled={probingMagpie}
              aria-label={t('core.agent.settings.probeMagpie')}
              data-testid="agent-probe-magpie-btn"
              onClick={() => void handleProbeMagpie()}
            >
              {probingMagpie && <Loader2 className="h-3 w-3 animate-spin" />}
              {t('core.agent.settings.probeMagpie')}
            </Button>
            <Button
              size="xs"
              variant="primary"
              disabled={syncing}
              aria-label={t('core.agent.settings.syncModelsDev')}
              data-testid="agent-sync-modelsdev-btn"
              onClick={() => void handleSyncModelsDev()}
            >
              <RefreshCwIcon className={`h-3 w-3 ${syncing ? 'animate-spin' : ''}`} />
              {t('core.agent.settings.syncModelsDev')}
              {catalog ? ` (${catalog.providerCount})` : ''}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-3">
          {provError && (
            <Alert variant="danger" data-testid="agent-provider-form-error">
              <span className="min-w-0 flex-1">{provError}</span>
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('core.agent.drawer.close')}
                onClick={() => setProvError('')}
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </Alert>
          )}

          {catalog?.syncWarning && (
            <Alert variant="warning" data-testid="agent-modelsdev-sync-warning">
              {t('core.agent.settings.syncWarn')}: <span className="mono">{stripCjkInMono(catalog.syncWarning)}</span>
            </Alert>
          )}

          {/* Configured Providers Table */}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('core.agent.colProvider')}</TableHead>
                <TableHead>{t('core.agent.colKind')}</TableHead>
                <TableHead>{t('core.agent.colEndpoint')}</TableHead>
                <TableHead>{t('core.agent.colSecretRef')}</TableHead>
                <TableHead>{t('core.agent.colStatus')}</TableHead>
                <TableHead>{t('core.vault.colActions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sortedProviders.map(([id, p]) => (
                <TableRow key={id} data-testid={`agent-provider-row-${id}`}>
                  <TableCell>
                    <span className="mono">{stripCjkInMono(id)}</span>
                    {p.kind === 'magpie' && magpie?.detected && (
                      <Badge variant="agent" className="ml-1.5 text-[10px]">
                        {t('core.agent.settings.localPrimaryBadge')}
                      </Badge>
                    )}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">{providerKindLabel(p.kind)}</TableCell>
                  <TableCell className="mono">
                    {stripCjkInMono(
                      p.kind === 'magpie' && magpie?.detected && magpie.endpoint
                        ? magpie.endpoint
                        : p.endpoint,
                    )}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    {p.secretRef ? (
                      <span className="mono whitespace-nowrap">{stripCjkInMono(p.secretRef)}</span>
                    ) : p.kind === 'magpie' ? (
                      <span className="mono whitespace-nowrap">local-none</span>
                    ) : (
                      <span className="whitespace-nowrap">{t('core.agent.settings.secretNone')}</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-2">
                      <Switch
                        checked={p.enabled}
                        data-risk-tier="high"
                        aria-label={t('core.agent.settings.toggleProviderAria', { id })}
                        data-testid={`agent-provider-toggle-${id}`}
                        onCheckedChange={(next) => void handleToggleProviderEnabled(id, next)}
                      />
                      <Badge variant={p.enabled ? 'success' : 'neutral'}>
                        {p.enabled ? t('core.agent.enabled') : t('core.agent.disabled')}
                      </Badge>
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-1">
                      <Button
                        size="xs"
                        variant="outline"
                        aria-label={t('core.agent.settings.editProviderAria', { id })}
                        data-testid={`agent-provider-edit-${id}`}
                        onClick={() => openEditProvider(id, p)}
                      >
                        <PencilIcon className="h-3 w-3" />
                      </Button>
                      <Button
                        size="xs"
                        variant="ghost"
                        aria-label={t('core.agent.settings.deleteProviderAria', { id })}
                        data-testid={`agent-provider-delete-${id}`}
                        onClick={() => setDeleteProviderId(id)}
                      >
                        <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-danger)]" />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>

          {/* Add / Edit Provider + Vault API Key Binding */}
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button
              size="xs"
              variant="outline"
              aria-label={t('core.agent.settings.addProvider')}
              data-testid="agent-add-provider-toggle-btn"
              onClick={() => {
                if (showAddProvider) {
                  closeProviderForm();
                } else {
                  setEditingProviderId(null);
                  setProvId('custom-anth');
                  setProvKind('anthropic-compat');
                  setProvEndpoint('https://api.anthropic.com/v1');
                  setProvModels('claude-sonnet-4');
                  setProvApiKey('');
                  setProvError('');
                  setShowAddProvider(true);
                }
              }}
            >
              <PlusIcon className="h-3 w-3" />
              {t('core.agent.settings.addProvider')}
            </Button>
          </div>

          {showAddProvider && (
            <div
              className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-3"
              data-testid="agent-provider-form"
            >
              <div className="rh-grid-2">
                <Input
                  aria-label={t('core.agent.settings.providerIdLabel')}
                  data-testid="agent-provider-id-input"
                  disabled={Boolean(editingProviderId)}
                  placeholder="e.g. custom-anth or opencode-go"
                  value={provId}
                  onChange={(e) => setProvId(e.target.value)}
                />
                <Select value={provKind} onValueChange={(v) => v && setProvKind(v as ProviderConfig['kind'])}>
                  <SelectTrigger aria-label={t('core.agent.settings.providerKindLabel')} data-testid="agent-provider-kind-select">
                    <SelectValue>{providerKindLabel(provKind)}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {PROVIDER_KINDS.map((k) => (
                      <SelectItem key={k} value={k}>
                        {providerKindLabel(k)}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </div>
              <div className="rh-grid-2">
                <Input
                  aria-label={t('core.agent.settings.providerEndpointLabel')}
                  data-testid="agent-provider-endpoint-input"
                  placeholder="https://api.example.com/v1"
                  value={provEndpoint}
                  onChange={(e) => setProvEndpoint(e.target.value)}
                />
                <Input
                  aria-label={t('core.agent.settings.providerModelsLabel')}
                  data-testid="agent-provider-models-input"
                  placeholder="claude-sonnet-4, glm-5"
                  value={provModels}
                  onChange={(e) => setProvModels(e.target.value)}
                />
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <SecretInput
                  aria-label={t('core.agent.settings.providerApiKeyLabel')}
                  data-testid="agent-provider-apikey-input"
                  placeholder={t('core.agent.settings.providerApiKeyPlaceholder')}
                  showLabel={t('core.agent.secret.showSecret')}
                  hideLabel={t('core.agent.secret.hideSecret')}
                  value={provApiKey}
                  onChange={(e) => setProvApiKey(e.target.value)}
                  wrapperClassName="min-w-[200px] flex-1"
                />
                <Button
                  size="sm"
                  variant="outline"
                  disabled={probingModels || savingProvider}
                  aria-label={t('core.agent.settings.probeModelsBtn')}
                  data-testid="agent-provider-probe-btn"
                  onClick={() => void handleProbeModels()}
                >
                  {probingModels ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <SearchIcon className="h-3.5 w-3.5" />
                  )}
                  {probingModels
                    ? t('core.agent.settings.probeModelsBusy')
                    : t('core.agent.settings.probeModelsBtn')}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={savingProvider}
                  onClick={closeProviderForm}
                >
                  {t('host.add.cancel')}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  disabled={savingProvider}
                  aria-label={t('core.agent.settings.saveProviderAria')}
                  data-testid="agent-provider-save-btn"
                  onClick={() => void handleProposeProvider()}
                >
                  {savingProvider && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t('core.agent.settings.saveProviderHitl')}
                </Button>
              </div>

              <div className="text-[11px] text-[var(--rh-text-muted)]" data-testid="agent-probe-key-hint">
                {t('core.agent.settings.probeModelsUseKey')}
              </div>

              {probeError && (
                <Alert variant="danger" data-testid="agent-probe-error">
                  <span className="min-w-0 flex-1">{probeError}</span>
                </Alert>
              )}

              {probeResult && (
                <div
                  className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2.5"
                  data-testid="agent-probe-result"
                  data-ok={probeResult.ok ? 'true' : 'false'}
                >
                  {probeResult.ok ? (
                    <>
                      <div className="flex flex-wrap items-center gap-1.5 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <CheckCircle2Icon className="h-3.5 w-3.5 text-[var(--rh-success)]" />
                        <span data-testid="agent-probe-summary">
                          {t('core.agent.settings.probeModelsOk', {
                            count: String(probeResult.models.length),
                            latency: String(probeResult.latencyMs),
                          })}
                        </span>
                        <Badge variant="neutral" className="mono text-[10px]">
                          {probeResult.authUsed}
                        </Badge>
                        <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(probeResult.modelsUrl)}
                        </span>
                      </div>
                      {probeResult.models.length > 0 ? (
                        <>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Button
                              size="xs"
                              variant="ghost"
                              data-testid="agent-probe-select-all"
                              onClick={() => setProvModels(probeResult.models.join(', '))}
                            >
                              {t('core.agent.settings.probeModelsPickAll')}
                            </Button>
                            <Button
                              size="xs"
                              variant="ghost"
                              data-testid="agent-probe-clear"
                              onClick={() => setProvModels('')}
                            >
                              {t('core.agent.settings.probeModelsClear')}
                            </Button>
                            <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                              {t('core.agent.settings.probeModelsSelected', {
                                count: String(
                                  provModels
                                    .split(',')
                                    .map((v) => v.trim())
                                    .filter(Boolean).length,
                                ),
                                total: String(probeResult.models.length),
                              })}
                            </span>
                          </div>
                          <div
                            className="flex max-h-[160px] flex-wrap content-start gap-1 overflow-y-auto"
                            data-testid="agent-probe-model-chips"
                          >
                            {probeResult.models.map((m) => {
                              const selected = provModels
                                .split(',')
                                .map((v) => v.trim())
                                .filter(Boolean)
                                .includes(m);
                              return (
                                <button
                                  key={m}
                                  type="button"
                                  data-testid={`agent-probe-model-${m}`}
                                  data-selected={selected ? 'true' : 'false'}
                                  className={`mono cursor-pointer rounded-[var(--rh-radius-sm)] border px-1.5 py-0.5 text-[10.5px] transition-colors ${
                                    selected
                                      ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-text-primary)]'
                                      : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary-border)]'
                                  }`}
                                  onClick={() => {
                                    const current = provModels
                                      .split(',')
                                      .map((v) => v.trim())
                                      .filter(Boolean);
                                    const next = selected
                                      ? current.filter((v) => v !== m)
                                      : [...current, m];
                                    setProvModels(next.join(', '));
                                  }}
                                >
                                  {stripCjkInMono(m)}
                                </button>
                              );
                            })}
                          </div>
                        </>
                      ) : (
                        <div
                          className="text-[11px] text-[var(--rh-text-muted)]"
                          data-testid="agent-probe-empty"
                        >
                          {t('core.agent.settings.probeModelsEmpty')}
                        </div>
                      )}
                    </>
                  ) : (
                    <div className="flex flex-col gap-1 text-[11.5px]" data-testid="agent-probe-failure">
                      <span className="text-[var(--rh-danger)]">
                        {t('core.agent.settings.probeModelsFailed', {
                          error: probeResult.error || 'unknown',
                        })}
                      </span>
                      {probeHintText(probeResult.hint) && (
                        <span className="text-[var(--rh-text-secondary)]">
                          {probeHintText(probeResult.hint)}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          {/* Primary / Fallback / Patrol Routing */}
          <div className="flex flex-col gap-2.5 border-t border-[var(--rh-border-subtle)] pt-3">
            <div className="grid grid-cols-1 gap-2.5 @[480px]:grid-cols-3">
              <div className="flex min-w-0 flex-col gap-1">
                <span className="truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  {t('core.agent.settings.primaryRoute')}
                </span>
                <Select value={primaryRoute} onValueChange={(v) => v && setPrimaryRoute(v)}>
                  <SelectTrigger
                    aria-label={t('core.agent.settings.primaryRoute')}
                    data-testid="agent-routing-primary-select"
                    className="w-full min-w-0"
                  >
                    <SelectValue>{routeLabel(primaryRoute)}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {providerIds.map((pid) => (
                      <SelectItem key={pid} value={pid}>{pid}</SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </div>
              <div className="flex min-w-0 flex-col gap-1">
                <span className="truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  {t('core.agent.settings.fallbackRoute')}
                </span>
                <Select
                  value={fallbackRoute || ROUTE_NONE}
                  onValueChange={(v) => setFallbackRoute(!v || v === ROUTE_NONE ? '' : v)}
                >
                  <SelectTrigger
                    aria-label={t('core.agent.settings.fallbackRoute')}
                    data-testid="agent-routing-fallback-select"
                    className="w-full min-w-0"
                  >
                    <SelectValue>{routeLabel(fallbackRoute)}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value={ROUTE_NONE}>{t('core.agent.settings.routeNone')}</SelectItem>
                    {providerIds.map((pid) => (
                      <SelectItem key={pid} value={pid}>{pid}</SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </div>
              <div className="flex min-w-0 flex-col gap-1">
                <span className="truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  {t('core.agent.settings.patrolRoute')}
                </span>
                <Select
                  value={patrolRoute || ROUTE_NONE}
                  onValueChange={(v) => setPatrolRoute(!v || v === ROUTE_NONE ? '' : v)}
                >
                  <SelectTrigger
                    aria-label={t('core.agent.settings.patrolRoute')}
                    data-testid="agent-routing-patrol-select"
                    className="w-full min-w-0"
                  >
                    <SelectValue>{routeLabel(patrolRoute)}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value={ROUTE_NONE}>{t('core.agent.settings.routeNone')}</SelectItem>
                    {providerIds.map((pid) => (
                      <SelectItem key={pid} value={pid}>{pid}</SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </div>
            </div>
            <div className="flex justify-end">
              <Button
                size="sm"
                variant="outline"
                disabled={savingRouting}
                aria-label={t('core.agent.settings.saveRouting')}
                data-testid="agent-routing-save-btn"
                onClick={() => void handleSaveRouting()}
              >
                {savingRouting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.agent.settings.saveRouting')}
              </Button>
            </div>
          </div>

        </CardContent>
      </Card>

      </div>

      {/* === Runtime sub-tab: autonomy + tool loop + capabilities === */}
      <div className="flex flex-col gap-3" hidden={subTab !== 'runtime'} data-testid="agent-pane-runtime">
      {/* 2. Autonomy & Tool Loop Limit */}
      <Card>
        <CardHeader>
          <CardTitle>{t('core.agent.autonomy')}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0 flex-1 space-y-1 text-[12px] text-[var(--rh-text-secondary)]">
            <div>{t('core.agent.autonomyDesc')}</div>
            <div className="text-[11px] text-[var(--rh-text-muted)]">
              {(() => {
                const mode = normalizeAgentAutonomy(settings.agent.autonomy);
                if (mode === 'auto_ops') {
                  return tFallback(
                    locale,
                    'core.agent.autonomy.autoOpsDesc',
                    '只读检查与常规可逆单机变更全自动执行并留痕备份；高危删除、凭据安全与多机批量写入依然严格拦截确认。',
                    'Auto-runs read-only checks and routine reversible single-host ops with backups; destructive, credential, security, and multi-host writes still require confirmation.',
                  );
                }
                if (mode === 'strict') {
                  return tFallback(
                    locale,
                    'core.agent.autonomy.strictDesc',
                    '只读检查自动放行；常规单机写入先弹窗确认（支持批准后本会话免批该主机）；高危操作始终严格确认。',
                    'Auto-runs read-only checks; asks before routine single-host writes (with optional session grant for that host); always confirms high-risk operations.',
                  );
                }
                return tFallback(
                  locale,
                  'core.agent.autonomy.smartDesc',
                  '只读检查与常规可逆单机操作自动放行免打扰（文件写入自动留 .bak 备份）；仅高危删除、凭据安全、重启断网与多机批量写入弹窗确认。',
                  'Auto-runs read-only checks and routine reversible single-host ops (with .bak backups); only confirms destructive, credential, power/firewall, or multi-host writes.',
                );
              })()}
            </div>
          </div>
          <div className="w-[240px]">
            <Select
              value={normalizeAgentAutonomy(settings.agent.autonomy)}
              onValueChange={(val) =>
                val && void onProposeHighRiskPatch([{ path: 'agent.autonomy', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.agent.autonomy')} data-testid="agent-autonomy-select">
                <SelectValue>
                  {(() => {
                    const mode = normalizeAgentAutonomy(settings.agent.autonomy);
                    if (mode === 'auto_ops') {
                      return tFallback(locale, 'core.agent.autonomy.autoOps', '自动运维', 'Auto Ops');
                    }
                    if (mode === 'strict') {
                      return tFallback(locale, 'core.agent.autonomy.strict', '严格确认', 'Strict');
                    }
                    return tFallback(
                      locale,
                      'core.agent.autonomy.smart',
                      '智能免打扰（推荐）',
                      'Smart (Recommended)',
                    );
                  })()}
                </SelectValue>
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="smart">
                  {tFallback(
                    locale,
                    'core.agent.autonomy.smart',
                    '智能免打扰（推荐）',
                    'Smart (Recommended)',
                  )}
                </SelectItem>
                <SelectItem value="auto_ops">
                  {tFallback(locale, 'core.agent.autonomy.autoOps', '自动运维', 'Auto Ops')}
                </SelectItem>
                <SelectItem value="strict">
                  {tFallback(locale, 'core.agent.autonomy.strict', '严格确认', 'Strict')}
                </SelectItem>
              </SelectPopup>
            </Select>
          </div>
          </div>

          <div className="flex flex-wrap items-start justify-between gap-3 border-t border-[var(--rh-border-subtle)] pt-3">
            <div className="min-w-0 flex-1 space-y-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('core.agent.maxToolRounds')}
                </span>
                {committedMaxToolRounds === 0 && (
                  <Badge variant="agent" className="text-[10px]" data-testid="agent-max-tool-rounds-badge">
                    {t('core.agent.maxToolRoundsUnlimitedBadge')}
                  </Badge>
                )}
              </div>
              <div className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('core.agent.maxToolRoundsDesc')}
              </div>
              <div className="mono text-[11px] text-[var(--rh-text-muted)]">agent.maxToolRounds</div>
              {maxToolRoundsError && (
                <div
                  className="text-[11px] text-[var(--rh-danger)]"
                  data-testid="agent-max-tool-rounds-error"
                >
                  {maxToolRoundsError}
                </div>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <Input
                type="number"
                min={0}
                max={500}
                step={1}
                aria-label={t('core.agent.maxToolRounds')}
                data-testid="agent-max-tool-rounds-input"
                data-risk-tier="low"
                value={maxToolRoundsInput}
                onChange={(e) => {
                  setMaxToolRoundsInput(e.target.value);
                  if (maxToolRoundsError) setMaxToolRoundsError('');
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    void handleSaveMaxToolRounds();
                  }
                }}
                className="mono w-[96px]"
              />
              <Button
                size="sm"
                variant="outline"
                disabled={savingMaxToolRounds}
                aria-label={t('core.agent.maxToolRoundsSave')}
                data-testid="agent-max-tool-rounds-save-btn"
                onClick={() => void handleSaveMaxToolRounds()}
              >
                {savingMaxToolRounds && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.agent.maxToolRoundsSave')}
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* 3. Explicit Capabilities (13 switches) */}
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <CardTitle>{t('core.agent.capabilities')}</CardTitle>
            <Badge variant="agent" data-testid="agent-capabilities-count-badge">
              {activeCapCount}/{totalCapCount}
            </Badge>
          </div>
        </CardHeader>
        <CardContent className="grid grid-cols-1 gap-2.5 @[560px]:grid-cols-2">
          {CAPABILITY_ITEMS.map((item) => {
            const checked = Boolean(settings.agent.capabilities[item.key]);
            return (
              <div
                key={item.key}
                className="flex items-center justify-between gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 px-3 py-2.5"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="truncate text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                      {t(item.labelKey)}
                    </span>
                    <Badge variant={item.riskTone} className="shrink-0 text-[10px]">
                      {t(item.riskKey)}
                    </Badge>
                  </div>
                  <div className="mono mt-0.5 truncate text-[11px] text-[var(--rh-text-muted)]">
                    agent.capabilities.{item.key}
                  </div>
                </div>
                <Switch
                  checked={checked}
                  data-risk-tier="high"
                  aria-label={`${t('core.agent.settings.toggleCapability')} ${t(item.labelKey)}`}
                  onCheckedChange={(next) =>
                    void onProposeHighRiskPatch([{ path: `agent.capabilities.${item.key}`, value: next }])
                  }
                  data-testid={`cap-switch-${item.key}`}
                />
              </div>
            );
          })}
        </CardContent>
      </Card>

      </div>


      {/* === Model Catalog sub-tab: models.dev reference browser === */}
      <div className="flex flex-col gap-3" hidden={subTab !== 'catalog'} data-testid="agent-pane-catalog">
      <Card>
        <CardHeader>
          <CardTitle>{t('core.agent.settings.subtab.catalog')}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {/* Searchable, Collapsible models.dev Catalog Preview */}
          {catalog && (() => {
            const hasCatalogSearch = catalogSearch.trim().length > 0;
            const totalFiltered = filteredCatalogProviders.length;
            const canToggleCatalog = !hasCatalogSearch && totalFiltered > CATALOG_COLLAPSED_LIMIT;
            const visibleCatalogProviders =
              hasCatalogSearch || catalogExpanded
                ? filteredCatalogProviders
                : filteredCatalogProviders.slice(0, CATALOG_COLLAPSED_LIMIT);
            const hiddenCatalogCount = Math.max(0, totalFiltered - CATALOG_COLLAPSED_LIMIT);
            const useBoundedScrollBox =
              (catalogExpanded && totalFiltered > CATALOG_COLLAPSED_LIMIT) ||
              (hasCatalogSearch && totalFiltered > 0);
            const catalogSourceKey = `core.agent.settings.catalogSource.${(catalog.source || '').trim().toLowerCase()}`;
            const catalogSourceResolved = t(catalogSourceKey);
            const catalogSourceText =
              catalogSourceResolved === catalogSourceKey ? catalog.source : catalogSourceResolved;

            return (
              <div className="flex flex-col gap-2 border-t border-[var(--rh-border-subtle)] pt-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span
                    className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]"
                    data-testid="agent-modelsdev-summary"
                  >
                    {t('core.agent.settings.catalogSummary', {
                      source: catalogSourceText,
                      providers: catalog.providerCount,
                      models: catalog.modelCount,
                    })}
                  </span>
                  <Input
                    aria-label={t('core.agent.settings.filterCatalog')}
                    data-testid="agent-modelsdev-filter-input"
                    placeholder="opencode-go, deepseek..."
                    value={catalogSearch}
                    onChange={(e) => setCatalogSearch(e.target.value)}
                    className="h-7 w-full max-w-[240px] text-[11.5px]"
                  />
                </div>

                {visibleCatalogProviders.length === 0 ? (
                  <div
                    className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]"
                    data-testid="agent-modelsdev-empty"
                  >
                    {t('core.agent.settings.catalogNoMatches')}
                  </div>
                ) : (
                  <div
                    className={
                      useBoundedScrollBox
                        ? 'flex max-h-[220px] flex-wrap content-start gap-1.5 overflow-y-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-2'
                        : 'flex flex-wrap gap-1.5'
                    }
                    data-testid="agent-modelsdev-provider-chips"
                    data-expanded={catalogExpanded ? 'true' : 'false'}
                  >
                    {visibleCatalogProviders.map((cp) => (
                      <button
                        key={cp.id}
                        type="button"
                        aria-label={`${t('core.agent.settings.useCatalogProvider')} ${cp.id}`}
                        data-testid={`agent-catalog-provider-${cp.id}`}
                        className="flex cursor-pointer items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px] transition-colors hover:border-[var(--rh-primary-border)] hover:bg-[var(--rh-bg-elevated)]"
                        onClick={() => {
                          setEditingProviderId(null);
                          setProvId(cp.id);
                          setProvKind(
                            cp.id === 'opencode-go' || cp.id === 'ollama-cloud'
                              ? cp.id
                              : cp.id === 'anthropic'
                                ? 'anthropic-compat'
                                : 'openai-compat',
                          );
                          setProvEndpoint(cp.api || 'https://api.openai.com/v1');
                          setProvModels(cp.models.map((m) => m.id).join(', '));
                          setProvApiKey('');
                          setShowAddProvider(true);
                        }}
                      >
                        <span className="mono font-medium text-[var(--rh-text-primary)]">{stripCjkInMono(cp.id)}</span>
                        <Badge variant="neutral" className="mono text-[10px]">
                          {cp.models.length}
                        </Badge>
                      </button>
                    ))}
                  </div>
                )}

                {canToggleCatalog && (
                  <div className="flex items-center justify-start">
                    <Button
                      size="xs"
                      variant="ghost"
                      aria-expanded={catalogExpanded}
                      data-testid="agent-modelsdev-toggle-btn"
                      onClick={() => setCatalogExpanded((v) => !v)}
                      className="h-6 gap-1 px-2 text-[11px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                    >
                      {catalogExpanded ? (
                        <>
                          <ChevronUpIcon className="h-3.5 w-3.5 shrink-0" />
                          <span>{t('core.agent.settings.catalogCollapse')}</span>
                        </>
                      ) : (
                        <>
                          <ChevronDownIcon className="h-3.5 w-3.5 shrink-0" />
                          <span>
                            {t('core.agent.settings.catalogShowMore', { count: hiddenCatalogCount })}
                          </span>
                        </>
                      )}
                    </Button>
                  </div>
                )}
              </div>
            );
          })()}

        </CardContent>
      </Card>
      </div>

      {/* === Advanced sub-tab: external CLI placeholder (future) === */}
      <div className="flex flex-col gap-3" hidden={subTab !== 'advanced'} data-testid="agent-pane-advanced">
      {/* 4. External CLI v2 Planned Placeholder */}
      <Card data-testid="agent-external-cli-card">
        <CardHeader>
          <div className="flex items-center gap-2">
            <TerminalSquareIcon className="h-4 w-4 text-[var(--rh-text-muted)]" />
            <CardTitle>{t('core.agent.settings.externalCliTitle')}</CardTitle>
          </div>
          <Badge variant="neutral">{t('core.agent.settings.externalCliPlanned')}</Badge>
        </CardHeader>
        <CardContent>
          <p className="m-0 text-[12px] text-[var(--rh-text-secondary)]">
            {t('core.agent.settings.externalCliDesc')}
          </p>
        </CardContent>
      </Card>
      </div>

      <ConfirmDialog
        open={Boolean(deleteProviderId)}
        onOpenChange={(open) => {
          if (!open) setDeleteProviderId(null);
        }}
        title={t('core.agent.settings.deleteProviderTitle')}
        description={
          deleteProviderId
            ? t('core.agent.settings.deleteProviderDesc', { id: deleteProviderId })
            : ''
        }
        confirmLabel={t('core.vault.delete')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        onConfirm={handleConfirmDeleteProvider}
        testId="agent-provider-delete-confirm"
      />
    </div>
  );
}
