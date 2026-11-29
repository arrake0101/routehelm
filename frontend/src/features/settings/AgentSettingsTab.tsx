import { CpuIcon, KeyRoundIcon, PlusIcon, RefreshCwIcon, TerminalSquareIcon } from 'lucide-react';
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
  Input,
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
} from '@/components/ui';
import type { MagpieStatus, ModelsDevCatalog } from '@/lib/agent-types';
import { AgentApi, VaultApi } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { AgentCapabilities, ProviderConfig, Settings } from '@/lib/settings-schema';

export interface AgentSettingsTabProps {
  settings: Settings;
  locale: string;
  onProposeHighRiskPatch: (ops: Array<{ path: string; value: unknown }>) => void;
}

const CAPABILITY_ITEMS: Array<{
  key: keyof AgentCapabilities;
  labelKey: string;
  risk: string;
  manualOptIn?: boolean;
}> = [
  { key: 'uiNav', labelKey: 'core.agent.cap.uiNav', risk: 'low-impact' },
  { key: 'settingsPatch', labelKey: 'core.agent.cap.settingsPatch', risk: 'hitl-gated' },
  { key: 'vpsRead', labelKey: 'core.agent.cap.vpsRead', risk: 'read-only' },
  { key: 'vpsManage', labelKey: 'core.agent.cap.vpsManage', risk: 'vault-gated' },
  { key: 'vaultInput', labelKey: 'core.agent.cap.vaultInput', risk: 'zero-trust' },
  { key: 'logSearch', labelKey: 'core.agent.cap.logSearch', risk: 'read-only' },
  { key: 'workflowEdit', labelKey: 'core.agent.cap.workflowEdit', risk: 'preview' },
  { key: 'workflowDispatch', labelKey: 'core.agent.cap.workflowDispatch', risk: 'hitl-gated' },
  { key: 'sshExec', labelKey: 'core.agent.cap.sshExec', risk: 'hitl-gated' },
  { key: 'sftpTransfer', labelKey: 'core.agent.cap.sftpTransfer', risk: 'high-risk' },
  { key: 'apiConnectors', labelKey: 'core.agent.cap.apiConnectors', risk: 'manual-only', manualOptIn: true },
];

export function AgentSettingsTab({
  settings,
  locale,
  onProposeHighRiskPatch,
}: AgentSettingsTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const [magpie, setMagpie] = useState<MagpieStatus | null>(null);
  const [catalog, setCatalog] = useState<ModelsDevCatalog | null>(null);
  const [syncing, setSyncing] = useState(false);
  const [catalogSearch, setCatalogSearch] = useState('');

  // Provider editor state
  const [showAddProvider, setShowAddProvider] = useState(false);
  const [provId, setProvId] = useState('custom-anth');
  const [provKind, setProvKind] = useState<ProviderConfig['kind']>('anthropic-compat');
  const [provEndpoint, setProvEndpoint] = useState('https://api.anthropic.com/v1');
  const [provModels, setProvModels] = useState('claude-sonnet-4');
  const [provApiKey, setProvApiKey] = useState('');
  const [provError, setProvError] = useState('');

  // Routing editor state
  const [primaryRoute, setPrimaryRoute] = useState(settings.agent.routing.primary);
  const [fallbackRoute, setFallbackRoute] = useState(settings.agent.routing.fallback || '');
  const [patrolRoute, setPatrolRoute] = useState(settings.agent.routing.patrolModel || '');

  useEffect(() => {
    setPrimaryRoute(settings.agent.routing.primary);
    setFallbackRoute(settings.agent.routing.fallback || '');
    setPatrolRoute(settings.agent.routing.patrolModel || '');
  }, [settings.agent.routing]);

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

  const handleProbeMagpie = async () => {
    setProvError('');
    try {
      const res = await AgentApi.probeMagpie();
      setMagpie(res);
    } catch (e) {
      setProvError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSyncModelsDev = async () => {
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

  const handleProposeProvider = async () => {
    setProvError('');
    const id = provId.trim();
    const ep = provEndpoint.trim();
    if (!id) {
      setProvError(t('core.agent.settings.errProviderIdRequired'));
      return;
    }
    if (!/^https?:\/\/.+/.test(ep)) {
      setProvError(t('core.agent.settings.errEndpointInvalid'));
      return;
    }

    let secretRef = settings.agent.providers[id]?.secretRef || '';
    if (provApiKey.trim()) {
      try {
        const meta = await VaultApi.create({
          scope: 'providers',
          label: `API Key: ${id}`,
          kind: 'llm_api_key',
          secret: provApiKey.trim(),
        });
        secretRef = meta.ref;
        setProvApiKey('');
      } catch (e) {
        setProvError(e instanceof Error ? e.message : String(e));
        return;
      }
    }

    const models = provModels
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);

    const nextProviders: Record<string, ProviderConfig> = {
      ...settings.agent.providers,
      [id]: {
        kind: provKind,
        endpoint: ep,
        ...(secretRef ? { secretRef } : {}),
        enabled: true,
        priority: settings.agent.providers[id]?.priority ?? Object.keys(settings.agent.providers).length + 1,
        models: models.length > 0 ? models : ['default'],
      },
    };
    onProposeHighRiskPatch([{ path: 'agent.providers', value: nextProviders }]);
    setShowAddProvider(false);
  };

  const providerIds = Object.keys(settings.agent.providers);

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="agent-settings-tab">
      {/* 1. Magpie Discovery + models.dev Catalog */}
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <CpuIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
            <CardTitle>{t('core.agent.providers')}</CardTitle>
            {magpie?.detected ? (
              <Badge variant="success" data-testid="agent-magpie-status-badge">
                {t('core.agent.settings.magpieDetected')}
              </Badge>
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
              aria-label={t('core.agent.settings.probeMagpie')}
              data-testid="agent-probe-magpie-btn"
              onClick={() => void handleProbeMagpie()}
            >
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
                  <TableCell className="mono whitespace-nowrap">{stripCjkInMono(p.kind)}</TableCell>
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
                    <Badge variant={p.enabled ? 'success' : 'neutral'}>
                      {p.enabled ? t('core.agent.enabled') : t('core.agent.disabled')}
                    </Badge>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>

          {/* Add / Edit Provider + Vault API Key Binding */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Badge variant="neutral">
              <KeyRoundIcon className="h-3 w-3" />
              {t('core.agent.vaultHandlesOnly')}
            </Badge>
            <Button
              size="xs"
              variant="outline"
              aria-label={t('core.agent.settings.addProvider')}
              data-testid="agent-add-provider-toggle-btn"
              onClick={() => setShowAddProvider((v) => !v)}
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
                  placeholder="e.g. custom-anth or opencode-go"
                  value={provId}
                  onChange={(e) => setProvId(e.target.value)}
                />
                <Select value={provKind} onValueChange={(v) => v && setProvKind(v as ProviderConfig['kind'])}>
                  <SelectTrigger aria-label={t('core.agent.settings.providerKindLabel')} data-testid="agent-provider-kind-select">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="opencode-go">opencode-go</SelectItem>
                    <SelectItem value="ollama-cloud">ollama-cloud</SelectItem>
                    <SelectItem value="openai-compat">openai-compat</SelectItem>
                    <SelectItem value="anthropic-compat">anthropic-compat</SelectItem>
                    <SelectItem value="magpie">magpie</SelectItem>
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
                <Input
                  type="password"
                  aria-label={t('core.agent.settings.providerApiKeyLabel')}
                  data-testid="agent-provider-apikey-input"
                  placeholder={t('core.agent.settings.providerApiKeyPlaceholder')}
                  value={provApiKey}
                  onChange={(e) => setProvApiKey(e.target.value)}
                  className="flex-1"
                />
                <Button
                  size="sm"
                  variant="primary"
                  aria-label={t('core.agent.settings.saveProviderAria')}
                  data-testid="agent-provider-save-btn"
                  onClick={() => void handleProposeProvider()}
                >
                  {t('core.agent.settings.saveProviderHitl')}
                </Button>
              </div>
              {provError && (
                <Alert variant="danger" data-testid="agent-provider-form-error">
                  {provError}
                </Alert>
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
                    <SelectValue />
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
                <Select value={fallbackRoute} onValueChange={(v) => setFallbackRoute(v ?? '')}>
                  <SelectTrigger
                    aria-label={t('core.agent.settings.fallbackRoute')}
                    data-testid="agent-routing-fallback-select"
                    className="w-full min-w-0"
                  >
                    <SelectValue />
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
                  {t('core.agent.settings.patrolRoute')}
                </span>
                <Select value={patrolRoute} onValueChange={(v) => setPatrolRoute(v ?? '')}>
                  <SelectTrigger
                    aria-label={t('core.agent.settings.patrolRoute')}
                    data-testid="agent-routing-patrol-select"
                    className="w-full min-w-0"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectPopup>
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
                aria-label={t('core.agent.settings.saveRouting')}
                data-testid="agent-routing-save-btn"
                onClick={() =>
                  onProposeHighRiskPatch([
                    {
                      path: 'agent.routing',
                      value: {
                        primary: primaryRoute,
                        fallback: fallbackRoute,
                        patrolModel: patrolRoute,
                      },
                    },
                  ])
                }
              >
                {t('core.agent.settings.saveRouting')}
              </Button>
            </div>
          </div>

          {/* Searchable models.dev Catalog Preview */}
          {catalog && (
            <div className="flex flex-col gap-2 border-t border-[var(--rh-border-subtle)] pt-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  {translate(locale, 'core.agent.settings.catalogSummary', {
                    source: catalog.source,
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
              <div className="flex flex-wrap gap-1.5" data-testid="agent-modelsdev-provider-chips">
                {filteredCatalogProviders.map((cp) => (
                  <button
                    key={cp.id}
                    type="button"
                    aria-label={`${t('core.agent.settings.useCatalogProvider')} ${cp.id}`}
                    data-testid={`agent-catalog-provider-${cp.id}`}
                    className="flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px] hover:border-[var(--rh-primary-border)]"
                    onClick={() => {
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
                      setShowAddProvider(true);
                    }}
                  >
                    <span className="mono font-medium text-[var(--rh-text-primary)]">{cp.id}</span>
                    <Badge variant="neutral" className="mono text-[10px]">
                      {cp.models.length}
                    </Badge>
                  </button>
                ))}
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {/* 2. Autonomy */}
      <Card>
        <CardHeader>
          <CardTitle>{t('core.agent.autonomy')}</CardTitle>
          <Badge variant="warning">{t('core.agent.hitlGated')}</Badge>
        </CardHeader>
        <CardContent className="flex flex-wrap items-center justify-between gap-3">
          <div className="text-[12px] text-[var(--rh-text-secondary)]">
            {t('core.agent.autonomyDesc')}
          </div>
          <div className="w-[220px]">
            <Select
              value={settings.agent.autonomy}
              onValueChange={(val) =>
                val && onProposeHighRiskPatch([{ path: 'agent.autonomy', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.agent.autonomy')} data-testid="agent-autonomy-select">
                <SelectValue>
                  {settings.agent.autonomy === 'hot-preview'
                    ? t('core.agent.composer.autonomyHotPreview')
                    : t('core.agent.composer.autonomyControlled')}
                </SelectValue>
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="controlled">{t('core.agent.composer.autonomyControlled')}</SelectItem>
                <SelectItem value="hot-preview">{t('core.agent.composer.autonomyHotPreview')}</SelectItem>
              </SelectPopup>
            </Select>
          </div>
        </CardContent>
      </Card>

      {/* 3. Explicit Capabilities (11 switches) */}
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <CardTitle>{t('core.agent.capabilities')}</CardTitle>
            <Badge variant="agent" data-testid="agent-capabilities-count-badge">
              {activeCapCount}/{totalCapCount}
            </Badge>
          </div>
          <Badge variant="primary">{t('core.agent.manualGuard')}</Badge>
        </CardHeader>
        <CardContent className="grid grid-cols-1 gap-2.5 @[560px]:grid-cols-2">
          {CAPABILITY_ITEMS.map((item) => {
            const checked = Boolean(settings.agent.capabilities[item.key]);
            const riskTone =
              item.risk === 'read-only' || item.risk === 'low-impact'
                ? 'success'
                : item.risk === 'preview' || item.risk === 'zero-trust'
                  ? 'primary'
                  : item.risk === 'high-risk' || item.risk === 'manual-only'
                    ? 'danger'
                    : 'warning';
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
                    <Badge variant={riskTone} className="mono shrink-0 text-[10px]">
                      {item.risk}
                    </Badge>
                    {item.manualOptIn && (
                      <Badge variant="warning" className="shrink-0 text-[10px]">
                        {t('core.agent.cap.manualOptInBadge')}
                      </Badge>
                    )}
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
                    onProposeHighRiskPatch([{ path: `agent.capabilities.${item.key}`, value: next }])
                  }
                  data-testid={`cap-switch-${item.key}`}
                />
              </div>
            );
          })}
        </CardContent>
      </Card>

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
  );
}
