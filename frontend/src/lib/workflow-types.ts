export type WorkflowExecMode = 'parallel' | 'serial' | 'canary';
export type BatchStrategy = WorkflowExecMode;
export type WorkflowFailPolicy = 'stop_on_error' | 'continue_on_error';

/** Wave 16 Plan A: 12 hardcore atomic workflow node types. */
export type AtomicNodeType =
  | 'trigger.form'
  | 'trigger.cron'
  | 'connector.http'
  | 'ssh.exec'
  | 'sftp.render'
  | 'local.exec'
  | 'data.transform'
  | 'logic.branch'
  | 'logic.batch'
  | 'hitl.approve'
  | 'ai.step'
  | 'output.artifact';

export const ATOMIC_NODE_TYPES: readonly AtomicNodeType[] = [
  'trigger.form',
  'trigger.cron',
  'connector.http',
  'ssh.exec',
  'sftp.render',
  'local.exec',
  'data.transform',
  'logic.branch',
  'logic.batch',
  'hitl.approve',
  'ai.step',
  'output.artifact',
] as const;

export type WorkflowTarget = 'connector' | 'host' | 'local' | 'ai' | 'memory';

export type WorkflowCategory =
  | 'trigger'
  | 'remote'
  | 'local'
  | 'logic'
  | 'ai'
  | 'output'
  | 'custom'
  // Legacy v1 categories preserved for graceful migration
  | 'scope'
  | 'inspect'
  | 'gate'
  | 'action'
  | 'agent';

export const CUSTOM_NODE_TYPE = 'custom.node' as const;
export const CUSTOM_NODE_DRAG_MIME = 'application/routehelm-custom-node';

export type CustomNodeCategory =
  | 'trigger'
  | 'remote'
  | 'local'
  | 'logic'
  | 'ai'
  | 'output'
  | 'custom';

export type CustomNodeOrigin = 'official' | 'user' | 'agent';
export type CustomNodeRiskLevel = 'read_only' | 'write_confirm' | 'local_confirm';
export type CustomNodeRunnerKind =
  | 'script_remote'
  | 'script_local'
  | 'connector_http'
  | 'sftp_render'
  | 'subflow';
export type ScriptSourceKind = 'local_bundle' | 'local_file' | 'remote_url' | 'inline';
export type ScriptInterpreter = 'auto' | 'sh' | 'bash' | 'python3' | 'pwsh' | 'node';
export type RemoteScriptKind = 'script' | 'git_repo';
export type CustomNodeOutputType = 'string' | 'number' | 'boolean' | 'json' | 'metrics_table';
export type CustomNodeOutputExtractor =
  | 'stdout_json'
  | 'stdout_regex'
  | 'file_read'
  | 'stdout'
  | 'exit_code';

export interface CustomNodeInputField extends WorkflowInputField {
  labelEn?: string;
  envName?: string;
  cliFlag?: string;
}

export interface ScriptSource {
  kind: ScriptSourceKind;
  localDir?: string;
  entryCommand?: string;
  ignorePatterns?: string[];
  keepRemoteTempDir?: boolean;
  convertCrlfToLf?: boolean;
  localPath?: string;
  trustedSha256?: string;
  url?: string;
  remoteKind?: RemoteScriptKind;
  gitRef?: string;
  expectedSha256?: string;
  inlineScript?: string;
  interpreter?: ScriptInterpreter;
}

export interface CustomNodeRunner {
  kind: CustomNodeRunnerKind;
  source?: ScriptSource;
  args?: string[];
  envMap?: Record<string, string>;
  timeoutSec?: number;
  subflowWorkflowId?: string;
  subflowInputMap?: Record<string, string>;
  connectorId?: string;
  httpMethod?: string;
  httpPath?: string;
  remotePath?: string;
  template?: string;
}

export interface CustomNodeOutputSpec {
  key: string;
  label: string;
  labelEn?: string;
  type: CustomNodeOutputType;
  extractor: CustomNodeOutputExtractor;
  path?: string;
  pattern?: string;
  filePath?: string;
  sensitiveKeys?: string[];
}

export interface CustomNodeDef {
  id: string;
  version: number;
  name: string;
  nameEn?: string;
  description: string;
  descriptionEn?: string;
  category: CustomNodeCategory;
  origin: CustomNodeOrigin;
  riskLevel: CustomNodeRiskLevel;
  defaultTarget: WorkflowTarget;
  defaultConcurrencyKey?: string;
  defaultConcurrencyLimit?: number;
  inputs: CustomNodeInputField[];
  runner: CustomNodeRunner;
  outputs: CustomNodeOutputSpec[];
  createdAt?: string;
  updatedAt?: string;
}

export interface StepLogStreamChunk {
  runId: string;
  nodeId: string;
  stepId?: string;
  stream: 'stdout' | 'stderr' | 'system';
  chunk: string;
  ts: string;
}

export interface LocalScriptMeta {
  path: string;
  isDir: boolean;
  exists: boolean;
  sizeBytes: number;
  sha256: string;
  fileCount: number;
  previewLines: string[];
  detectedInterpreter: ScriptInterpreter | string;
  error?: string;
}

export type WorkflowRiskBadge =
  | 'trigger'
  | 'read-only'
  | 'gate'
  | 'remote-write'
  | 'local-exec'
  | 'ai'
  | 'output'
  | 'scope';

export type WorkflowInputFieldType =
  | 'text'
  | 'textarea'
  | 'secret'
  | 'host'
  | 'hosts'
  | 'select'
  | 'number'
  | 'boolean';

export interface WorkflowInputOption {
  label: string;
  value: string;
}

export interface WorkflowInputField {
  key: string;
  label: string;
  type: WorkflowInputFieldType;
  required?: boolean;
  defaultValue?: unknown;
  options?: WorkflowInputOption[];
  placeholder?: string;
  description?: string;
}

export interface BranchCase {
  port: string;
  label: string;
  expr: string;
}

export type ArtifactKind = 'url_copy' | 'qr' | 'metrics_table' | 'text_file';

export interface ArtifactSpec {
  id?: string;
  kind: ArtifactKind;
  title: string;
  subtitle?: string;
  valueTemplate?: string;
  columns?: string[];
  rowsExpr?: string;
  filename?: string;
}

export interface WorkflowArtifact {
  id: string;
  runId?: string;
  kind: ArtifactKind;
  title: string;
  subtitle?: string;
  value: string;
  columns?: string[];
  rows?: Record<string, unknown>[];
  filename?: string;
  nodeId: string;
  createdAt: string;
}

export interface WorkflowApprovalRequest {
  approvalId: string;
  interruptId?: string;
  runId: string;
  workflowId: string;
  nodeId: string;
  nodeLabel?: string;
  kind: 'hitl.approve' | 'logic.batch' | 'local.exec' | 'ssh.exec' | 'sftp.render' | 'custom.node' | string;
  summary: string;
  command?: string;
  scriptPath?: string;
  scriptSha256?: string;
  interpreter?: string;
  scriptSourceKind?: ScriptSourceKind | string;
  envKeys?: string[];
  canaryResult?: Record<string, unknown>;
  tweakFields?: WorkflowInputField[];
  currentValues?: Record<string, unknown>;
  status: 'pending' | 'approved' | 'rejected' | 'cancelled' | string;
  createdAt?: string;
}

export interface BlockParamField {
  key: string;
  labelZh: string;
  labelEn: string;
  kind: 'text' | 'number' | 'boolean' | 'select' | 'expr' | 'textarea' | string;
  options?: string[];
  placeholder?: string;
}

export interface BlockMeta {
  type: AtomicNodeType | string;
  code: string;
  category: WorkflowCategory;
  target: WorkflowTarget;
  riskBadge: WorkflowRiskBadge;
  titleZh: string;
  titleEn: string;
  summaryZh: string;
  summaryEn: string;
  isContainer?: boolean;
  isSubVariant?: boolean;
  variantOf?: string;
  ports: string[];
  zeroWrite: boolean;
  defaultConfig?: Record<string, unknown>;
  /** @deprecated Legacy alias of defaultConfig */
  defaultParams?: Record<string, unknown>;
  fields?: BlockParamField[];
}

export interface ExecPolicy {
  timeoutSec?: number;
  retries?: number;
  disabled?: boolean;
  onFail?: 'stop' | 'continue' | 'error_port' | string;
  providerId?: string;
  modelId?: string;
}

export interface Point2D {
  x: number;
  y: number;
}

export interface WorkflowNode {
  id: string;
  type: AtomicNodeType | typeof CUSTOM_NODE_TYPE | string;
  customNodeId?: string;
  /** Wave 23: Copy-on-Insert self-contained step definition; takes precedence over customNodeId lookup at runtime. */
  inlineDef?: CustomNodeDef;
  /** Wave 23: Optional runbook section/phase header label for collapsible grouping & outline jump. */
  section?: string;
  /** Wave 24: First-class per-step target host override (empty = inherit Definition.targetHostIds). */
  hostId?: string;
  label: string;
  target: WorkflowTarget;
  parentId?: string;
  width?: number;
  height?: number;
  position: Point2D;
  config: Record<string, unknown>;
  concurrencyKey?: string;
  concurrencyLimit?: number;
  ruleSummary?: string;
  policy?: ExecPolicy;

  // Legacy v1 fields accepted on read and normalized into v2
  /** @deprecated Use `type` */
  blockType?: string;
  /** @deprecated Use `label` */
  title?: string;
  /** @deprecated Use `position.x` */
  posX?: number;
  /** @deprecated Use `position.y` */
  posY?: number;
  /** @deprecated Use `config` */
  params?: Record<string, unknown>;
}

export interface WorkflowEdge {
  id: string;
  source: string;
  sourceHandle?: string;
  target: string;
  targetHandle?: string;
  label?: string;

  // Legacy v1 fields accepted on read and normalized into v2
  /** @deprecated Use `source` */
  fromNodeId?: string;
  /** @deprecated Use `sourceHandle` */
  fromPort?: string;
  /** @deprecated Use `target` */
  toNodeId?: string;
}

export type HostSelectorMode = 'static' | 'dynamic';

export interface HostSelector {
  mode: HostSelectorMode;
  hostIds?: string[];
  tags?: string[];
  regions?: string[];
  onlineOnly?: boolean;
}

export interface WorkflowDefinition {
  id: string;
  version: number;
  name: string;
  description?: string;
  isOfficial: boolean;
  templateId?: string;
  cronExpr?: string;
  cronEnabled: boolean;
  lastCronAt?: string;
  defaultMode: WorkflowExecMode | string;
  defaultFailPolicy: WorkflowFailPolicy | string;
  targetHostIds?: string[];
  /** Wave 25: Unified static/dynamic host selector for scalable 30-100+ host playbooks. */
  hostSelector?: HostSelector;
  /** Wave 25: When true on multi-host mutating playbooks, pause after verifying the 1st host. */
  batchFirstGuard?: boolean;
  /** Wave 25: Marks drafts distilled via Agent /flow awaiting one-time user review & trust. */
  isDraftFromChat?: boolean;
  /** Wave 25: Content-addressed SHA-256 fingerprint signed when user trusted this version. */
  trustedDigest?: string;
  trustedAt?: string;
  /** Wave 25: Runtime-computed current digest & trust status populated by backend. */
  currentDigest?: string;
  isTrusted?: boolean;
  trustReason?: string;
  inputsSchema?: WorkflowInputField[];
  nodes: WorkflowNode[];
  edges: WorkflowEdge[];
  createdAt?: string;
  updatedAt?: string;
}

export interface OfficialTemplateMeta {
  id: string;
  code: string;
  nameZh: string;
  nameEn: string;
  descZh: string;
  descEn: string;
  badgeZh: string;
  badgeEn: string;
  badgeTone: string;
  definition: WorkflowDefinition;
}

export interface ValidationIssue {
  nodeId?: string;
  edgeId?: string;
  code: string;
  message: string;
}

export interface ValidationReport {
  valid: boolean;
  issues?: ValidationIssue[];
  order?: string[];
}

export interface RunRequest {
  workflowId: string;
  inputs?: Record<string, unknown>;
  hostIds?: string[];
  mode?: string;
  failPolicy?: string;
  triggerSource?: string;
  triggerPayload?: Record<string, unknown>;
  definition?: WorkflowDefinition;
  /** Wave 25: Sign & trust `expectedDigest` atomically before running when confirming TrustOverviewModal. */
  trustAndRun?: boolean;
  expectedDigest?: string;
  /** Wave 26: Explicitly skip probe installation if Probe Hub is unready and tag host "待装探针". */
  skipProbeIfUnready?: boolean;
}

export interface BatchRunRequest {
  workflowId: string;
  batchInputs: Record<string, unknown>[];
  definition?: WorkflowDefinition;
}

export interface BatchRunResult {
  batchId: string;
  runs: RunDetail[];
}

export interface RerunFromNodeRequest {
  runId: string;
  nodeId: string;
  patchedConfig?: Record<string, unknown>;
}

export interface ResolveApprovalRequest {
  runId: string;
  approvalId: string;
  approve: boolean;
  tweakParams?: Record<string, unknown>;
  editedCommand?: string;
}

export type TestStepStatus = 'completed' | 'failed' | 'waiting_approval';

export interface TestStepRequest {
  workflowId?: string;
  node: WorkflowNode;
  targetHostId?: string;
  inputs?: Record<string, unknown>;
  priorStepOutputs?: Record<string, Record<string, unknown>>;
  confirmed?: boolean;
  approvalId?: string;
  tweakValues?: Record<string, unknown>;
}

export interface TestStepResult {
  runId: string;
  nodeId: string;
  status: TestStepStatus;
  durationMs: number;
  output?: Record<string, unknown>;
  outputKeys?: string[];
  artifacts?: WorkflowArtifact[];
  logsExcerpt?: string;
  error?: string;
  approvalRequired?: boolean;
  approval?: WorkflowApprovalRequest;
}

export type StepPlanTargetKind = 'host' | 'local' | 'connector' | 'ai' | 'control';

export type StepPlanContentKind =
  | 'shell_script'
  | 'file_write'
  | 'http_request'
  | 'local_action'
  | 'subscription_publish'
  | 'approval'
  | 'branch'
  | 'ai_prompt';

export interface ResolvedHostTarget {
  id: string;
  name: string;
  address: string;
  sshRouteMode: string;
  region?: string;
  tags?: string[];
  status?: string;
  missing?: boolean;
  inherited?: boolean;
}

export type AutoTagDim = 'net_env' | 'ip_type' | 'ip_risk' | 'unlock' | 'speed' | 'probe';
export type AutoTagTone = 'success' | 'primary' | 'warn' | 'danger' | 'neutral';

export interface AutoTagEntry {
  value: string;
  labelZh: string;
  labelEn: string;
  tone: AutoTagTone;
  source: string;
  updatedAt: string;
}

export interface HostAutoTags {
  dims: Partial<Record<AutoTagDim, AutoTagEntry>> & Record<string, AutoTagEntry | undefined>;
  muted: string[];
}

export interface ActiveAutoTagItem {
  dim: AutoTagDim | string;
  entry: AutoTagEntry;
  label: string;
  muted: boolean;
}

export interface HostDisplayTag {
  label: string;
  isAuto: boolean;
  dim?: string;
  value?: string;
  tone: AutoTagTone;
  source?: string;
  updatedAt?: string;
}

export const AUTO_TAG_DIM_ORDER: AutoTagDim[] = [
  'probe',
  'ip_type',
  'ip_risk',
  'unlock',
  'speed',
  'net_env',
];

/** Safely parse `HostRecord.autoTagsJson` into canonical `{ dims, muted }`. */
export function parseHostAutoTags(autoTagsJson?: string | null): HostAutoTags {
  if (!autoTagsJson || typeof autoTagsJson !== 'string') {
    return { dims: {}, muted: [] };
  }
  try {
    const parsed = JSON.parse(autoTagsJson) as {
      dims?: Record<string, Partial<AutoTagEntry> | null>;
      muted?: unknown[];
    };
    const dims: Record<string, AutoTagEntry | undefined> = {};
    if (parsed && typeof parsed === 'object' && parsed.dims && typeof parsed.dims === 'object') {
      for (const [k, raw] of Object.entries(parsed.dims)) {
        const dim = k.trim();
        if (!dim || !raw || typeof raw !== 'object') continue;
        const value = String(raw.value || '').trim();
        const labelZh = String(raw.labelZh || raw.labelEn || value).trim();
        const labelEn = String(raw.labelEn || raw.labelZh || value).trim();
        if (!value && !labelZh) continue;
        const rawTone = String(raw.tone || 'neutral').trim();
        const tone: AutoTagTone =
          rawTone === 'success' ||
          rawTone === 'primary' ||
          rawTone === 'warn' ||
          rawTone === 'danger'
            ? rawTone
            : 'neutral';
        dims[dim] = {
          value: value || labelEn.toLowerCase(),
          labelZh,
          labelEn,
          tone,
          source: String(raw.source || '').trim(),
          updatedAt: String(raw.updatedAt || '').trim(),
        };
      }
    }
    const muted = Array.isArray(parsed?.muted)
      ? Array.from(
          new Set(
            parsed.muted
              .map((item) => String(item).trim())
              .filter(Boolean),
          ),
        )
      : [];
    return { dims, muted };
  } catch {
    return { dims: {}, muted: [] };
  }
}

function orderedAutoTagDims(dims: Record<string, AutoTagEntry | undefined>): string[] {
  const known = AUTO_TAG_DIM_ORDER.filter((d) => Boolean(dims[d]));
  const extra = Object.keys(dims)
    .filter((d) => dims[d] && !(AUTO_TAG_DIM_ORDER as string[]).includes(d))
    .sort((a, b) => a.localeCompare(b));
  return [...known, ...extra];
}

/** Return ALL auto-tag entries (including muted ones) ordered by priority for detail/edit views. */
export function getAllAutoTags(
  autoTagsJson?: string | null,
  locale = 'zh-CN',
): ActiveAutoTagItem[] {
  const parsed = parseHostAutoTags(autoTagsJson);
  const mutedSet = new Set(parsed.muted);
  const isEn = locale.toLowerCase().startsWith('en');
  return orderedAutoTagDims(parsed.dims).map((dim) => {
    const entry = parsed.dims[dim]!;
    return {
      dim,
      entry,
      label: isEn ? entry.labelEn || entry.labelZh : entry.labelZh || entry.labelEn,
      muted: mutedSet.has(dim),
    };
  });
}

/** Return ONLY active (unmuted) auto-tag entries ordered by priority. */
export function getActiveAutoTags(
  autoTagsJson?: string | null,
  locale = 'zh-CN',
): ActiveAutoTagItem[] {
  return getAllAutoTags(autoTagsJson, locale).filter((item) => !item.muted);
}

/** Return lowercased union of manual tags + active auto-tag `value`/`labelZh`/`labelEn` for 1:1 HostSelector matching. */
export function getHostMergedTagTokens(
  tagsJson?: string | null,
  autoTagsJson?: string | null,
): string[] {
  const tokens = new Set<string>();
  if (tagsJson && typeof tagsJson === 'string') {
    try {
      const parsed = JSON.parse(tagsJson);
      if (Array.isArray(parsed)) {
        for (const item of parsed) {
          const clean = String(item).trim().toLowerCase();
          if (clean) tokens.add(clean);
        }
      }
    } catch {
      // Ignore malformed tagsJson
    }
  }
  for (const item of getActiveAutoTags(autoTagsJson, 'zh-CN')) {
    if (item.entry.value) tokens.add(item.entry.value.trim().toLowerCase());
    if (item.entry.labelZh) tokens.add(item.entry.labelZh.trim().toLowerCase());
    if (item.entry.labelEn) tokens.add(item.entry.labelEn.trim().toLowerCase());
  }
  return Array.from(tokens);
}

/** Return merged display tags (active auto tags + manual tags, deduplicated by lowercased label). */
export function getHostDisplayTags(
  tagsJson?: string | null,
  autoTagsJson?: string | null,
  locale = 'zh-CN',
): HostDisplayTag[] {
  const out: HostDisplayTag[] = [];
  const seen = new Set<string>();
  for (const item of getActiveAutoTags(autoTagsJson, locale)) {
    const key = item.label.trim().toLowerCase();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push({
      label: item.label,
      isAuto: true,
      dim: item.dim,
      value: item.entry.value,
      tone: item.entry.tone,
      source: item.entry.source,
      updatedAt: item.entry.updatedAt,
    });
  }
  if (tagsJson && typeof tagsJson === 'string') {
    try {
      const parsed = JSON.parse(tagsJson);
      if (Array.isArray(parsed)) {
        for (const raw of parsed) {
          const label = String(raw).trim();
          const key = label.toLowerCase();
          if (!label || seen.has(key)) continue;
          seen.add(key);
          out.push({
            label,
            isAuto: false,
            tone: 'neutral',
          });
        }
      }
    } catch {
      // Ignore malformed tagsJson
    }
  }
  return out;
}

export type PreFlightScope = 'server' | 'target';
export type PreFlightStatus = 'ready' | 'warn' | 'blocked';

export interface PreFlightCheckItem {
  key: string;
  scope: PreFlightScope;
  status: PreFlightStatus;
  title: string;
  detail: string;
  remediation?: string;
}

export interface StepExecutionPlan {
  nodeId: string;
  targetKind: StepPlanTargetKind;
  resolvedHosts: ResolvedHostTarget[];
  actionSummary: string;
  exactContentKind: StepPlanContentKind;
  exactContent: string;
  contentLang: string;
  targetPath?: string;
  httpMethod?: string;
  httpUrl?: string;
  riskLevel: string;
  requiresApproval: boolean;
  engineMode: string;
  warnings?: string[];
  /** Wave 26: Pre-flight readiness checks for Step 5 (probe install). */
  preFlightChecks?: PreFlightCheckItem[];
  probeHubUnready?: boolean;
  probeFallbackEligible?: boolean;
  probeFallbackHostId?: string;
}

export interface PreviewStepPlanRequest {
  workflow: WorkflowDefinition;
  nodeId: string;
  /** Wave 25: Optional sample host override for previewing multi-host steps against a specific host in StepDetailModal. */
  sampleHostId?: string;
  inputs?: Record<string, unknown>;
  priorStepOutputs?: Record<string, Record<string, unknown>>;
  locale?: string;
}

export interface PreviewWorkflowPlanRequest {
  workflow: WorkflowDefinition;
  inputs?: Record<string, unknown>;
  priorStepOutputs?: Record<string, Record<string, unknown>>;
  locale?: string;
}

/** Normalize Go-serialized StepExecutionPlan so nil slices never arrive as null in UI code. */
export function normalizeStepExecutionPlan(raw: StepExecutionPlan): StepExecutionPlan {
  return {
    ...raw,
    resolvedHosts: Array.isArray(raw.resolvedHosts) ? raw.resolvedHosts : [],
    actionSummary: raw.actionSummary || '',
    exactContent: raw.exactContent || '',
    contentLang: raw.contentLang || 'text',
    riskLevel: raw.riskLevel || 'read_only',
    requiresApproval: Boolean(raw.requiresApproval),
    engineMode: raw.engineMode || 'custom_script',
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
    ...(Array.isArray(raw.preFlightChecks) ? { preFlightChecks: raw.preFlightChecks } : {}),
    ...(raw.probeHubUnready !== undefined ? { probeHubUnready: Boolean(raw.probeHubUnready) } : {}),
    ...(raw.probeFallbackEligible !== undefined
      ? { probeFallbackEligible: Boolean(raw.probeFallbackEligible) }
      : {}),
    ...(raw.probeFallbackHostId ? { probeFallbackHostId: raw.probeFallbackHostId } : {}),
  };
}

export interface TrustStepSummary {
  nodeId: string;
  label: string;
  type: string;
  targetKind: StepPlanTargetKind | string;
  riskLevel: string;
  summary: string;
  commandHint?: string;
  scriptPath?: string;
  scriptSha256?: string;
  drifted?: boolean;
  warnings?: string[];
}

export interface TrustOverview {
  workflowId: string;
  workflowName: string;
  currentDigest: string;
  trustedDigest?: string;
  trustedAt?: string;
  isTrusted: boolean;
  requiresTrust: boolean;
  hasMutatingSteps: boolean;
  hasLocalSteps: boolean;
  scriptDrifted?: boolean;
  reason: string;
  resolvedHosts: ResolvedHostTarget[];
  steps: TrustStepSummary[];
  mutatingStepCount: number;
  warnings?: string[];
  /** Wave 26: Aggregated Step 5 probe pre-flight checks & 3-way fallback metadata. */
  preFlightChecks?: PreFlightCheckItem[];
  probeHubUnready?: boolean;
  probeFallbackEligible?: boolean;
  probeFallbackHostId?: string;
}

export interface GenerateStepRequest {
  prompt: string;
  targetHostId?: string;
  hostIds?: string[];
  locale?: string;
}

export interface GenerateStepDraft {
  node: WorkflowNode;
  summary: string;
  riskLevel: CustomNodeRiskLevel | string;
  explanation: string;
  command?: string;
  targetOs?: string;
  usedLlm?: boolean;
  warnings?: string[];
}

export interface DistillWorkflowRequest {
  sessionId: string;
  name?: string;
  prompt?: string;
  locale?: string;
}

export interface DistillWorkflowResult {
  workflow: WorkflowDefinition;
  workflowId: string;
  workflowName: string;
  retainedStepCount: number;
  filteredNoiseCount: number;
  boundHosts: ResolvedHostTarget[];
  steps: string[];
  summary: string;
  warnings?: string[];
}

export function normalizeHostSelector(raw?: HostSelector | null): HostSelector | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const mode: HostSelectorMode = raw.mode === 'dynamic' ? 'dynamic' : 'static';
  return {
    mode,
    hostIds: Array.isArray(raw.hostIds) ? raw.hostIds.filter((s) => typeof s === 'string' && s.trim()) : [],
    tags: Array.isArray(raw.tags) ? raw.tags.filter((s) => typeof s === 'string' && s.trim()) : [],
    regions: Array.isArray(raw.regions) ? raw.regions.filter((s) => typeof s === 'string' && s.trim()) : [],
    onlineOnly: raw.onlineOnly !== undefined ? Boolean(raw.onlineOnly) : true,
  };
}

export function normalizeTrustOverview(raw: TrustOverview): TrustOverview {
  const steps = Array.isArray(raw.steps)
    ? raw.steps.map((s) => ({
        ...s,
        warnings: Array.isArray(s.warnings) ? s.warnings : [],
      }))
    : [];
  return {
    ...raw,
    resolvedHosts: Array.isArray(raw.resolvedHosts) ? raw.resolvedHosts : [],
    steps,
    mutatingStepCount: typeof raw.mutatingStepCount === 'number' ? raw.mutatingStepCount : steps.length,
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
    isTrusted: Boolean(raw.isTrusted),
    requiresTrust: Boolean(raw.requiresTrust),
    hasMutatingSteps: Boolean(raw.hasMutatingSteps),
    hasLocalSteps: Boolean(raw.hasLocalSteps),
    reason: raw.reason || (raw.isTrusted ? 'trusted' : 'never_trusted'),
    ...(Array.isArray(raw.preFlightChecks) ? { preFlightChecks: raw.preFlightChecks } : {}),
    ...(raw.probeHubUnready !== undefined ? { probeHubUnready: Boolean(raw.probeHubUnready) } : {}),
    ...(raw.probeFallbackEligible !== undefined
      ? { probeFallbackEligible: Boolean(raw.probeFallbackEligible) }
      : {}),
    ...(raw.probeFallbackHostId ? { probeFallbackHostId: raw.probeFallbackHostId } : {}),
  };
}

export function normalizeDistillWorkflowResult(raw: DistillWorkflowResult): DistillWorkflowResult {
  const workflow = normalizeWorkflowDefinition(raw.workflow);
  return {
    ...raw,
    workflow,
    workflowId: raw.workflowId || workflow.id,
    workflowName: raw.workflowName || workflow.name,
    retainedStepCount: Number(raw.retainedStepCount) || 0,
    filteredNoiseCount: Number(raw.filteredNoiseCount) || 0,
    boundHosts: Array.isArray(raw.boundHosts) ? raw.boundHosts : [],
    steps: Array.isArray(raw.steps) ? raw.steps : [],
    summary: raw.summary || '',
    warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
  };
}

/** Flatten nested output object keys into dotted paths (maxDepth prevents huge/cyclic dumps). */
export function flattenOutputKeys(
  output: Record<string, unknown> | null | undefined,
  maxDepth = 3,
): string[] {
  if (!output || typeof output !== 'object' || Array.isArray(output)) return [];
  const keys: string[] = [];
  const seen = new Set<string>();
  const walk = (obj: Record<string, unknown>, prefix: string, depth: number) => {
    for (const [k, v] of Object.entries(obj)) {
      if (!k) continue;
      const full = prefix ? `${prefix}.${k}` : k;
      if (!seen.has(full)) {
        seen.add(full);
        keys.push(full);
      }
      if (
        depth < maxDepth &&
        v &&
        typeof v === 'object' &&
        !Array.isArray(v)
      ) {
        walk(v as Record<string, unknown>, full, depth + 1);
      }
    }
  };
  walk(output, '', 1);
  return keys;
}

/** Resolve a dotted key path (e.g. `json.version` or `vlessPort`) from a step output map. */
export function extractOutputValueByPath(
  output: Record<string, unknown> | null | undefined,
  dotPath: string,
): unknown {
  if (!output || typeof output !== 'object' || !dotPath) return undefined;
  if (Object.prototype.hasOwnProperty.call(output, dotPath)) {
    return output[dotPath];
  }
  const parts = dotPath.split('.').filter(Boolean);
  let cur: unknown = output;
  for (const part of parts) {
    if (!cur || typeof cur !== 'object' || Array.isArray(cur)) return undefined;
    cur = (cur as Record<string, unknown>)[part];
  }
  return cur;
}

/** Normalize Go-serialized TestStepResult so nil slices/maps never arrive as null in UI code. */
export function normalizeTestStepResult(raw: TestStepResult): TestStepResult {
  const output =
    raw.output && typeof raw.output === 'object' && !Array.isArray(raw.output)
      ? raw.output
      : undefined;
  const outputKeys = Array.isArray(raw.outputKeys)
    ? raw.outputKeys.filter((k): k is string => typeof k === 'string' && k.length > 0)
    : output
      ? flattenOutputKeys(output)
      : [];
  const status: TestStepStatus =
    raw.status === 'failed' || raw.status === 'waiting_approval' ? raw.status : 'completed';
  return {
    runId: raw.runId || '',
    nodeId: raw.nodeId || '',
    status,
    durationMs: typeof raw.durationMs === 'number' && Number.isFinite(raw.durationMs) ? raw.durationMs : 0,
    ...(output ? { output } : {}),
    outputKeys,
    artifacts: Array.isArray(raw.artifacts) ? raw.artifacts : [],
    ...(typeof raw.logsExcerpt === 'string' ? { logsExcerpt: raw.logsExcerpt } : {}),
    ...(typeof raw.error === 'string' && raw.error ? { error: raw.error } : {}),
    ...(raw.approvalRequired !== undefined ? { approvalRequired: Boolean(raw.approvalRequired) } : {}),
    ...(raw.approval ? { approval: raw.approval } : {}),
  };
}

export interface StepLogDTO {
  id: string;
  runId: string;
  hostId: string;
  nodeId: string;
  blockType: string;
  status: string;
  outPort: string;
  input: Record<string, unknown>;
  output: Record<string, unknown>;
  logsText: string;
  errorText?: string;
  zeroWrite: boolean;
  durationMs: number;
  attempt: number;
  startedAt: string;
  finishedAt: string;
}

export interface HostRunState {
  hostId: string;
  hostName: string;
  stage: string;
  status: string;
  zeroWrite: boolean;
  zeroTokens: boolean;
  durationMs: number;
  summary?: string;
  error?: string;
  pendingHitlId?: string;
  pendingNodeId?: string;
  startedAt?: string;
  finishedAt?: string;
}

export interface NodeRunState {
  nodeId: string;
  status: string;
  durationMs?: number;
  attempt?: number;
  summary?: string;
  error?: string;
  batchTotal?: number;
  batchDone?: number;
  batchFailed?: number;
  pendingApprovalId?: string;
}

export interface RunDetail {
  id: string;
  workflowId: string;
  workflowName: string;
  triggerSource: string;
  mode: string;
  failPolicy: string;
  status: string;
  inputs?: Record<string, unknown>;
  hostIds: string[];
  canaryHostId?: string;
  pendingHitlId?: string;
  pendingNodeId?: string;
  pendingApproval?: WorkflowApprovalRequest;
  /** Wave 25: Populated when status === 'waiting_trust' (untrusted mutating playbook). */
  trustOverview?: TrustOverview;
  /** Wave 25: True when an AI step returned decision='stop_early' with stopOnFalse enabled. */
  stoppedEarlyByAi?: boolean;
  /** Wave 25: Host IDs that failed during multi-host isolated execution (for RetryFailedHosts). */
  failedHostIds?: string[];
  definitionSnapshot: WorkflowDefinition;
  hostStates: Record<string, HostRunState>;
  nodeStates?: Record<string, NodeRunState>;
  steps: StepLogDTO[];
  artifacts?: WorkflowArtifact[];
  batchId?: string;
  batchIndex?: number;
  batchTotal?: number;
  resumable?: boolean;
  summary: string;
  zeroTokens: boolean;
  startedAt: string;
  finishedAt: string;
}

export interface WorkflowAgentHandoffPayload {
  workflowId: string;
  workflowName: string;
  runId?: string;
  nodeId: string;
  nodeLabel: string;
  nodeType: string;
  hostId?: string;
  hostName?: string;
  error?: string;
  logsExcerpt?: string;
}

export interface WorkflowSeed {
  nonce: number;
  subView?: 'hub' | 'canvas' | 'replay';
  workflowId?: string;
  templateId?: string;
  nodeId?: string;
  runId?: string;
  hostIds?: string[];
}

export const DEFAULT_TARGET_BY_NODE_TYPE: Record<AtomicNodeType, WorkflowTarget> = {
  'trigger.form': 'memory',
  'trigger.cron': 'memory',
  'connector.http': 'connector',
  'ssh.exec': 'host',
  'sftp.render': 'host',
  'local.exec': 'local',
  'data.transform': 'memory',
  'logic.branch': 'memory',
  'logic.batch': 'memory',
  'hitl.approve': 'memory',
  'ai.step': 'ai',
  'output.artifact': 'memory',
};

export const CONCURRENCY_KEY_PRESETS: readonly { key: string; labelZh: string; labelEn: string }[] = [
  { key: 'local-nic', labelZh: '本机网卡独占 (local-nic)', labelEn: 'Local NIC Exclusive (local-nic)' },
  {
    key: 'host:{{inputs.hubHostId}}',
    labelZh: '按中转主机串行 (host:{{inputs.hubHostId}})',
    labelEn: 'Per Hub Host (host:{{inputs.hubHostId}})',
  },
  {
    key: 'host:{{inputs.targetHostId}}',
    labelZh: '按目标主机串行 (host:{{inputs.targetHostId}})',
    labelEn: 'Per Target Host (host:{{inputs.targetHostId}})',
  },
  {
    key: 'connector:{{config.connectorId}}',
    labelZh: '按外部服务限流 (connector)',
    labelEn: 'Per Connector Rate-Limit (connector)',
  },
];

export const NODE_OUTPUT_HINTS: Record<
  AtomicNodeType,
  readonly { key: string; labelZh: string; labelEn: string }[]
> = {
  'trigger.form': [{ key: 'inputs', labelZh: '启动输入对象', labelEn: 'Launch inputs object' }],
  'trigger.cron': [{ key: 'triggeredAt', labelZh: '触发时间戳', labelEn: 'Triggered timestamp' }],
  'connector.http': [
    { key: 'status', labelZh: 'HTTP 状态码', labelEn: 'HTTP status code' },
    { key: 'body', labelZh: '响应正文', labelEn: 'Response body' },
    { key: 'extracted', labelZh: '提取字段结果', labelEn: 'Extracted JSONPath value' },
  ],
  'ssh.exec': [
    { key: 'stdout', labelZh: '标准输出', labelEn: 'Standard output' },
    { key: 'stderr', labelZh: '标准错误', labelEn: 'Standard error' },
    { key: 'exitCode', labelZh: '退出码', labelEn: 'Exit code' },
    { key: 'json', labelZh: '解析后的 JSON', labelEn: 'Parsed JSON output' },
    { key: 'captures', labelZh: '正则捕获分组', labelEn: 'Regex capture groups' },
  ],
  'sftp.render': [
    { key: 'remotePath', labelZh: '远程文件路径', labelEn: 'Remote file path' },
    { key: 'backupPath', labelZh: '备份文件路径', labelEn: 'Backup file path' },
    { key: 'verified', labelZh: '回读校验结果', labelEn: 'Readback verification result' },
  ],
  'local.exec': [
    { key: 'stdout', labelZh: '本机标准输出', labelEn: 'Local stdout' },
    { key: 'stderr', labelZh: '本机标准错误', labelEn: 'Local stderr' },
    { key: 'exitCode', labelZh: '退出码', labelEn: 'Exit code' },
  ],
  'data.transform': [
    { key: 'result', labelZh: '转换输出', labelEn: 'Transformed result' },
    { key: 'text', labelZh: '渲染文本', labelEn: 'Rendered text' },
    { key: 'base64', labelZh: 'Base64 编码结果', labelEn: 'Base64 encoded string' },
    { key: 'rows', labelZh: '结构化表格行', labelEn: 'Structured table rows' },
  ],
  'logic.branch': [{ key: 'matchedPort', labelZh: '命中的分支出口', labelEn: 'Matched branch port' }],
  'logic.batch': [
    { key: 'passedItems', labelZh: '通过项列表', labelEn: 'Passed items' },
    { key: 'failedItems', labelZh: '失败项列表', labelEn: 'Failed items' },
    { key: 'results', labelZh: '逐项执行结果', labelEn: 'Per-item results' },
    { key: 'summary', labelZh: '批量汇总摘要', labelEn: 'Batch summary' },
  ],
  'hitl.approve': [
    { key: 'approved', labelZh: '是否批准', labelEn: 'Approved flag' },
    { key: 'tweaks', labelZh: '审批微调参数', labelEn: 'Approval tweak params' },
  ],
  'ai.step': [
    { key: 'text', labelZh: 'AI 回复正文', labelEn: 'AI response text' },
    { key: 'json', labelZh: '结构化建议', labelEn: 'Structured JSON suggestion' },
    { key: 'summary', labelZh: '诊断摘要', labelEn: 'Diagnosis summary' },
    { key: 'suggestedPatch', labelZh: '建议修正配置', labelEn: 'Suggested config patch' },
  ],
  'output.artifact': [{ key: 'artifacts', labelZh: '交付产物列表', labelEn: 'Delivered artifacts list' }],
};

export const ATOMIC_BLOCKS: BlockMeta[] = [
  {
    type: 'trigger.form',
    code: 'TRG-FORM',
    category: 'trigger',
    target: 'memory',
    riskBadge: 'trigger',
    titleZh: '表单启动触发',
    titleEn: 'Form Launch Trigger',
    summaryZh: '定义启动参数表单，支持单次或批量多组输入运行',
    summaryEn: 'Define launch form fields for single or multi-set batch runs',
    ports: ['out'],
    zeroWrite: true,
    defaultConfig: { inputsSchema: [] },
  },
  {
    type: 'trigger.cron',
    code: 'TRG-CRON',
    category: 'trigger',
    target: 'memory',
    riskBadge: 'trigger',
    titleZh: '定时计划触发',
    titleEn: 'Scheduled Trigger',
    summaryZh: '按本地时间 5 位定时表达式自动触发并传入默认参数',
    summaryEn: 'Run automatically on a 5-field local schedule with default inputs',
    ports: ['out'],
    zeroWrite: true,
    defaultConfig: { cronExpr: '0 * * * *', defaultInputs: {} },
  },
  {
    type: 'connector.http',
    code: 'API-HTTP',
    category: 'remote',
    target: 'connector',
    riskBadge: 'read-only',
    titleZh: '外部服务调用',
    titleEn: 'External Service HTTP',
    summaryZh: '调用已配置的外部 API 连接器并按路径提取结果',
    summaryEn: 'Invoke a configured external API connector with Vault auth & JSONPath extract',
    ports: ['out', 'error'],
    zeroWrite: true,
    defaultConfig: {
      connectorId: '',
      method: 'GET',
      path: '/',
      query: {},
      headers: {},
      body: '',
      extractJsonPath: '',
      timeoutSec: 30,
    },
  },
  {
    type: 'ssh.exec',
    code: 'SSH-EXEC',
    category: 'remote',
    target: 'host',
    riskBadge: 'remote-write',
    titleZh: '远端命令执行',
    titleEn: 'Remote SSH Command',
    summaryZh: '在指定目标主机执行可编辑脚本，支持 JSON 解析与正则提取',
    summaryEn: 'Run editable shell script on target host with JSON parse & regex capture',
    ports: ['out', 'error'],
    zeroWrite: false,
    defaultConfig: {
      hostRef: '{{inputs.targetHostId}}',
      script: 'uname -a',
      parseJson: false,
      captureRegex: '',
      timeoutSec: 60,
      retries: 0,
      requiresApproval: false,
    },
  },
  {
    type: 'sftp.render',
    code: 'SFTP-TPL',
    category: 'remote',
    target: 'host',
    riskBadge: 'remote-write',
    titleZh: '配置模板下发',
    titleEn: 'SFTP Config Render',
    summaryZh: '渲染变量模板写入远程文件，自动备份并支持失败回滚',
    summaryEn: 'Render template to remote file with automatic .bak backup and rollback',
    ports: ['out', 'error'],
    zeroWrite: false,
    defaultConfig: {
      hostRef: '{{inputs.targetHostId}}',
      remotePath: '/etc/sing-box/config.json',
      template: '{}',
      mode: '0644',
      readbackVerify: true,
      rollbackOnFail: true,
      requiresApproval: false,
    },
  },
  {
    type: 'local.exec',
    code: 'LOC-EXEC',
    category: 'local',
    target: 'local',
    riskBadge: 'local-exec',
    titleZh: '本机受控执行',
    titleEn: 'Local Sandboxed Command',
    summaryZh: '在本机沙箱边界内执行测速或探测命令，默认强制人工确认',
    summaryEn: 'Run local probe/speedtest command inside safety boundary with approval gate',
    ports: ['out', 'error'],
    zeroWrite: true,
    defaultConfig: {
      command: 'curl -sS -o /dev/null -w "%{time_total}" https://example.com',
      workingDir: '',
      timeoutSec: 45,
      requiresApproval: true,
      readOnlyProbe: false,
    },
  },
  {
    type: 'data.transform',
    code: 'DAT-XFM',
    category: 'logic',
    target: 'memory',
    riskBadge: 'read-only',
    titleZh: '数据整理与模板',
    titleEn: 'Data Transform & Template',
    summaryZh: '在内存中提取字段、正则匹配、拼接模板或进行 Base64 编码',
    summaryEn: 'Extract fields, match regex, render templates, or Base64-encode in memory',
    ports: ['out'],
    zeroWrite: true,
    defaultConfig: {
      mode: 'template',
      template: '',
      jsonPath: '',
      captureRegex: '',
      encodeBase64: false,
    },
  },
  {
    type: 'logic.branch',
    code: 'LOG-BR',
    category: 'logic',
    target: 'memory',
    riskBadge: 'gate',
    titleZh: '条件分支路由',
    titleEn: 'Conditional Branch',
    summaryZh: '按上游输出表达式分流至不同后续出口，支持默认兜底分支',
    summaryEn: 'Route execution across named conditional ports with a default fallback',
    ports: ['pass', 'default'],
    zeroWrite: true,
    defaultConfig: {
      cases: [{ port: 'pass', label: '达标', expr: 'true' }],
    },
  },
  {
    type: 'logic.batch',
    code: 'LOG-BAT',
    category: 'logic',
    target: 'memory',
    riskBadge: 'gate',
    titleZh: '多机批量容器',
    titleEn: 'Multi-Target Batch Group',
    summaryZh: '对主机或参数列表执行串行、并行或先试跑 1 台后全量推开',
    summaryEn: 'Fan-out/fan-in container running child steps serial, parallel, or 1st-host-first',
    isContainer: true,
    ports: ['out'],
    zeroWrite: true,
    defaultConfig: {
      itemsExpr: '{{inputs.hostIds}}',
      strategy: 'canary',
      maxConcurrency: 3,
      continueOnError: true,
    },
  },
  {
    type: 'hitl.approve',
    code: 'APP-GATE',
    category: 'logic',
    target: 'memory',
    riskBadge: 'gate',
    titleZh: '人工确认与微调',
    titleEn: 'Approval & Param Tweak',
    summaryZh: '暂停流程持久化检查点，重启可续跑，确认前支持微调参数',
    summaryEn: 'Persist checkpoint across restarts and allow parameter tweaks before resuming',
    ports: ['approved', 'rejected'],
    zeroWrite: true,
    defaultConfig: {
      summary: '请确认变更内容与参数后再继续执行',
      tweakFields: [],
    },
  },
  {
    type: 'ai.step',
    code: 'AI-STEP',
    category: 'ai',
    target: 'ai',
    riskBadge: 'ai',
    titleZh: 'AI 智能分析与调优',
    titleEn: 'Controlled AI Step',
    summaryZh: '结合上下文诊断异常或生成调优补丁，受限于最大步数与只读工具集',
    summaryEn: 'Diagnose issues or suggest tuning patches within bounded steps and read-only tools',
    ports: ['out'],
    zeroWrite: true,
    defaultConfig: {
      promptTemplate: '请结合上游步骤结果分析异常原因并给出清晰建议。',
      providerId: '',
      modelId: '',
      jsonSchemaHint: '',
      allowedTools: [],
      maxToolSteps: 3,
      maxLoopIterations: 2,
    },
  },
  {
    type: 'output.artifact',
    code: 'OUT-ART',
    category: 'output',
    target: 'memory',
    riskBadge: 'output',
    titleZh: '交付产物输出',
    titleEn: 'Delivery Artifacts',
    summaryZh: '生成可一键复制的链接、离线二维码、多机指标对比表或文本文件',
    summaryEn: 'Emit copyable URLs, offline QR codes, multi-host metrics tables, or text files',
    ports: [],
    zeroWrite: true,
    defaultConfig: {
      artifacts: [
        {
          kind: 'url_copy',
          title: '交付链接',
          subtitle: '',
          valueTemplate: '',
        },
      ],
    },
  },
];

export const CUSTOM_NODE_BLOCK_META: BlockMeta = {
  type: CUSTOM_NODE_TYPE,
  code: 'CUSTOM',
  category: 'custom',
  target: 'host',
  riskBadge: 'remote-write',
  titleZh: '自定义能力节点',
  titleEn: 'Custom Capability Node',
  summaryZh: '绑定本地目录包、本地单文件、远程脚本或子流程的可复用能力节点',
  summaryEn: 'Reusable capability node backed by a local bundle, local script, remote URL, or subflow',
  ports: ['out', 'error'],
  zeroWrite: false,
  defaultConfig: {
    customNodeId: '',
    hostRef: '{{inputs.targetHostId}}',
    inputValues: {},
  },
};

export function isCustomNode(
  node: Pick<WorkflowNode, 'type' | 'customNodeId' | 'inlineDef'> | null | undefined,
): boolean {
  if (!node) return false;
  return node.type === CUSTOM_NODE_TYPE || Boolean(node.customNodeId) || Boolean(node.inlineDef);
}

export function createDefaultCustomNodeDef(id = ''): CustomNodeDef {
  return {
    id,
    version: 1,
    name: '',
    nameEn: '',
    description: '',
    descriptionEn: '',
    category: 'custom',
    origin: 'user',
    riskLevel: 'write_confirm',
    defaultTarget: 'host',
    inputs: [],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'local_file',
        localPath: '',
        interpreter: 'auto',
        convertCrlfToLf: true,
      },
      args: [],
      envMap: {},
      timeoutSec: 90,
    },
    outputs: [
      {
        key: 'stdout',
        label: '标准输出',
        labelEn: 'Standard Output',
        type: 'string',
        extractor: 'stdout',
      },
    ],
  };
}

/** Normalize Go-serialized CustomNodeDef so nil slices never arrive as null in UI code. */
export function normalizeCustomNodeDef(raw: CustomNodeDef): CustomNodeDef {
  const src = raw.runner?.source;
  return {
    ...raw,
    inputs: Array.isArray(raw.inputs) ? raw.inputs : [],
    outputs: Array.isArray(raw.outputs)
      ? raw.outputs.map((o) => ({
          ...o,
          ...(o.sensitiveKeys ? { sensitiveKeys: Array.isArray(o.sensitiveKeys) ? o.sensitiveKeys : [] } : {}),
        }))
      : [],
    runner: {
      ...(raw.runner ?? { kind: 'script_remote' }),
      args: Array.isArray(raw.runner?.args) ? raw.runner.args : [],
      envMap: raw.runner?.envMap && typeof raw.runner.envMap === 'object' ? raw.runner.envMap : {},
      ...(src
        ? {
            source: {
              ...src,
              ...(src.ignorePatterns !== undefined
                ? { ignorePatterns: Array.isArray(src.ignorePatterns) ? src.ignorePatterns : [] }
                : {}),
            },
          }
        : {}),
    },
  };
}

/** Normalize Go-serialized LocalScriptMeta so nil previewLines never arrives as null. */
export function normalizeLocalScriptMeta(raw: LocalScriptMeta): LocalScriptMeta {
  return {
    ...raw,
    previewLines: Array.isArray(raw.previewLines) ? raw.previewLines : [],
  };
}

export function defaultTargetForNodeType(type: string): WorkflowTarget {
  if (type === CUSTOM_NODE_TYPE) {
    return 'host';
  }
  if (type in DEFAULT_TARGET_BY_NODE_TYPE) {
    return DEFAULT_TARGET_BY_NODE_TYPE[type as AtomicNodeType];
  }
  if (type.startsWith('connector')) return 'connector';
  if (type.startsWith('ssh') || type.startsWith('sftp') || type.startsWith('act_') || type.startsWith('ins_')) {
    return 'host';
  }
  if (type.startsWith('local')) return 'local';
  if (type.startsWith('ai') || type.startsWith('agt_')) return 'ai';
  return 'memory';
}

export function defaultPortsForNodeType(type: string, config?: Record<string, unknown>): string[] {
  if (type === CUSTOM_NODE_TYPE) {
    return ['out', 'error'];
  }
  if (type === 'logic.branch') {
    const cases = Array.isArray(config?.cases) ? (config.cases as BranchCase[]) : [];
    const ports = cases.map((c) => (c?.port || '').trim()).filter(Boolean);
    if (!ports.includes('default')) ports.push('default');
    return ports.length > 1 ? ports : ['pass', 'default'];
  }
  const found = ATOMIC_BLOCKS.find((b) => b.type === type);
  if (found) return [...found.ports];
  return ['out'];
}

export function createDefaultNodeConfig(type: AtomicNodeType | string): Record<string, unknown> {
  if (type === CUSTOM_NODE_TYPE) {
    return JSON.parse(JSON.stringify(CUSTOM_NODE_BLOCK_META.defaultConfig)) as Record<string, unknown>;
  }
  const found = ATOMIC_BLOCKS.find((b) => b.type === type);
  if (!found?.defaultConfig) return {};
  return JSON.parse(JSON.stringify(found.defaultConfig)) as Record<string, unknown>;
}

/** Normalize a raw v1 or v2 node into clean Wave 16/19 v2 shape. */
export function normalizeWorkflowNode(raw: Partial<WorkflowNode> & { id: string }): WorkflowNode {
  const type = (raw.type || raw.blockType || 'ssh.exec').trim();
  const label = raw.label ?? raw.title ?? type;
  const x = typeof raw.position?.x === 'number' ? raw.position.x : typeof raw.posX === 'number' ? raw.posX : 0;
  const y = typeof raw.position?.y === 'number' ? raw.position.y : typeof raw.posY === 'number' ? raw.posY : 0;
  const config =
    raw.config && typeof raw.config === 'object'
      ? { ...raw.config }
      : raw.params && typeof raw.params === 'object'
        ? { ...raw.params }
        : createDefaultNodeConfig(type);
  const customNodeId =
    (typeof raw.customNodeId === 'string' && raw.customNodeId.trim()) ||
    (typeof config.customNodeId === 'string' && config.customNodeId.trim()) ||
    undefined;
  const inlineDef =
    raw.inlineDef && typeof raw.inlineDef === 'object'
      ? normalizeCustomNodeDef(raw.inlineDef)
      : undefined;
  const section =
    typeof raw.section === 'string' && raw.section.trim() ? raw.section.trim() : undefined;
  const hostId =
    typeof raw.hostId === 'string' && raw.hostId.trim() ? raw.hostId.trim() : undefined;
  const target = raw.target || defaultTargetForNodeType(type);
  return {
    id: raw.id,
    type,
    ...(customNodeId ? { customNodeId } : {}),
    ...(inlineDef ? { inlineDef } : {}),
    ...(section ? { section } : {}),
    ...(hostId ? { hostId } : {}),
    label,
    target,
    ...(raw.parentId ? { parentId: raw.parentId } : {}),
    ...(typeof raw.width === 'number' ? { width: raw.width } : {}),
    ...(typeof raw.height === 'number' ? { height: raw.height } : {}),
    position: { x, y },
    config,
    ...(raw.concurrencyKey ? { concurrencyKey: raw.concurrencyKey } : {}),
    ...(typeof raw.concurrencyLimit === 'number' ? { concurrencyLimit: raw.concurrencyLimit } : {}),
    ...(raw.ruleSummary ? { ruleSummary: raw.ruleSummary } : {}),
    ...(raw.policy ? { policy: { ...raw.policy } } : {}),
  };
}

/** Normalize a raw v1 or v2 edge into clean Wave 16 v2 shape. */
export function normalizeWorkflowEdge(raw: Partial<WorkflowEdge> & { id: string }): WorkflowEdge {
  const source = raw.source || raw.fromNodeId || '';
  const target = raw.target || raw.toNodeId || '';
  const sourceHandle = raw.sourceHandle ?? raw.fromPort ?? 'out';
  return {
    id: raw.id,
    source,
    ...(sourceHandle ? { sourceHandle } : {}),
    target,
    ...(raw.targetHandle ? { targetHandle: raw.targetHandle } : {}),
    ...(raw.label ? { label: raw.label } : {}),
  };
}

/** Gracefully upgrade legacy version 1 definitions into clean Wave 16 version 2 shape. */
export function normalizeWorkflowDefinition(raw: Partial<WorkflowDefinition> & { id: string }): WorkflowDefinition {
  const nodes = (raw.nodes ?? []).map((n) => normalizeWorkflowNode(n));
  const edges = (raw.edges ?? [])
    .map((e) => normalizeWorkflowEdge(e))
    .filter((e) => e.source && e.target);

  // Sync inputsSchema from trigger.form node if definition-level inputsSchema is absent
  let inputsSchema = Array.isArray(raw.inputsSchema) ? raw.inputsSchema : undefined;
  if (!inputsSchema) {
    const formTrigger = nodes.find((n) => n.type === 'trigger.form');
    if (formTrigger && Array.isArray(formTrigger.config?.inputsSchema)) {
      inputsSchema = formTrigger.config.inputsSchema as WorkflowInputField[];
    }
  }

  return {
    id: raw.id,
    version: raw.version && raw.version >= 2 ? raw.version : 2,
    name: raw.name ?? raw.id,
    description: raw.description ?? '',
    isOfficial: Boolean(raw.isOfficial),
    ...(raw.templateId ? { templateId: raw.templateId } : {}),
    ...(raw.cronExpr ? { cronExpr: raw.cronExpr } : {}),
    cronEnabled: Boolean(raw.cronEnabled),
    ...(raw.lastCronAt ? { lastCronAt: raw.lastCronAt } : {}),
    defaultMode: raw.defaultMode || 'canary',
    defaultFailPolicy: raw.defaultFailPolicy || 'stop_on_error',
    ...(raw.targetHostIds ? { targetHostIds: [...raw.targetHostIds] } : {}),
    ...(raw.hostSelector ? { hostSelector: normalizeHostSelector(raw.hostSelector) } : {}),
    ...(raw.batchFirstGuard !== undefined ? { batchFirstGuard: Boolean(raw.batchFirstGuard) } : {}),
    ...(raw.isDraftFromChat !== undefined ? { isDraftFromChat: Boolean(raw.isDraftFromChat) } : {}),
    ...(raw.trustedDigest ? { trustedDigest: raw.trustedDigest } : {}),
    ...(raw.trustedAt ? { trustedAt: raw.trustedAt } : {}),
    ...(raw.currentDigest ? { currentDigest: raw.currentDigest } : {}),
    ...(raw.isTrusted !== undefined ? { isTrusted: Boolean(raw.isTrusted) } : {}),
    ...(raw.trustReason ? { trustReason: raw.trustReason } : {}),
    ...(inputsSchema ? { inputsSchema } : {}),
    nodes,
    edges,
    ...(raw.createdAt ? { createdAt: raw.createdAt } : {}),
    ...(raw.updatedAt ? { updatedAt: raw.updatedAt } : {}),
  };
}

/** Collect all upstream ancestor nodes reachable backwards from `nodeId` (cycle-safe). */
export function collectUpstreamNodes(
  def: Pick<WorkflowDefinition, 'nodes' | 'edges'>,
  nodeId: string,
): WorkflowNode[] {
  const byId = new Map(def.nodes.map((n) => [n.id, n]));
  const incoming = new Map<string, string[]>();
  for (const e of def.edges) {
    const src = e.source || e.fromNodeId || '';
    const dst = e.target || e.toNodeId || '';
    if (!src || !dst) continue;
    const list = incoming.get(dst) ?? [];
    list.push(src);
    incoming.set(dst, list);
  }
  const visited = new Set<string>([nodeId]);
  const queue: string[] = [...(incoming.get(nodeId) ?? [])];
  // Also include parent batch container's upstream ancestors when node is inside a logic.batch group
  const self = byId.get(nodeId);
  if (self?.parentId) {
    queue.push(...(incoming.get(self.parentId) ?? []));
  }
  const result: WorkflowNode[] = [];
  while (queue.length > 0) {
    const cur = queue.shift()!;
    if (visited.has(cur)) continue;
    visited.add(cur);
    const node = byId.get(cur);
    if (node) {
      result.push(node);
      for (const prev of incoming.get(cur) ?? []) {
        if (!visited.has(prev)) queue.push(prev);
      }
      if (node.parentId && !visited.has(node.parentId)) {
        for (const prev of incoming.get(node.parentId) ?? []) {
          if (!visited.has(prev)) queue.push(prev);
        }
      }
    }
  }
  return result;
}
