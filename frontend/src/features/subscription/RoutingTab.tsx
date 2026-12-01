import {
  ArrowDownIcon,
  ArrowUpIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CompassIcon,
  CopyIcon,
  FileCode2Icon,
  LayersIcon,
  Loader2,
  PlayIcon,
  PlusIcon,
  SaveIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
  ConfirmDialog,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { SubscriptionsApi } from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  ROUTING_SLOTS,
  type RouteQueryType,
  type RoutingProfile,
  type RoutingRule,
  type RoutingRuleMatchType,
  type RoutingSlot,
  type SimulateRouteResult,
} from '@/lib/subscription-types';

const MATCH_TYPES: RoutingRuleMatchType[] = [
  'domain_suffix',
  'domain',
  'domain_keyword',
  'ip_cidr',
  'geosite',
  'geoip',
  'process_name',
];

const QUERY_TYPES: RouteQueryType[] = ['A', 'AAAA', 'HTTPS'];

export interface RoutingTabProps {
  locale: string;
  profiles: RoutingProfile[];
  loading?: boolean;
  onSaveProfile: (profile: RoutingProfile) => Promise<RoutingProfile>;
  onDeleteProfile: (id: string) => Promise<void>;
}

export function localizeSlotLabel(locale: string, slot: RoutingSlot): string {
  switch (slot) {
    case 'strict':
      return translate(locale, 'sub.tier.strict');
    case 'quality':
      return translate(locale, 'sub.tier.quality');
    case 'proxy':
      return translate(locale, 'sub.tier.proxy');
    case 'download':
      return translate(locale, 'sub.tier.download');
    case 'direct':
      return translate(locale, 'sub.slot.direct');
    case 'block':
      return translate(locale, 'sub.slot.block');
  }
}

function slotBadgeVariant(
  slot: RoutingSlot,
): 'success' | 'primary' | 'neutral' | 'warning' | 'danger' {
  switch (slot) {
    case 'strict':
      return 'success';
    case 'quality':
      return 'primary';
    case 'download':
      return 'warning';
    case 'block':
      return 'danger';
    default:
      return 'neutral';
  }
}

function localizeMatchType(locale: string, mt: RoutingRuleMatchType): string {
  switch (mt) {
    case 'domain':
      return translate(locale, 'sub.routing.match.domain');
    case 'domain_suffix':
      return translate(locale, 'sub.routing.match.domainSuffix');
    case 'domain_keyword':
      return translate(locale, 'sub.routing.match.domainKeyword');
    case 'ip_cidr':
      return translate(locale, 'sub.routing.match.ipCidr');
    case 'geosite':
      return translate(locale, 'sub.routing.match.geosite');
    case 'geoip':
      return translate(locale, 'sub.routing.match.geoip');
    case 'process_name':
      return translate(locale, 'sub.routing.match.processName');
  }
}

function cloneProfile(p: RoutingProfile): RoutingProfile {
  return JSON.parse(JSON.stringify(p)) as RoutingProfile;
}

export function RoutingTab({
  locale,
  profiles,
  loading = false,
  onSaveProfile,
  onDeleteProfile,
}: RoutingTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');

  const [selectedId, setSelectedId] = useState<string>(() => profiles[0]?.id ?? '');
  const [draftState, setDraft] = useState<RoutingProfile | null>(() =>
    profiles[0] ? cloneProfile(profiles[0]) : null,
  );
  const activeSourceProfile = profiles.find((p) => p.id === selectedId) ?? profiles[0] ?? null;
  const draft =
    draftState && profiles.some((p) => p.id === draftState.id)
      ? draftState
      : activeSourceProfile
        ? cloneProfile(activeSourceProfile)
        : null;
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');
  const [saveNotice, setSaveNotice] = useState('');
  const [jsoncOpen, setJsoncOpen] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<RoutingProfile | null>(null);
  const [deleteError, setDeleteError] = useState('');
  const [ruleValueDrafts, setRuleValueDrafts] = useState<Record<string, string>>({});

  // Interactive Routing Match Simulator state
  const [testTarget, setTestTarget] = useState('');
  const [testQueryType, setTestQueryType] = useState<RouteQueryType>('A');
  const [testingRoute, setTestingRoute] = useState(false);
  const [testError, setTestError] = useState('');
  const [testResult, setTestResult] = useState<SimulateRouteResult | null>(null);

  useEffect(() => {
    if (profiles.length === 0) {
      setSelectedId('');
      setDraft(null);
      setRuleValueDrafts({});
      return;
    }
    const found = profiles.find((p) => p.id === selectedId) ?? profiles[0];
    if (found && (!draftState || !profiles.some((p) => p.id === draftState.id) || found.id !== draftState.id)) {
      setSelectedId(found.id);
      setDraft(cloneProfile(found));
      setRuleValueDrafts({});
      setJsoncOpen(Boolean(found.customTemplatePath));
    }
  }, [profiles, selectedId, draftState]);

  const selectProfile = (p: RoutingProfile) => {
    setSelectedId(p.id);
    setDraft(cloneProfile(p));
    setRuleValueDrafts({});
    setSaveError('');
    setSaveNotice('');
    setTestResult(null);
    setTestError('');
    setJsoncOpen(Boolean(p.customTemplatePath));
  };

  const handleSimulateRoute = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!draft) return;
    const cleanTarget = testTarget.trim();
    if (!cleanTarget) {
      setTestError(t('sub.routing.testerErrTargetRequired'));
      return;
    }
    setTestingRoute(true);
    setTestError('');
    try {
      const res = await SubscriptionsApi.simulateRoute({
        routingProfileId: draft.id,
        target: cleanTarget,
        queryType: testQueryType,
      });
      setTestResult(res);
    } catch (err) {
      setTestError(err instanceof Error ? err.message : String(err));
      setTestResult(null);
    } finally {
      setTestingRoute(false);
    }
  };

  const handleCloneSelected = async () => {
    if (!draft) return;
    setSaving(true);
    setSaveError('');
    setSaveNotice('');
    try {
      const cloned: RoutingProfile = {
        ...cloneProfile(draft),
        id: '',
        isBuiltin: false,
        name: `${isZh ? draft.name : draft.nameEn || draft.name} (${t('sub.routing.copySuffix')})`,
        nameEn: undefined,
      };
      const saved = await onSaveProfile(cloned);
      setSelectedId(saved.id);
      setDraft(cloneProfile(saved));
      setSaveNotice(t('sub.routing.savedNotice'));
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleNewProfile = async () => {
    setSaving(true);
    setSaveError('');
    setSaveNotice('');
    try {
      const base = profiles[0]
        ? cloneProfile(profiles[0])
        : {
            id: '',
            name: t('sub.routing.newProfileDefaultName'),
            isBuiltin: false,
            l0Baseline: {
              blockAAAA: true,
              blockHttpsSvcb: true,
              mobileMtu: 1400,
              dnsSplitBySlot: true,
            },
            l1CustomRules: [],
            l2RuleSets: [],
            finalSlot: 'proxy' as RoutingSlot,
          };
      const created: RoutingProfile = {
        ...base,
        id: '',
        isBuiltin: false,
        name: t('sub.routing.newProfileDefaultName'),
        nameEn: undefined,
        description: '',
        descriptionEn: undefined,
        l1CustomRules: [],
        customTemplatePath: '',
      };
      const saved = await onSaveProfile(created);
      setSelectedId(saved.id);
      setDraft(cloneProfile(saved));
      setSaveNotice(t('sub.routing.savedNotice'));
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleSave = async () => {
    if (!draft) return;
    setSaving(true);
    setSaveError('');
    setSaveNotice('');
    try {
      const saved = await onSaveProfile(draft);
      setSelectedId(saved.id);
      setDraft(cloneProfile(saved));
      setSaveNotice(t('sub.routing.savedNotice'));
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleAddRule = () => {
    if (!draft) return;
    const nextRule: RoutingRule = {
      id: `rule-${Date.now().toString(36)}`,
      enabled: true,
      matchType: 'domain_suffix',
      values: ['example.com'],
      slot: 'quality',
      comment: '',
    };
    setDraft({
      ...draft,
      l1CustomRules: [...draft.l1CustomRules, nextRule],
    });
  };

  const updateRule = (idx: number, patch: Partial<RoutingRule>) => {
    if (!draft) return;
    setDraft({
      ...draft,
      l1CustomRules: draft.l1CustomRules.map((r, i) => (i === idx ? { ...r, ...patch } : r)),
    });
  };

  const moveRule = (idx: number, delta: -1 | 1) => {
    if (!draft) return;
    const target = idx + delta;
    if (target < 0 || target >= draft.l1CustomRules.length) return;
    const next = draft.l1CustomRules.slice();
    const [item] = next.splice(idx, 1);
    next.splice(target, 0, item);
    setDraft({ ...draft, l1CustomRules: next });
  };

  const removeRule = (idx: number) => {
    if (!draft) return;
    setDraft({
      ...draft,
      l1CustomRules: draft.l1CustomRules.filter((_, i) => i !== idx),
    });
  };

  const confirmDelete = async () => {
    if (!pendingDelete) return;
    setDeleteError('');
    try {
      await onDeleteProfile(pendingDelete.id);
      setPendingDelete(null);
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <div
      className="flex min-h-0 flex-1 gap-3 overflow-hidden"
      data-testid="sub-routing-tab"
    >
      {/* Left Profile Sidebar */}
      <aside className="flex w-[228px] shrink-0 flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        <div className="flex items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] px-3 py-2.5">
          <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
            {t('sub.routing.profilesTitle')}
          </span>
          <div className="flex items-center gap-1">
            <Button
              type="button"
              size="icon"
              variant="ghost"
              disabled={saving || !draft}
              aria-label={t('sub.routing.cloneBtn')}
              title={t('sub.routing.cloneBtn')}
              data-testid="sub-routing-clone-btn"
              className="h-6 w-6"
              onClick={() => void handleCloneSelected()}
            >
              <CopyIcon className="h-3.5 w-3.5" />
            </Button>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              disabled={saving}
              aria-label={t('sub.routing.newBtn')}
              title={t('sub.routing.newBtn')}
              data-testid="sub-routing-new-btn"
              className="h-6 w-6"
              onClick={() => void handleNewProfile()}
            >
              <PlusIcon className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>

        <ScrollArea className="min-h-0 flex-1 p-2">
          {loading ? (
            <div className="flex items-center justify-center py-8 text-[11.5px] text-[var(--rh-text-muted)]">
              <Loader2 className="h-4 w-4 animate-spin" />
            </div>
          ) : (
            <div className="flex flex-col gap-1">
              {profiles.map((p) => {
                const active = p.id === draft?.id;
                const displayName = isZh ? p.name : p.nameEn || p.name;
                return (
                  <div
                    key={p.id}
                    data-testid={`sub-routing-profile-${p.id}`}
                    className={`flex items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border px-2.5 py-2 transition-colors ${
                      active
                        ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]'
                        : 'border-transparent hover:bg-[var(--rh-bg-subtle)]'
                    }`}
                  >
                    <button
                      type="button"
                      onClick={() => selectProfile(p)}
                      className="flex min-w-0 flex-1 cursor-pointer flex-col items-start gap-0.5 text-left"
                    >
                      <span className="w-full truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                        {displayName}
                      </span>
                      <div className="flex items-center gap-1">
                        {p.isBuiltin && (
                          <Badge variant="primary" className="px-1.5 py-0 text-[9.5px]">
                            {t('sub.routing.builtinBadge')}
                          </Badge>
                        )}
                        <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                          MTU {p.l0Baseline.mobileMtu}
                        </span>
                      </div>
                    </button>

                    {!p.isBuiltin && (
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        aria-label={t('sub.routing.deleteBtn')}
                        data-testid={`sub-routing-delete-${p.id}`}
                        className="h-6 w-6 shrink-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                        onClick={() => {
                          setDeleteError('');
                          setPendingDelete(p);
                        }}
                      >
                        <Trash2Icon className="h-3 w-3" />
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </ScrollArea>
      </aside>

      {/* Right 3-Layer Routing Editor */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        {!draft ? (
          <div className="flex flex-1 items-center justify-center text-[12px] text-[var(--rh-text-muted)]">
            {t('sub.routing.selectPrompt')}
          </div>
        ) : (
          <>
            {/* Top Save Header */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3.5 py-2.5">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                <Input
                  aria-label={t('sub.routing.profileNameLabel')}
                  data-testid="sub-routing-name-input"
                  value={isZh ? draft.name : draft.nameEn || draft.name}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      ...(isZh ? { name: e.target.value } : { nameEn: e.target.value, name: draft.isBuiltin ? draft.name : e.target.value }),
                    })
                  }
                  className="h-8 max-w-[260px] text-[12.5px] font-medium"
                />
                <div className="flex items-center gap-1.5 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.routing.finalSlotLabel')}</span>
                  <div className="w-[106px]">
                    <Select
                      value={draft.finalSlot}
                      onValueChange={(v) =>
                        v && setDraft({ ...draft, finalSlot: v as RoutingSlot })
                      }
                    >
                      <SelectTrigger
                        aria-label={t('sub.routing.finalSlotLabel')}
                        data-testid="sub-routing-final-slot"
                        className="h-7 text-[11.5px]"
                      >
                        <SelectValue>{localizeSlotLabel(locale, draft.finalSlot)}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {ROUTING_SLOTS.map((slot) => (
                          <SelectItem key={slot} value={slot}>
                            {localizeSlotLabel(locale, slot)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </div>
                </div>
              </div>

              <Button
                type="button"
                size="sm"
                variant="primary"
                disabled={saving}
                data-testid="sub-routing-save-btn"
                onClick={() => void handleSave()}
              >
                {saving ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <SaveIcon className="h-3.5 w-3.5" />
                )}
                {t('sub.common.save')}
              </Button>
            </div>

            <ScrollArea className="min-h-0 flex-1 p-3.5">
              <div className="flex flex-col gap-3.5">
                {saveError && (
                  <Alert variant="danger" data-testid="sub-routing-error">
                    <AlertDescription>{saveError}</AlertDescription>
                  </Alert>
                )}
                {saveNotice && (
                  <Alert variant="success" data-testid="sub-routing-notice">
                    <AlertDescription>{saveNotice}</AlertDescription>
                  </Alert>
                )}

                {/* Interactive Routing Match Simulator Card */}
                <Card data-testid="sub-routing-tester-card">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <CompassIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.routing.testerTitle')}</span>
                    </CardTitle>
                    <p className="m-0 text-[11px] text-[var(--rh-text-muted)]">
                      {t('sub.routing.testerSubtitle')}
                    </p>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-2.5 px-3.5 pb-3.5">
                    <form
                      onSubmit={(e) => void handleSimulateRoute(e)}
                      className="flex flex-wrap items-center gap-2"
                    >
                      <Input
                        aria-label={t('sub.routing.testerTargetLabel')}
                        data-testid="sub-routing-tester-target"
                        placeholder={t('sub.routing.testerTargetPlaceholder')}
                        value={testTarget}
                        onChange={(e) => setTestTarget(e.target.value)}
                        className="h-8 min-w-[200px] flex-1 text-[12px]"
                      />
                      <div className="w-[96px]">
                        <Select
                          value={testQueryType}
                          onValueChange={(v) => v && setTestQueryType(v as RouteQueryType)}
                        >
                          <SelectTrigger
                            aria-label={t('sub.routing.testerQueryTypeLabel')}
                            data-testid="sub-routing-tester-query-type"
                            className="h-8 text-[11.5px]"
                          >
                            <SelectValue>{testQueryType}</SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {QUERY_TYPES.map((qt) => (
                              <SelectItem key={qt} value={qt}>
                                {qt}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      </div>
                      <Button
                        type="submit"
                        size="sm"
                        variant="primary"
                        disabled={testingRoute}
                        data-testid="sub-routing-tester-run-btn"
                      >
                        {testingRoute ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <PlayIcon className="h-3.5 w-3.5" />
                        )}
                        {t('sub.routing.testerRunBtn')}
                      </Button>
                    </form>

                    {testError && (
                      <Alert variant="warning" data-testid="sub-routing-tester-error" className="py-1.5 text-[11px]">
                        <AlertDescription>{testError}</AlertDescription>
                      </Alert>
                    )}

                    {testResult && (
                      <div
                        className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5 text-[11.5px]"
                        data-testid="sub-routing-tester-result"
                      >
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-[var(--rh-text-muted)]">
                            {t('sub.routing.testerLayerLabel')}:
                          </span>
                          <Badge
                            variant="neutral"
                            className="mono px-1.5 py-0 text-[10.5px]"
                            data-testid="sub-routing-tester-layer"
                          >
                            {stripCjkInMono(testResult.matchedLayer)}
                          </Badge>

                          <span className="text-[var(--rh-text-muted)]">
                            {t('sub.routing.testerSlotLabel')}:
                          </span>
                          <Badge
                            variant={slotBadgeVariant(testResult.targetSlot)}
                            data-testid="sub-routing-tester-slot"
                          >
                            {localizeSlotLabel(locale, testResult.targetSlot)}
                          </Badge>

                          <span className="text-[var(--rh-text-muted)]">
                            {t('sub.routing.testerCandidatesLabel')}:
                          </span>
                          <Badge
                            variant="neutral"
                            className="mono px-1.5 py-0 text-[10.5px]"
                            data-testid="sub-routing-tester-candidates"
                          >
                            {testResult.candidateNodeCount}
                          </Badge>
                        </div>

                        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px]">
                          <div className="flex items-center gap-1.5">
                            <span className="text-[var(--rh-text-muted)]">
                              {t('sub.routing.testerRuleLabel')}:
                            </span>
                            <span
                              className={
                                hasCjk(testResult.matchedRule)
                                  ? 'font-medium text-[var(--rh-text-primary)]'
                                  : 'mono font-medium text-[var(--rh-text-primary)]'
                              }
                              data-testid="sub-routing-tester-rule"
                            >
                              {testResult.matchedRule}
                            </span>
                          </div>
                          <div className="flex items-center gap-1.5">
                            <span className="text-[var(--rh-text-muted)]">
                              {t('sub.routing.testerDnsLabel')}:
                            </span>
                            <span
                              className={
                                hasCjk(testResult.dnsRouteNote)
                                  ? 'text-[var(--rh-text-secondary)]'
                                  : 'mono text-[var(--rh-text-secondary)]'
                              }
                              data-testid="sub-routing-tester-dns"
                            >
                              {testResult.dnsRouteNote}
                            </span>
                          </div>
                        </div>

                        {testResult.candidateSample.length > 0 && (
                          <div className="flex flex-wrap items-center gap-1">
                            {testResult.candidateSample.map((name) => (
                              <Badge key={name} variant="neutral" className="px-1.5 py-0 text-[10px]">
                                {name}
                              </Badge>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                  </CardContent>
                </Card>

                {/* L0 Baseline Card */}
                <Card data-testid="sub-routing-l0">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.routing.l0Title')}</span>
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="grid grid-cols-1 gap-2.5 px-3.5 pb-3.5 sm:grid-cols-2">
                    <label className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.mtuLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.mtuHint')}
                        </span>
                      </div>
                      <Input
                        type="number"
                        min={1280}
                        max={1500}
                        aria-label={t('sub.routing.mtuLabel')}
                        data-testid="sub-routing-mtu-input"
                        className="mono h-7 w-[82px] text-right text-[11.5px]"
                        value={draft.l0Baseline.mobileMtu}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            l0Baseline: {
                              ...draft.l0Baseline,
                              mobileMtu: Number(e.target.value) || 1400,
                            },
                          })
                        }
                      />
                    </label>

                    <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.blockAaaaLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.blockAaaaHint')}
                        </span>
                      </div>
                      <Switch
                        checked={draft.l0Baseline.blockAAAA}
                        aria-label={t('sub.routing.blockAaaaLabel')}
                        data-testid="sub-routing-block-aaaa"
                        onCheckedChange={(checked) =>
                          setDraft({
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, blockAAAA: checked },
                          })
                        }
                      />
                    </div>

                    <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.blockSvcbLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.blockSvcbHint')}
                        </span>
                      </div>
                      <Switch
                        checked={draft.l0Baseline.blockHttpsSvcb}
                        aria-label={t('sub.routing.blockSvcbLabel')}
                        data-testid="sub-routing-block-svcb"
                        onCheckedChange={(checked) =>
                          setDraft({
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, blockHttpsSvcb: checked },
                          })
                        }
                      />
                    </div>

                    <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.dnsSplitLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.dnsSplitHint')}
                        </span>
                      </div>
                      <Switch
                        checked={draft.l0Baseline.dnsSplitBySlot}
                        aria-label={t('sub.routing.dnsSplitLabel')}
                        data-testid="sub-routing-dns-split"
                        onCheckedChange={(checked) =>
                          setDraft({
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, dnsSplitBySlot: checked },
                          })
                        }
                      />
                    </div>
                  </CardContent>
                </Card>

                {/* L1 Custom Rules Table */}
                <Card data-testid="sub-routing-l1">
                  <CardHeader className="flex flex-row items-center justify-between gap-2 px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <LayersIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.routing.l1Title')}</span>
                      <Badge variant="neutral" className="mono">
                        {draft.l1CustomRules.length}
                      </Badge>
                    </CardTitle>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="sub-routing-add-rule-btn"
                      onClick={handleAddRule}
                    >
                      <PlusIcon className="h-3 w-3" />
                      {t('sub.routing.addRuleBtn')}
                    </Button>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-2 px-3.5 pb-3.5">
                    {draft.l1CustomRules.length === 0 ? (
                      <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] py-4 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                        {t('sub.routing.emptyRules')}
                      </div>
                    ) : (
                      draft.l1CustomRules.map((rule, idx) => (
                        <div
                          key={rule.id}
                          data-testid={`sub-routing-rule-${idx}`}
                          className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2"
                        >
                          <Switch
                            checked={rule.enabled}
                            aria-label={t('sub.routing.ruleEnableLabel')}
                            onCheckedChange={(checked) => updateRule(idx, { enabled: checked })}
                          />
                          <div className="w-[126px]">
                            <Select
                              value={rule.matchType}
                              onValueChange={(v) =>
                                v && updateRule(idx, { matchType: v as RoutingRuleMatchType })
                              }
                            >
                              <SelectTrigger
                                aria-label={t('sub.routing.matchTypeLabel')}
                                className="h-7 text-[11px]"
                              >
                                <SelectValue>{localizeMatchType(locale, rule.matchType)}</SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {MATCH_TYPES.map((mt) => (
                                  <SelectItem key={mt} value={mt}>
                                    {localizeMatchType(locale, mt)}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                          </div>

                          <Input
                            aria-label={t('sub.routing.ruleValuesLabel')}
                            data-testid={`sub-routing-rule-values-${idx}`}
                            placeholder="claude.ai, anthropic.com"
                            value={ruleValueDrafts[rule.id] ?? rule.values.join(', ')}
                            onChange={(e) => {
                              const rawVal = e.target.value;
                              setRuleValueDrafts((prev) => ({ ...prev, [rule.id]: rawVal }));
                              updateRule(idx, {
                                values: rawVal
                                  .split(',')
                                  .map((s) => s.trim())
                                  .filter(Boolean),
                              });
                            }}
                            onBlur={() =>
                              setRuleValueDrafts((prev) => {
                                if (!(rule.id in prev)) return prev;
                                const next = { ...prev };
                                delete next[rule.id];
                                return next;
                              })
                            }
                            className="h-7 min-w-[160px] flex-1 text-[11.5px]"
                          />

                          <div className="w-[100px]">
                            <Select
                              value={rule.slot}
                              onValueChange={(v) =>
                                v && updateRule(idx, { slot: v as RoutingSlot })
                              }
                            >
                              <SelectTrigger
                                aria-label={t('sub.routing.ruleSlotLabel')}
                                className="h-7 text-[11px]"
                              >
                                <SelectValue>{localizeSlotLabel(locale, rule.slot)}</SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {ROUTING_SLOTS.map((slot) => (
                                  <SelectItem key={slot} value={slot}>
                                    {localizeSlotLabel(locale, slot)}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                          </div>

                          <div className="flex items-center gap-0.5">
                            <Button
                              type="button"
                              size="icon"
                              variant="ghost"
                              disabled={idx === 0}
                              aria-label={t('sub.routing.moveUp')}
                              className="h-6 w-6"
                              onClick={() => moveRule(idx, -1)}
                            >
                              <ArrowUpIcon className="h-3 w-3" />
                            </Button>
                            <Button
                              type="button"
                              size="icon"
                              variant="ghost"
                              disabled={idx === draft.l1CustomRules.length - 1}
                              aria-label={t('sub.routing.moveDown')}
                              className="h-6 w-6"
                              onClick={() => moveRule(idx, 1)}
                            >
                              <ArrowDownIcon className="h-3 w-3" />
                            </Button>
                            <Button
                              type="button"
                              size="icon"
                              variant="ghost"
                              aria-label={t('sub.routing.deleteRule')}
                              className="h-6 w-6 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                              onClick={() => removeRule(idx)}
                            >
                              <Trash2Icon className="h-3 w-3" />
                            </Button>
                          </div>
                        </div>
                      ))
                    )}
                  </CardContent>
                </Card>

                {/* L2 .srs Business Rule-Set Cards */}
                <Card data-testid="sub-routing-l2">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="text-[12.5px]">{t('sub.routing.l2Title')}</CardTitle>
                  </CardHeader>
                  <CardContent className="grid grid-cols-1 gap-2 px-3.5 pb-3.5 sm:grid-cols-2">
                    {draft.l2RuleSets.map((rs, idx) => (
                      <div
                        key={rs.id}
                        data-testid={`sub-routing-l2-${rs.id}`}
                        className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-2.5"
                      >
                        <div className="flex items-start justify-between gap-2">
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
                              {isZh ? rs.name : rs.nameEn || rs.name}
                            </div>
                            {(rs.description || rs.descriptionEn) && (
                              <div className="mt-0.5 text-[10.5px] text-[var(--rh-text-muted)]">
                                {isZh
                                  ? rs.description
                                  : rs.descriptionEn || rs.description}
                              </div>
                            )}
                          </div>
                          <Switch
                            checked={rs.enabled}
                            aria-label={isZh ? rs.name : rs.nameEn || rs.name}
                            onCheckedChange={(checked) =>
                              setDraft({
                                ...draft,
                                l2RuleSets: draft.l2RuleSets.map((item, i) =>
                                  i === idx ? { ...item, enabled: checked } : item,
                                ),
                              })
                            }
                          />
                        </div>

                        <div className="flex flex-wrap items-center justify-between gap-1.5">
                          <div className="flex flex-wrap items-center gap-1">
                            {rs.ruleSetTags.map((tag) => (
                              <Badge key={tag} variant="neutral" className="mono px-1.5 py-0 text-[9.5px]">
                                {stripCjkInMono(tag)}
                              </Badge>
                            ))}
                          </div>
                          <div className="w-[96px]">
                            <Select
                              value={rs.slot}
                              onValueChange={(v) =>
                                v &&
                                setDraft({
                                  ...draft,
                                  l2RuleSets: draft.l2RuleSets.map((item, i) =>
                                    i === idx ? { ...item, slot: v as RoutingSlot } : item,
                                  ),
                                })
                              }
                            >
                              <SelectTrigger
                                aria-label={t('sub.routing.ruleSlotLabel')}
                                data-testid={`sub-routing-l2-slot-${rs.id}`}
                                className="h-6 text-[10.5px]"
                              >
                                <SelectValue>
                                  <Badge
                                    variant={slotBadgeVariant(rs.slot)}
                                    className="px-1 py-0 text-[9.5px]"
                                  >
                                    {localizeSlotLabel(locale, rs.slot)}
                                  </Badge>
                                </SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {ROUTING_SLOTS.map((slot) => (
                                  <SelectItem key={slot} value={slot}>
                                    {localizeSlotLabel(locale, slot)}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                          </div>
                        </div>
                      </div>
                    ))}
                  </CardContent>
                </Card>

                {/* Collapsible Local .jsonc Template Escape Hatch */}
                <Collapsible
                  open={jsoncOpen}
                  onOpenChange={setJsoncOpen}
                  className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50"
                  data-testid="sub-routing-jsonc-collapsible"
                >
                  <CollapsibleTrigger
                    data-testid="sub-routing-jsonc-toggle"
                    className="flex w-full cursor-pointer items-center justify-between gap-2 px-3.5 py-2.5 text-left text-[12px] font-medium text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                  >
                    <span className="flex items-center gap-1.5">
                      <FileCode2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.routing.jsoncTitle')}</span>
                    </span>
                    {jsoncOpen ? (
                      <ChevronDownIcon className="h-3.5 w-3.5" />
                    ) : (
                      <ChevronRightIcon className="h-3.5 w-3.5" />
                    )}
                  </CollapsibleTrigger>
                  <CollapsiblePanel className="border-t border-[var(--rh-border-subtle)] px-3.5 py-3">
                    <div className="flex flex-col gap-1.5">
                      <span className="text-[11px] text-[var(--rh-text-muted)]">
                        {t('sub.routing.jsoncHint')}
                      </span>
                      <Input
                        aria-label={t('sub.routing.jsoncTitle')}
                        data-testid="sub-routing-jsonc-path"
                        className="mono text-[11.5px]"
                        placeholder="C:\Users\me\sing-box-base.jsonc"
                        value={draft.customTemplatePath ?? ''}
                        onChange={(e) =>
                          setDraft({ ...draft, customTemplatePath: e.target.value })
                        }
                      />
                    </div>
                  </CollapsiblePanel>
                </Collapsible>
              </div>
            </ScrollArea>
          </>
        )}
      </div>

      {/* Delete Custom Routing Profile Confirm Dialog */}
      <ConfirmDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
            setDeleteError('');
          }
        }}
        testId="sub-delete-routing-dialog"
        confirmVariant="danger"
        title={t('sub.routing.deleteConfirmTitle')}
        description={t('sub.routing.deleteConfirmDesc')}
        confirmLabel={t('sub.routing.deleteBtn')}
        cancelLabel={t('host.add.cancel')}
        error={deleteError || null}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
