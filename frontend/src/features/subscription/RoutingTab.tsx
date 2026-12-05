import {
  ArrowDownIcon,
  ArrowUpIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CompassIcon,
  CopyIcon,
  CpuIcon,
  FileCode2Icon,
  GlobeIcon,
  LayersIcon,
  Loader2,
  NetworkIcon,
  PlayIcon,
  PlusIcon,
  SaveIcon,
  ShieldCheckIcon,
  SparklesIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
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
  defaultOfficialPolicyGroups,
  defaultOfficialScenarioPresets,
  isPlaintextResidentialProtocol,
  normalizeDetourNodeId,
  normalizeRoutingProfile,
  type PolicyGroupSpec,
  type ProxyNode,
  type RouteQueryType,
  type RoutingProfile,
  type RoutingRule,
  type RoutingRuleMatchType,
  type RoutingSlot,
  type ScenarioPreset,
  type SimulateRouteResult,
} from '@/lib/subscription-types';

const MATCH_TYPES: RoutingRuleMatchType[] = [
  'domain_suffix',
  'domain',
  'domain_keyword',
  'ip_cidr',
  'process_name',
  'process_path',
  'geosite',
  'geoip',
];

const QUERY_TYPES: RouteQueryType[] = ['A', 'AAAA', 'HTTPS', 'QUIC'];

const QUICK_TEST_TARGETS: Array<{ id: string; target: string }> = [
  { id: 'todesk', target: 'ToDesk.exe' },
  { id: 'claude', target: 'claude.ai' },
  { id: 'hf', target: 'cdn-lfs-us-1.hf.co' },
  { id: 'cn', target: 'oa.newcorp.cn' },
];

const GROUP_DEFAULT_AUTO = '__auto__';

export interface RoutingTabProps {
  locale: string;
  profiles: RoutingProfile[];
  nodes?: ProxyNode[];
  loading?: boolean;
  onSaveProfile: (profile: RoutingProfile) => Promise<RoutingProfile>;
  onDeleteProfile: (id: string) => Promise<void>;
}

export function localizeSlotLabel(
  locale: string,
  slot: RoutingSlot,
  policyGroups?: PolicyGroupSpec[],
): string {
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
  if (policyGroups && policyGroups.length > 0) {
    const matched = policyGroups.find(
      (g) =>
        g.role !== 'relay' &&
        (g.id.toLowerCase() === slot.toLowerCase() || g.role.toLowerCase() === slot.toLowerCase()),
    );
    if (matched) {
      return isZh ? matched.name : matched.nameEn || matched.name;
    }
  }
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
    default:
      return slot;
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
    case 'direct':
      return 'success';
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
    case 'process_path':
      return translate(locale, 'sub.routing.match.processPath');
  }
}

function cloneProfile(p: RoutingProfile): RoutingProfile {
  return normalizeRoutingProfile(JSON.parse(JSON.stringify(p)) as RoutingProfile);
}

export function RoutingTab({
  locale,
  profiles,
  nodes = [],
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

  // Custom Policy Group inline creator state
  const [addingGroup, setAddingGroup] = useState(false);
  const [newGroupName, setNewGroupName] = useState('');
  const [newGroupDesc, setNewGroupDesc] = useState('');
  const [newGroupDefaultNodeId, setNewGroupDefaultNodeId] = useState(GROUP_DEFAULT_AUTO);
  const [groupFormError, setGroupFormError] = useState('');

  // Scenario collapsible open state
  const [expandedScenarios, setExpandedScenarios] = useState<Record<string, boolean>>({});

  // Interactive Dual DNS + Route Match Simulator state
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
    if (
      found &&
      (!draftState || !profiles.some((p) => p.id === draftState.id) || found.id !== draftState.id)
    ) {
      setSelectedId(found.id);
      setDraft(cloneProfile(found));
      setRuleValueDrafts({});
      setJsoncOpen(Boolean(found.customTemplatePath));
    }
  }, [profiles, selectedId, draftState]);

  const policyGroups = useMemo(
    () => draft?.policyGroups ?? defaultOfficialPolicyGroups(),
    [draft?.policyGroups],
  );
  const scenarioPresets = useMemo(
    () => draft?.scenarioPresets ?? defaultOfficialScenarioPresets(),
    [draft?.scenarioPresets],
  );

  // Available routing slot options (built-in slots + custom policy groups)
  const availableSlots = useMemo(() => {
    const customIds = policyGroups
      .filter((g) => g.role === 'custom' && g.id)
      .map((g) => g.id as RoutingSlot);
    return [...ROUTING_SLOTS, ...customIds];
  }, [policyGroups]);

  const activeNodes = useMemo(
    () => nodes.filter((n) => n.status !== 'dead' && n.status !== 'disabled' && n.tier !== 'disabled'),
    [nodes],
  );

  const candidateNodesForGroup = (g: PolicyGroupSpec): ProxyNode[] => {
    if (g.role === 'relay') {
      return activeNodes.filter(
        (n) => !isPlaintextResidentialProtocol(n.protocol) && !normalizeDetourNodeId(n.detourNodeId),
      );
    }
    if (g.role === 'strict') {
      return activeNodes.filter(
        (n) => n.tier === 'strict' && (!g.strictNoExternalSub || n.sourceType !== 'subscription'),
      );
    }
    if (g.role === 'quality') {
      return activeNodes.filter((n) => n.tier === 'quality' || n.tier === 'strict');
    }
    if (g.role === 'download') {
      return activeNodes.filter((n) => n.tier === 'download' || n.tier === 'proxy');
    }
    return activeNodes;
  };

  const selectProfile = (p: RoutingProfile) => {
    setSelectedId(p.id);
    setDraft(cloneProfile(p));
    setRuleValueDrafts({});
    setSaveError('');
    setSaveNotice('');
    setTestResult(null);
    setTestError('');
    setAddingGroup(false);
    setGroupFormError('');
    setJsoncOpen(Boolean(p.customTemplatePath));
  };

  const executeSimulation = async (
    targetRaw: string,
    qType: RouteQueryType,
    profileSnapshot?: RoutingProfile | null,
  ) => {
    const effDraft = profileSnapshot ?? draft;
    if (!effDraft) return;
    const cleanTarget = targetRaw.trim();
    if (!cleanTarget) {
      setTestError(t('sub.routing.testerErrTargetRequired'));
      return;
    }
    setTestingRoute(true);
    setTestError('');
    try {
      const res = await SubscriptionsApi.simulateRoute(
        {
          routingProfileId: effDraft.id,
          target: cleanTarget,
          queryType: qType,
        },
        effDraft,
      );
      setTestResult(res);
    } catch (err) {
      setTestError(err instanceof Error ? err.message : String(err));
      setTestResult(null);
    } finally {
      setTestingRoute(false);
    }
  };

  const handleSimulateRoute = async (e: React.FormEvent) => {
    e.preventDefault();
    await executeSimulation(testTarget, testQueryType);
  };

  const handleQuickTest = (target: string) => {
    setTestTarget(target);
    void executeSimulation(target, testQueryType);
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
            policyGroups: defaultOfficialPolicyGroups(),
            l0Baseline: {
              blockAAAA: true,
              blockHttpsSvcb: true,
              mobileMtu: 1400,
              dnsSplitBySlot: true,
              enableFakeIp: true,
              ecsEvaluate: true,
              predefinedNoErrorAaaa: true,
              rejectQuic: true,
              ruleSetBootstrapDirect: true,
            },
            scenarioPresets: defaultOfficialScenarioPresets(),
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

  // Policy Group actions
  const handleConfirmAddGroup = () => {
    if (!draft) return;
    const cleanName = newGroupName.trim();
    if (!cleanName) {
      setGroupFormError(t('sub.routing.groupNameRequired'));
      return;
    }
    const slugBase = cleanName
      .toLowerCase()
      .replace(/[^a-z0-9_-]+/g, '')
      .slice(0, 20);
    const id = `grp_${slugBase || Date.now().toString(36)}`;
    if (policyGroups.some((g) => g.id === id || g.name === cleanName)) {
      setGroupFormError(t('sub.routing.groupDuplicateErr'));
      return;
    }
    const relayIdx = policyGroups.findIndex((g) => g.role === 'relay');
    const nextGroup: PolicyGroupSpec = {
      id,
      name: cleanName,
      nameEn: isZh ? undefined : cleanName,
      description: newGroupDesc.trim() || undefined,
      descriptionEn: !isZh && newGroupDesc.trim() ? newGroupDesc.trim() : undefined,
      role: 'custom',
      defaultNodeId: newGroupDefaultNodeId === GROUP_DEFAULT_AUTO ? '' : newGroupDefaultNodeId,
    };
    const nextGroups = policyGroups.slice();
    if (relayIdx >= 0) {
      nextGroups.splice(relayIdx, 0, nextGroup);
    } else {
      nextGroups.push(nextGroup);
    }
    setDraft({ ...draft, policyGroups: nextGroups });
    setNewGroupName('');
    setNewGroupDesc('');
    setNewGroupDefaultNodeId(GROUP_DEFAULT_AUTO);
    setGroupFormError('');
    setAddingGroup(false);
  };

  const handleDeleteCustomGroup = (groupId: string) => {
    if (!draft) return;
    const nextGroups = policyGroups.filter((g) => g.id !== groupId);
    const nextRules = draft.l1CustomRules.map((r) =>
      r.slot === groupId ? { ...r, slot: 'proxy' } : r,
    );
    const nextScenarios = scenarioPresets.map((s) =>
      s.slot === groupId ? { ...s, slot: 'proxy' } : s,
    );
    setDraft({
      ...draft,
      policyGroups: nextGroups,
      l1CustomRules: nextRules,
      scenarioPresets: nextScenarios,
      finalSlot: draft.finalSlot === groupId ? 'proxy' : draft.finalSlot,
    });
  };

  const handleGroupDefaultNodeChange = (groupId: string, nextVal: string) => {
    if (!draft) return;
    const nodeId = nextVal === GROUP_DEFAULT_AUTO ? '' : nextVal;
    setDraft({
      ...draft,
      policyGroups: policyGroups.map((g) =>
        g.id === groupId ? { ...g, defaultNodeId: nodeId } : g,
      ),
    });
  };

  // Scenario actions
  const updateScenario = (scId: string, patch: Partial<ScenarioPreset>) => {
    if (!draft) return;
    const nextScenarios = scenarioPresets.map((s) => (s.id === scId ? { ...s, ...patch } : s));
    const nextDraft = { ...draft, scenarioPresets: nextScenarios };
    setDraft(nextDraft);
    if (testTarget.trim()) {
      void executeSimulation(testTarget, testQueryType, nextDraft);
    }
  };

  // L1 Rule actions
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

      {/* Right 5-Card Detailed & Controllable Routing Workbench */}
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
                      ...(isZh
                        ? { name: e.target.value }
                        : {
                            nameEn: e.target.value,
                            name: draft.isBuiltin ? draft.name : e.target.value,
                          }),
                    })
                  }
                  className="h-8 max-w-[260px] text-[12.5px] font-medium"
                />
                <div className="flex items-center gap-1.5 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.routing.finalSlotLabel')}</span>
                  <div className="w-[120px]">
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
                        <SelectValue>
                          {localizeSlotLabel(locale, draft.finalSlot, policyGroups)}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {availableSlots.map((slot) => (
                          <SelectItem key={slot} value={slot}>
                            {localizeSlotLabel(locale, slot, policyGroups)}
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

                {/* CARD 1: Dual DNS + Route Match Simulator */}
                <Card data-testid="sub-routing-tester-card">
                  <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                    <div>
                      <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                        <CompassIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                        <span>{t('sub.routing.testerTitle')}</span>
                      </CardTitle>
                      <p className="m-0 mt-0.5 text-[11px] text-[var(--rh-text-muted)]">
                        {t('sub.routing.testerSubtitle')}
                      </p>
                    </div>

                    {/* Quick Test Pills (strictly ASCII inside .mono) */}
                    <div className="flex flex-wrap items-center gap-1">
                      {QUICK_TEST_TARGETS.map((item) => (
                        <Button
                          key={item.id}
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid={`sub-routing-quick-${item.id}`}
                          className="mono h-6 px-2 text-[10.5px]"
                          onClick={() => handleQuickTest(item.target)}
                        >
                          {stripCjkInMono(item.target)}
                        </Button>
                      ))}
                    </div>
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
                      <div className="w-[100px]">
                        <Select
                          value={testQueryType}
                          onValueChange={(v) => {
                            if (!v) return;
                            const qt = v as RouteQueryType;
                            setTestQueryType(qt);
                            if (testTarget.trim()) {
                              void executeSimulation(testTarget, qt);
                            }
                          }}
                        >
                          <SelectTrigger
                            aria-label={t('sub.routing.testerQueryTypeLabel')}
                            data-testid="sub-routing-tester-query-type"
                            className="mono h-8 text-[11.5px]"
                          >
                            <SelectValue>{stripCjkInMono(testQueryType)}</SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {QUERY_TYPES.map((qt) => (
                              <SelectItem key={qt} value={qt} className="mono">
                                {stripCjkInMono(qt)}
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
                      <Alert
                        variant="warning"
                        data-testid="sub-routing-tester-error"
                        className="py-1.5 text-[11px]"
                      >
                        <AlertDescription>{testError}</AlertDescription>
                      </Alert>
                    )}

                    {testResult && (
                      <div
                        className="grid grid-cols-1 gap-2.5 sm:grid-cols-2"
                        data-testid="sub-routing-tester-result"
                      >
                        {/* Panel 1: DNS / IP Resolution Path */}
                        <div
                          className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5 text-[11.5px]"
                          data-testid="sub-routing-tester-dns-card"
                        >
                          <div className="flex items-center justify-between gap-1.5">
                            <span className="font-semibold text-[var(--rh-text-primary)]">
                              {t('sub.routing.testerDnsPanelTitle')}
                            </span>
                            <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                              {stripCjkInMono(String(testResult.queryType || testQueryType))}
                            </Badge>
                          </div>
                          <div
                            className={
                              hasCjk(testResult.dnsRouteNote)
                                ? 'text-[11px] text-[var(--rh-text-secondary)]'
                                : 'mono text-[11px] text-[var(--rh-text-secondary)]'
                            }
                            data-testid="sub-routing-tester-dns"
                          >
                            {testResult.dnsRouteNote}
                          </div>
                          {testResult.mobileStrippedProcess && (
                            <Badge
                              variant="warning"
                              className="w-fit px-1.5 py-0 text-[10px]"
                              data-testid="sub-routing-tester-mobile-note"
                            >
                              {t('sub.routing.processDesktopOnlyBadge')}
                            </Badge>
                          )}
                        </div>

                        {/* Panel 2: Outbound & Hop Chain */}
                        <div
                          className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5 text-[11.5px]"
                          data-testid="sub-routing-tester-route-card"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-1.5">
                            <span className="font-semibold text-[var(--rh-text-primary)]">
                              {t('sub.routing.testerRoutePanelTitle')}
                            </span>
                            <div className="flex items-center gap-1">
                              <Badge
                                variant="neutral"
                                className="mono px-1.5 py-0 text-[10px]"
                                data-testid="sub-routing-tester-layer"
                              >
                                {stripCjkInMono(testResult.matchedLayer)}
                              </Badge>
                              <Badge
                                variant={slotBadgeVariant(testResult.targetSlot)}
                                data-testid="sub-routing-tester-slot"
                              >
                                {(() => {
                                  const groupLabel = localizeSlotLabel(
                                    locale,
                                    testResult.targetSlot,
                                    policyGroups,
                                  );
                                  const baseSlotLabel = localizeSlotLabel(
                                    locale,
                                    testResult.targetSlot,
                                  );
                                  return groupLabel !== baseSlotLabel
                                    ? `${groupLabel} · ${baseSlotLabel}`
                                    : groupLabel;
                                })()}
                              </Badge>
                              <Badge
                                variant="neutral"
                                className="mono px-1.5 py-0 text-[10px]"
                                data-testid="sub-routing-tester-candidates"
                              >
                                {testResult.candidateNodeCount}
                              </Badge>
                            </div>
                          </div>

                          {testResult.hopChain && testResult.hopChain.length > 0 && (
                            <div
                              className="text-[11px] font-medium text-[var(--rh-text-primary)]"
                              data-testid="sub-routing-tester-hop-chain"
                            >
                              {testResult.hopChain.join(' -> ')}
                            </div>
                          )}

                          <div className="flex flex-wrap items-center gap-1.5 text-[10.5px]">
                            <span className="text-[var(--rh-text-muted)]">
                              {t('sub.routing.testerRuleLabel')}:
                            </span>
                            <span
                              className={
                                hasCjk(testResult.matchedRule)
                                  ? 'font-medium text-[var(--rh-text-secondary)]'
                                  : 'mono font-medium text-[var(--rh-text-secondary)]'
                              }
                              data-testid="sub-routing-tester-rule"
                            >
                              {testResult.matchedRule}
                            </span>
                          </div>
                        </div>
                      </div>
                    )}
                  </CardContent>
                </Card>

                {/* CARD 2: Policy Groups Configuration (incl. Shared Relay Hub & Custom Groups) */}
                <Card data-testid="sub-routing-groups-card">
                  <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                    <div>
                      <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                        <NetworkIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                        <span>{t('sub.routing.groupsTitle')}</span>
                        <Badge variant="neutral" className="mono">
                          {policyGroups.length}
                        </Badge>
                      </CardTitle>
                      <p className="m-0 mt-0.5 text-[11px] text-[var(--rh-text-muted)]">
                        {t('sub.routing.groupsSubtitle')}
                      </p>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="sub-routing-add-group-btn"
                      onClick={() => {
                        setGroupFormError('');
                        setAddingGroup((prev) => !prev);
                      }}
                    >
                      <PlusIcon className="h-3 w-3" />
                      {t('sub.routing.addGroupBtn')}
                    </Button>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-2.5 px-3.5 pb-3.5">
                    {addingGroup && (
                      <div
                        className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/50 p-2.5"
                        data-testid="sub-routing-new-group-form"
                      >
                        {groupFormError && (
                          <Alert variant="warning" className="py-1 text-[11px]">
                            <AlertDescription>{groupFormError}</AlertDescription>
                          </Alert>
                        )}
                        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                          <Input
                            aria-label={t('sub.routing.newGroupNameLabel')}
                            data-testid="sub-routing-new-group-name"
                            placeholder={t('sub.routing.newGroupNamePlaceholder')}
                            value={newGroupName}
                            onChange={(e) => setNewGroupName(e.target.value)}
                            className="h-7 text-[11.5px]"
                          />
                          <Input
                            aria-label={t('sub.routing.newGroupDescLabel')}
                            data-testid="sub-routing-new-group-desc"
                            placeholder={t('sub.routing.newGroupDescPlaceholder')}
                            value={newGroupDesc}
                            onChange={(e) => setNewGroupDesc(e.target.value)}
                            className="h-7 text-[11.5px]"
                          />
                          <Select
                            value={newGroupDefaultNodeId}
                            onValueChange={(v) => v && setNewGroupDefaultNodeId(v)}
                          >
                            <SelectTrigger
                              aria-label={t('sub.routing.groupDefaultNodeLabel')}
                              className="h-7 text-[11.5px]"
                            >
                              <SelectValue>
                                {newGroupDefaultNodeId === GROUP_DEFAULT_AUTO
                                  ? t('sub.routing.groupDefaultAuto')
                                  : activeNodes.find((n) => n.id === newGroupDefaultNodeId)?.name ||
                                    newGroupDefaultNodeId}
                              </SelectValue>
                            </SelectTrigger>
                            <SelectPopup>
                              <SelectItem value={GROUP_DEFAULT_AUTO}>
                                {t('sub.routing.groupDefaultAuto')}
                              </SelectItem>
                              {activeNodes.map((n) => (
                                <SelectItem key={n.id} value={n.id}>
                                  {n.name}
                                </SelectItem>
                              ))}
                            </SelectPopup>
                          </Select>
                        </div>
                        <div className="flex justify-end gap-1.5">
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            onClick={() => {
                              setAddingGroup(false);
                              setGroupFormError('');
                            }}
                          >
                            {t('host.add.cancel')}
                          </Button>
                          <Button
                            type="button"
                            size="xs"
                            variant="primary"
                            data-testid="sub-routing-new-group-confirm"
                            onClick={handleConfirmAddGroup}
                          >
                            {t('sub.routing.confirmAddGroupBtn')}
                          </Button>
                        </div>
                      </div>
                    )}

                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      {policyGroups.map((g) => {
                        const isRelay = g.role === 'relay';
                        const isCustom = g.role === 'custom';
                        const groupTitle = isZh ? g.name : g.nameEn || g.name;
                        const groupDesc = isRelay
                          ? t('sub.routing.relayGroupSubtitle')
                          : isZh
                            ? g.description
                            : g.descriptionEn || g.description;
                        const groupNodes = candidateNodesForGroup(g);
                        const selectedNode = groupNodes.find((n) => n.id === g.defaultNodeId);

                        return (
                          <div
                            key={g.id}
                            data-testid={`sub-routing-group-${g.id}`}
                            className={`flex flex-col justify-between gap-2 rounded-[var(--rh-radius-sm)] border p-2.5 ${
                              isRelay
                                ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]/35'
                                : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60'
                            }`}
                          >
                            <div className="flex items-start justify-between gap-2">
                              <div className="min-w-0 flex-1">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
                                    {groupTitle}
                                  </span>
                                  {isRelay && (
                                    <Badge variant="primary" className="px-1.5 py-0 text-[9.5px]">
                                      {t('sub.routing.relayHubBadge')}
                                    </Badge>
                                  )}
                                  {g.strictNoExternalSub && (
                                    <Badge variant="success" className="px-1.5 py-0 text-[9.5px]">
                                      {t('sub.routing.strictCleanBadge')}
                                    </Badge>
                                  )}
                                  {isCustom && (
                                    <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                                      {t('sub.routing.customGroupBadge')}
                                    </Badge>
                                  )}
                                </div>
                                {groupDesc && (
                                  <div className="mt-0.5 text-[10.5px] text-[var(--rh-text-muted)]">
                                    {groupDesc}
                                  </div>
                                )}
                              </div>

                              {isCustom && (
                                <Button
                                  type="button"
                                  size="icon"
                                  variant="ghost"
                                  aria-label={t('sub.routing.deleteGroupBtn')}
                                  data-testid={`sub-routing-group-delete-${g.id}`}
                                  className="h-6 w-6 shrink-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                                  onClick={() => handleDeleteCustomGroup(g.id)}
                                >
                                  <Trash2Icon className="h-3 w-3" />
                                </Button>
                              )}
                            </div>

                            <div className="flex items-center justify-between gap-2">
                              <span className="text-[10.5px] text-[var(--rh-text-secondary)]">
                                {t('sub.routing.groupDefaultNodeLabel')}
                              </span>
                              <div className="w-[164px]">
                                <Select
                                  value={g.defaultNodeId || GROUP_DEFAULT_AUTO}
                                  onValueChange={(v) =>
                                    v && handleGroupDefaultNodeChange(g.id, v)
                                  }
                                >
                                  <SelectTrigger
                                    aria-label={`${groupTitle} ${t('sub.routing.groupDefaultNodeLabel')}`}
                                    data-testid={`sub-routing-group-default-${g.id}`}
                                    className="h-7 text-[11px]"
                                  >
                                    <SelectValue>
                                      {selectedNode
                                        ? selectedNode.name
                                        : t('sub.routing.groupDefaultAuto')}
                                    </SelectValue>
                                  </SelectTrigger>
                                  <SelectPopup>
                                    <SelectItem value={GROUP_DEFAULT_AUTO}>
                                      {t('sub.routing.groupDefaultAuto')}
                                    </SelectItem>
                                    {groupNodes.map((n) => (
                                      <SelectItem key={n.id} value={n.id}>
                                        {n.name}
                                      </SelectItem>
                                    ))}
                                  </SelectPopup>
                                </Select>
                              </div>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </CardContent>
                </Card>

                {/* CARD 3: DNS & IP Resolution Strategy */}
                <Card data-testid="sub-routing-l0">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.routing.dnsStrategyTitle')}</span>
                    </CardTitle>
                    <p className="m-0 text-[11px] text-[var(--rh-text-muted)]">
                      {t('sub.routing.dnsStrategySubtitle')}
                    </p>
                  </CardHeader>
                  <CardContent className="grid grid-cols-1 gap-2.5 px-3.5 pb-3.5 sm:grid-cols-2">
                    {/* 1. FakeIP 198.19.0.0/16 */}
                    <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.fakeIpLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.fakeIpHint')}
                        </span>
                      </div>
                      <Switch
                        checked={Boolean(draft.l0Baseline.enableFakeIp)}
                        aria-label={t('sub.routing.fakeIpLabel')}
                        data-testid="sub-routing-fakeip"
                        onCheckedChange={(checked) => {
                          const next = {
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, enableFakeIp: checked },
                          };
                          setDraft(next);
                          if (testTarget.trim()) void executeSimulation(testTarget, testQueryType, next);
                        }}
                      />
                    </div>

                    {/* 2. Per-Slot Remote DoH Isolation */}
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
                        onCheckedChange={(checked) => {
                          const next = {
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, dnsSplitBySlot: checked },
                          };
                          setDraft(next);
                          if (testTarget.trim()) void executeSimulation(testTarget, testQueryType, next);
                        }}
                      />
                    </div>

                    {/* 3. Unknown Domestic Domain ECS + geoip-cn */}
                    <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.ecsEvaluateLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.ecsEvaluateHint')}
                        </span>
                      </div>
                      <Switch
                        checked={Boolean(draft.l0Baseline.ecsEvaluate)}
                        aria-label={t('sub.routing.ecsEvaluateLabel')}
                        data-testid="sub-routing-ecs-evaluate"
                        onCheckedChange={(checked) => {
                          const next = {
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, ecsEvaluate: checked },
                          };
                          setDraft(next);
                          if (testTarget.trim()) void executeSimulation(testTarget, testQueryType, next);
                        }}
                      />
                    </div>

                    {/* 4. Reject Overseas QUIC/STUN -> TCP Fallback */}
                    <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                      <div className="flex flex-col">
                        <span className="font-medium text-[var(--rh-text-primary)]">
                          {t('sub.routing.rejectQuicLabel')}
                        </span>
                        <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                          {t('sub.routing.rejectQuicHint')}
                        </span>
                      </div>
                      <Switch
                        checked={Boolean(draft.l0Baseline.rejectQuic)}
                        aria-label={t('sub.routing.rejectQuicLabel')}
                        data-testid="sub-routing-reject-quic"
                        onCheckedChange={(checked) => {
                          const next = {
                            ...draft,
                            l0Baseline: { ...draft.l0Baseline, rejectQuic: checked },
                          };
                          setDraft(next);
                          if (testTarget.trim()) void executeSimulation(testTarget, testQueryType, next);
                        }}
                      />
                    </div>

                    {/* 5. Block AAAA (NOERROR empty answer) */}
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
                            l0Baseline: {
                              ...draft.l0Baseline,
                              blockAAAA: checked,
                              predefinedNoErrorAaaa: checked || draft.l0Baseline.blockHttpsSvcb,
                            },
                          })
                        }
                      />
                    </div>

                    {/* 6. Block HTTPS / SVCB (NOERROR empty answer) */}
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
                            l0Baseline: {
                              ...draft.l0Baseline,
                              blockHttpsSvcb: checked,
                              predefinedNoErrorAaaa: checked || draft.l0Baseline.blockAAAA,
                            },
                          })
                        }
                      />
                    </div>

                    {/* 7. Mobile TUN MTU (1280..1500) */}
                    <label className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px] sm:col-span-2">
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
                        className="mono h-7 w-[88px] text-right text-[11.5px]"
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
                  </CardContent>
                </Card>

                {/* CARD 4: Scenario Optimizations (Built-in Inspectable Rule Packs) */}
                <Card data-testid="sub-routing-scenarios-card">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <SparklesIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.routing.scenariosTitle')}</span>
                      <Badge variant="neutral" className="mono">
                        {scenarioPresets.filter((s) => s.enabled).length}/{scenarioPresets.length}
                      </Badge>
                    </CardTitle>
                    <p className="m-0 text-[11px] text-[var(--rh-text-muted)]">
                      {t('sub.routing.scenariosSubtitle')}
                    </p>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-2 px-3.5 pb-3.5">
                    {scenarioPresets.map((sc) => {
                      const isOpen = Boolean(expandedScenarios[sc.id]);
                      const scTitle = isZh ? sc.name : sc.nameEn || sc.name;
                      const scDesc = isZh
                        ? sc.description
                        : sc.descriptionEn || sc.description;
                      const hasProcesses = (sc.processNames?.length ?? 0) > 0;

                      return (
                        <Collapsible
                          key={sc.id}
                          open={isOpen}
                          onOpenChange={(open) =>
                            setExpandedScenarios((prev) => ({ ...prev, [sc.id]: open }))
                          }
                          data-testid={`sub-routing-scenario-${sc.id}`}
                          className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2 p-2.5">
                            <CollapsibleTrigger
                              data-testid={`sub-routing-scenario-toggle-${sc.id}`}
                              className="flex min-w-[200px] flex-1 cursor-pointer items-start gap-1.5 text-left"
                            >
                              {isOpen ? (
                                <ChevronDownIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                              ) : (
                                <ChevronRightIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                              )}
                              <div className="min-w-0 flex-1">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                                    {scTitle}
                                  </span>
                                  {hasProcesses && (
                                    <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                                      {t('sub.routing.scenarioHasProcessBadge')}
                                    </Badge>
                                  )}
                                </div>
                                {scDesc && (
                                  <div className="mt-0.5 text-[10.5px] text-[var(--rh-text-muted)]">
                                    {scDesc}
                                  </div>
                                )}
                              </div>
                            </CollapsibleTrigger>

                            <div className="flex shrink-0 items-center gap-2">
                              <div className="w-[106px]">
                                <Select
                                  value={sc.slot}
                                  onValueChange={(v) =>
                                    v && updateScenario(sc.id, { slot: v as RoutingSlot })
                                  }
                                >
                                  <SelectTrigger
                                    aria-label={`${scTitle} ${t('sub.routing.ruleSlotLabel')}`}
                                    data-testid={`sub-routing-scenario-slot-${sc.id}`}
                                    className="h-6 text-[10.5px]"
                                  >
                                    <SelectValue>
                                      <Badge
                                        variant={slotBadgeVariant(sc.slot)}
                                        className="px-1 py-0 text-[9.5px]"
                                      >
                                        {localizeSlotLabel(locale, sc.slot, policyGroups)}
                                      </Badge>
                                    </SelectValue>
                                  </SelectTrigger>
                                  <SelectPopup>
                                    {availableSlots.map((slot) => (
                                      <SelectItem key={slot} value={slot}>
                                        {localizeSlotLabel(locale, slot, policyGroups)}
                                      </SelectItem>
                                    ))}
                                  </SelectPopup>
                                </Select>
                              </div>

                              <Switch
                                checked={sc.enabled}
                                aria-label={scTitle}
                                data-testid={`sub-routing-scenario-switch-${sc.id}`}
                                onCheckedChange={(checked) =>
                                  updateScenario(sc.id, { enabled: checked })
                                }
                              />
                            </div>
                          </div>

                          <CollapsiblePanel className="border-t border-[var(--rh-border-subtle)] px-3 py-2.5 text-[11px]">
                            <div className="flex flex-col gap-1.5">
                              {sc.domains && sc.domains.length > 0 && (
                                <div className="flex flex-wrap items-center gap-1">
                                  <GlobeIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                                  <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                                    {t('sub.routing.scenarioDomainsLabel')}:
                                  </span>
                                  {sc.domains.map((d) => (
                                    <Badge
                                      key={d}
                                      variant="neutral"
                                      className="mono px-1.5 py-0 text-[9.5px]"
                                    >
                                      {stripCjkInMono(d)}
                                    </Badge>
                                  ))}
                                </div>
                              )}
                              {sc.processNames && sc.processNames.length > 0 && (
                                <div className="flex flex-wrap items-center gap-1">
                                  <CpuIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                                  <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                                    {t('sub.routing.scenarioProcessesLabel')}:
                                  </span>
                                  {sc.processNames.map((proc) => (
                                    <Badge
                                      key={proc}
                                      variant="warning"
                                      className="mono px-1.5 py-0 text-[9.5px]"
                                    >
                                      {stripCjkInMono(proc)}
                                    </Badge>
                                  ))}
                                  <span className="text-[10px] text-[var(--rh-text-muted)]">
                                    ({t('sub.routing.processDesktopOnlyBadge')})
                                  </span>
                                </div>
                              )}
                              {sc.ruleSetTags && sc.ruleSetTags.length > 0 && (
                                <div className="flex flex-wrap items-center gap-1">
                                  <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                                    {t('sub.routing.scenarioRuleSetsLabel')}:
                                  </span>
                                  {sc.ruleSetTags.map((tag) => (
                                    <Badge
                                      key={tag}
                                      variant="neutral"
                                      className="mono px-1.5 py-0 text-[9.5px]"
                                    >
                                      {stripCjkInMono(tag)}
                                    </Badge>
                                  ))}
                                  {sc.excludeRuleSetTags?.map((ex) => (
                                    <Badge
                                      key={ex}
                                      variant="primary"
                                      className="mono px-1.5 py-0 text-[9.5px]"
                                    >
                                      {stripCjkInMono(`!${ex}`)}
                                    </Badge>
                                  ))}
                                </div>
                              )}
                            </div>
                          </CollapsiblePanel>
                        </Collapsible>
                      );
                    })}
                  </CardContent>
                </Card>

                {/* CARD 5: Custom Priority Rules (L1) */}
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
                      draft.l1CustomRules.map((rule, idx) => {
                        const isProcessMatch =
                          rule.matchType === 'process_name' || rule.matchType === 'process_path';
                        return (
                          <div
                            key={rule.id}
                            data-testid={`sub-routing-rule-${idx}`}
                            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2"
                          >
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Switch
                                checked={rule.enabled}
                                aria-label={t('sub.routing.ruleEnableLabel')}
                                onCheckedChange={(checked) => updateRule(idx, { enabled: checked })}
                              />
                              <div className="w-[132px]">
                                <Select
                                  value={rule.matchType}
                                  onValueChange={(v) =>
                                    v && updateRule(idx, { matchType: v as RoutingRuleMatchType })
                                  }
                                >
                                  <SelectTrigger
                                    aria-label={t('sub.routing.matchTypeLabel')}
                                    data-testid={`sub-routing-rule-match-${idx}`}
                                    className="h-7 text-[11px]"
                                  >
                                    <SelectValue>
                                      {localizeMatchType(locale, rule.matchType)}
                                    </SelectValue>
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
                                placeholder={
                                  isProcessMatch
                                    ? 'AnyDesk.exe, ToDesk.exe'
                                    : 'claude.ai, anthropic.com'
                                }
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

                              <div className="w-[112px]">
                                <Select
                                  value={rule.slot}
                                  onValueChange={(v) =>
                                    v && updateRule(idx, { slot: v as RoutingSlot })
                                  }
                                >
                                  <SelectTrigger
                                    aria-label={t('sub.routing.ruleSlotLabel')}
                                    data-testid={`sub-routing-rule-slot-${idx}`}
                                    className="h-7 text-[11px]"
                                  >
                                    <SelectValue>
                                      {localizeSlotLabel(locale, rule.slot, policyGroups)}
                                    </SelectValue>
                                  </SelectTrigger>
                                  <SelectPopup>
                                    {availableSlots.map((slot) => (
                                      <SelectItem key={slot} value={slot}>
                                        {localizeSlotLabel(locale, slot, policyGroups)}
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

                            {isProcessMatch && (
                              <div className="flex items-center gap-1.5 pl-1">
                                <Badge
                                  variant="warning"
                                  className="px-1.5 py-0 text-[10px]"
                                  data-testid={`sub-routing-rule-process-badge-${idx}`}
                                >
                                  {t('sub.routing.processDesktopOnlyBadge')}
                                </Badge>
                              </div>
                            )}
                          </div>
                        );
                      })
                    )}
                  </CardContent>
                </Card>

                {/* L2 .srs Business Rule-Set Cards */}
                {draft.l2RuleSets.length > 0 && (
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
                                  {isZh ? rs.description : rs.descriptionEn || rs.description}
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
                                <Badge
                                  key={tag}
                                  variant="neutral"
                                  className="mono px-1.5 py-0 text-[9.5px]"
                                >
                                  {stripCjkInMono(tag)}
                                </Badge>
                              ))}
                            </div>
                            <div className="w-[104px]">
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
                                      {localizeSlotLabel(locale, rs.slot, policyGroups)}
                                    </Badge>
                                  </SelectValue>
                                </SelectTrigger>
                                <SelectPopup>
                                  {availableSlots.map((slot) => (
                                    <SelectItem key={slot} value={slot}>
                                      {localizeSlotLabel(locale, slot, policyGroups)}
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
                )}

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
