/**
 * Wave 29 Folder-as-Flow v2 TypeScript contracts aligned 1:1 with
 * `frontend/bindings/routehelm/internal/flow/models.ts` and
 * `frontend/bindings/routehelm/internal/app/{models,flowservice}.ts`.
 */

export type FlowStepKind = 'script' | 'app' | 'agent' | 'local_script';
export type FlowOnErrorPolicy = 'stop' | 'continue' | 'retry' | 'agent_rescue';
export type FlowOrigin = 'template' | 'user' | 'imported' | 'agent';
export type FlowBindingMode = 'static' | 'dynamic';
export type FlowTriggerSource = 'manual' | 'agent' | 'cron' | 'step_test' | 'retry' | 'resume';
export type FlowTrustMode = 'digest' | 'agent_managed';
export type FlowRiskTier = 'L0' | 'L1' | 'L2';

export interface DiffLine {
  kind: 'context' | 'add' | 'remove' | string;
  oldLine?: number;
  newLine?: number;
  text: string;
}

export interface FileDiff {
  path: string;
  status: 'added' | 'modified' | 'removed' | string;
  lines: DiffLine[];
}

export interface EffectExecutionResult {
  type: string;
  status: 'ok' | 'degraded' | 'rejected' | 'error' | string;
  message?: string;
  data?: Record<string, unknown> | null;
}

export interface FlowBindingSelector {
  tags?: string[];
  role?: string;
  region?: string;
  onlineOnly?: boolean;
  [key: string]: unknown;
}

export interface FlowBinding {
  slug: string;
  mode: FlowBindingMode | string;
  hostIds: string[];
  selector?: FlowBindingSelector | null;
  params?: Record<string, unknown> | null;
  canaryFirst: boolean;
  updatedAt?: string;
}

export interface FlowFileEntry {
  path: string;
  size: number;
  sha256: string;
  modTime: string;
}

export interface FlowParam {
  name: string;
  label?: string;
  type?: 'string' | 'int' | 'bool' | 'select' | 'secret_ref' | string;
  default?: unknown;
  required?: boolean;
  secret?: boolean;
  description?: string;
  options?: string[];
}

export interface FlowStep {
  id: string;
  title?: string;
  description?: string;
  kind: FlowStepKind | string;
  enabled?: boolean | null;
  readOnly?: boolean;
  when?: string;
  onError?: FlowOnErrorPolicy | string;
  retryCount?: number;
  retryDelaySec?: number;
  timeoutSec?: number;
  scriptDir?: string;
  entry?: string;
  uses?: string;
  agentScope?: 'per_host' | 'aggregate' | string;
  agentRule?: string;
  effects?: string[];
  params?: Record<string, unknown> | null;
}

export interface FlowSpec {
  version: number;
  name: string;
  description?: string;
  origin?: FlowOrigin | string;
  readOnly?: boolean;
  params?: FlowParam[];
  steps: FlowStep[];
}

export interface FlowSummary {
  slug: string;
  name: string;
  description: string;
  origin: FlowOrigin | string;
  readOnly: boolean;
  stepCount: number;
  fileCount: number;
  codeDigest: string;
  declaredEffects: string[];
  hasUndo: boolean;
  modTime: string;
  dirPath: string;
}

export interface FlowDetail {
  summary: FlowSummary;
  spec: FlowSpec;
  rawYaml: string;
  files: FlowFileEntry[];
}

export interface FlowTrust {
  slug: string;
  codeDigest: string;
  trustedAt: string;
  trustedSnapshotJson: string;
  trustMode?: FlowTrustMode | string;
  trustedBy?: string;
  lastAppDigest?: string;
  lastAppActor?: string;
  importReviewed?: boolean;
}

export interface TrustDiffReport {
  slug: string;
  firstTrust: boolean;
  trusted: boolean;
  readOnly: boolean;
  oldDigest?: string;
  newDigest: string;
  declaredEffects: string[];
  changedFiles: FileDiff[];
  summary: string;
  riskTier?: FlowRiskTier | string;
  escalationReasons?: string[];
  trustMode?: FlowTrustMode | string;
  trustedBy?: string;
  lastAppActor?: string;
  externalDrift?: boolean;
  importUnreviewed?: boolean;
  downgradeOnly?: boolean;
}

export interface FlowStepPatch {
  id: string;
  title?: string | null;
  description?: string | null;
  enabled?: boolean | null;
  readOnly?: boolean | null;
  when?: string | null;
  onError?: string | null;
  retryCount?: number | null;
  retryDelaySec?: number | null;
  timeoutSec?: number | null;
  scriptDir?: string | null;
  entry?: string | null;
  uses?: string | null;
  agentScope?: string | null;
  agentRule?: string | null;
  params?: Record<string, unknown> | null;
  replaceParams?: boolean;
}

export interface FlowYAMLPatch {
  name?: string | null;
  description?: string | null;
  origin?: string | null;
  readOnly?: boolean | null;
  params?: FlowParam[] | null;
  stepPatches?: FlowStepPatch[] | null;
  addSteps?: FlowStep[] | null;
  removeSteps?: string[] | null;
  reorderIds?: string[] | null;
}

export interface FlowRunRecord {
  id: string;
  slug: string;
  flowName: string;
  triggerSource: FlowTriggerSource | string;
  status: string;
  codeDigest: string;
  hostIds: string[];
  summary: string;
  errorMessage?: string;
  startedAt: string;
  finishedAt?: string;
  createdAt: string;
}

export interface FlowRunStepRecord {
  id?: number;
  runId: string;
  slug: string;
  hostId: string;
  stepId: string;
  stepIndex: number;
  kind: FlowStepKind | string;
  status: string;
  summary: string;
  output?: Record<string, unknown> | null;
  secretsRefs?: Record<string, string> | null;
  effects?: EffectExecutionResult[];
  logText?: string;
  durationMs: number;
  startedAt: string;
  finishedAt?: string;
}

export interface FlowSchedule {
  id: string;
  slug: string;
  name: string;
  cronExpr: string;
  enabled: boolean;
  binding?: FlowBinding | null;
  lastRunAt?: string;
  nextRunAt?: string;
  updatedAt?: string;
}

export interface HostRunResult {
  hostId: string;
  hostName?: string;
  status: string;
  error?: string;
  failedStep?: string;
  priorSteps?: Array<string | FlowRunStepRecord>;
  hostFacts?: Record<string, unknown> | null;
  diagnostics?: Record<string, unknown> | null;
  steps: FlowRunStepRecord[];
}

export interface FlowRunResult {
  run: FlowRunRecord;
  hosts: Record<string, HostRunResult>;
  aggregate?: FlowRunStepRecord[];
  artifacts?: Array<Record<string, unknown>>;
  reusedPrior?: boolean;
}

export interface FlowTemplateMeta {
  id: string;
  defaultSlug: string;
  name: string;
  description: string;
  stepCount: number;
  readOnly: boolean;
  effects: string[];
}

export interface LocalPreflightResult {
  available: boolean;
  os: string;
  bashPath?: string;
  needsAgentRewriteHint?: boolean;
  message?: string;
}

export interface ImportPreview {
  suggestedSlug: string;
  name: string;
  description: string;
  stepCount: number;
  fileCount: number;
  totalBytes: number;
  codeDigest: string;
  readOnly: boolean;
  declaredEffects: string[];
  files: string[];
}

export interface CreateFlowRequest {
  templateId?: 'vps-onboarding' | 'vps-5step-onboarding' | 'read-only-inspect' | 'blank' | string;
  slug?: string;
  name?: string;
  description?: string;
  rawYaml?: string;
  files?: Record<string, string> | null;
  overwrite?: boolean;
}

export interface UpdateFlowMetaRequest {
  slug: string;
  patch: FlowYAMLPatch;
  recordUndo: boolean;
}

export interface WriteFlowFileRequest {
  slug: string;
  relPath: string;
  content: string;
  recordUndo: boolean;
}

export interface ImportFlowZipRequest {
  zipBase64?: string;
  zipPath?: string;
  targetSlug?: string;
  overwrite?: boolean;
  inspectOnly?: boolean;
}

export interface ImportFlowZipResult {
  preview: ImportPreview;
  flow?: FlowFullDTO | null;
}

export interface ExportFlowZipResult {
  slug: string;
  filename: string;
  zipBase64: string;
  sizeBytes: number;
}

export interface RunFlowRequest {
  slug: string;
  hostIdsOverride?: string[] | null;
  params?: Record<string, unknown> | null;
  canaryFirst?: boolean;
  onlyStepId?: string;
  startFromStepId?: string;
  retryRunId?: string;
  trustCodeDigest?: string;
  triggerSource?: FlowTriggerSource | string;
}

export interface ResolveFlowChoiceRequest {
  slug: string;
  runId: string;
  hostId?: string;
  stepId?: string;
  onlyStepId?: boolean;
  choice: 'reuse' | 'reinstall';
  sessionId?: string;
  messageId?: string;
  toolCallId?: string;
}

export interface RunFlowResponse {
  needsTrust?: boolean;
  trustDiff?: TrustDiffReport | null;
  singBoxMissing?: boolean;
  result?: FlowRunResult | null;
  error?: string;
}

export interface FlowListItemDTO {
  slug: string;
  name: string;
  description: string;
  origin: FlowOrigin | string;
  readOnly: boolean;
  stepCount: number;
  fileCount: number;
  codeDigest: string;
  declaredEffects: string[];
  hasUndo: boolean;
  modTime: string;
  dirPath: string;
  trusted: boolean;
  trustedDigest?: string;
  trustedAt?: string;
  trustMode?: FlowTrustMode | string;
  trustedBy?: string;
  lastAppActor?: string;
  importUnreviewed?: boolean;
  riskTier?: FlowRiskTier | string;
  escalationReasons?: string[];
  binding?: FlowBinding | null;
  schedules: FlowSchedule[];
  lastRun?: FlowRunRecord | null;
}

export interface FlowFullDTO {
  detail: FlowDetail;
  trust?: FlowTrust | null;
  trustDiff: TrustDiffReport;
  binding?: FlowBinding | null;
  schedules: FlowSchedule[];
  runs: FlowRunRecord[];
}

export interface FlowRunDetailDTO {
  run: FlowRunRecord;
  steps: FlowRunStepRecord[];
}

export interface FlowStepLogEvent {
  runId: string;
  slug: string;
  hostId: string;
  stepId: string;
  stream?: 'stdout' | 'stderr' | string;
  chunk?: string;
  line?: string;
  timestamp?: string;
}

export interface FlowUpdatedEvent {
  slug?: string;
  action: string;
  codeDigest?: string;
  scheduleId?: string;
}

export interface DataDirInfoDTO {
  dataDir: string;
  cacheDir: string;
  flowsDir: string;
  skillsDir: string;
  workspaceBinDir: string;
  workspaceRunsDir: string;
  webView2Dir: string;
  bootstrapPath?: string;
  mode: string;
  portable: boolean;
  needsConfirm: boolean;
  legacyDir?: string;
  legacyDetected: boolean;
}

export interface MigrateDataDirResult {
  sourceDir: string;
  targetDir: string;
  bootstrapPath: string;
  filesCopied: number;
  bytesCopied: number;
  restartNeeded: boolean;
}

export interface LegacyImportReport {
  hostsImported: number;
  credentialsImported: number;
  credentialsLocked: number;
  sanitizedHints: number;
  warnings: string[];
}

export interface ManagedSingBoxInfo {
  installed: boolean;
  path?: string;
  expectedPath: string;
  source?: 'env' | 'managed' | 'path' | 'missing' | string;
  version?: string;
}

// --- Null-safe normalizers for Go nil slices/maps ---

export function normalizeTrustDiffReport(raw: TrustDiffReport): TrustDiffReport {
  return {
    ...raw,
    declaredEffects: Array.isArray(raw.declaredEffects) ? raw.declaredEffects : [],
    escalationReasons: Array.isArray(raw.escalationReasons) ? raw.escalationReasons : [],
    changedFiles: Array.isArray(raw.changedFiles)
      ? raw.changedFiles.map((f) => ({
          ...f,
          lines: Array.isArray(f.lines) ? f.lines : [],
        }))
      : [],
  };
}

export function normalizeFlowBinding(raw?: FlowBinding | null): FlowBinding | null {
  if (!raw) return null;
  return {
    ...raw,
    hostIds: Array.isArray(raw.hostIds) ? raw.hostIds : [],
    selector: raw.selector && typeof raw.selector === 'object' ? raw.selector : null,
    params: raw.params && typeof raw.params === 'object' ? raw.params : null,
  };
}

export function normalizeFlowRunRecord(raw: FlowRunRecord): FlowRunRecord {
  return {
    ...raw,
    hostIds: Array.isArray(raw.hostIds) ? raw.hostIds : [],
  };
}

export function normalizeFlowRunStepRecord(raw: FlowRunStepRecord): FlowRunStepRecord {
  return {
    ...raw,
    effects: Array.isArray(raw.effects) ? raw.effects : [],
  };
}

export function normalizeFlowDetail(raw: FlowDetail): FlowDetail {
  return {
    ...raw,
    summary: {
      ...raw.summary,
      declaredEffects: Array.isArray(raw.summary?.declaredEffects)
        ? raw.summary.declaredEffects
        : [],
    },
    spec: {
      ...raw.spec,
      params: Array.isArray(raw.spec?.params)
        ? raw.spec.params.map((p) => ({
            ...p,
            ...(p.options !== undefined
              ? { options: Array.isArray(p.options) ? p.options : [] }
              : {}),
          }))
        : [],
      steps: Array.isArray(raw.spec?.steps)
        ? raw.spec.steps.map((s) => ({
            ...s,
            effects: Array.isArray(s.effects) ? s.effects : [],
          }))
        : [],
    },
    files: Array.isArray(raw.files) ? raw.files : [],
  };
}

export function normalizeFlowListItem(raw: FlowListItemDTO): FlowListItemDTO {
  return {
    ...raw,
    declaredEffects: Array.isArray(raw.declaredEffects) ? raw.declaredEffects : [],
    escalationReasons: Array.isArray(raw.escalationReasons) ? raw.escalationReasons : [],
    binding: normalizeFlowBinding(raw.binding),
    schedules: Array.isArray(raw.schedules) ? raw.schedules : [],
    lastRun: raw.lastRun ? normalizeFlowRunRecord(raw.lastRun) : null,
  };
}

export function normalizeFlowFullDTO(raw: FlowFullDTO): FlowFullDTO {
  return {
    ...raw,
    detail: normalizeFlowDetail(raw.detail),
    trustDiff: normalizeTrustDiffReport(raw.trustDiff),
    binding: normalizeFlowBinding(raw.binding),
    schedules: Array.isArray(raw.schedules) ? raw.schedules : [],
    runs: Array.isArray(raw.runs) ? raw.runs.map(normalizeFlowRunRecord) : [],
  };
}

export function normalizeFlowRunDetail(raw: FlowRunDetailDTO): FlowRunDetailDTO {
  return {
    run: normalizeFlowRunRecord(raw.run),
    steps: Array.isArray(raw.steps) ? raw.steps.map(normalizeFlowRunStepRecord) : [],
  };
}

export function normalizeRunFlowResponse(raw: RunFlowResponse): RunFlowResponse {
  return {
    ...raw,
    ...(raw.trustDiff ? { trustDiff: normalizeTrustDiffReport(raw.trustDiff) } : {}),
    ...(raw.result
      ? {
          result: {
            ...raw.result,
            run: normalizeFlowRunRecord(raw.result.run),
            hosts:
              raw.result.hosts && typeof raw.result.hosts === 'object'
                ? Object.fromEntries(
                    Object.entries(raw.result.hosts).map(([k, v]) => [
                      k,
                      {
                        ...v,
                        priorSteps: Array.isArray(v.priorSteps)
                          ? v.priorSteps.map((entry) =>
                              typeof entry === 'string'
                                ? entry
                                : normalizeFlowRunStepRecord(entry),
                            )
                          : [],
                        steps: Array.isArray(v.steps)
                          ? v.steps.map(normalizeFlowRunStepRecord)
                          : [],
                      },
                    ]),
                  )
                : {},
            aggregate: Array.isArray(raw.result.aggregate)
              ? raw.result.aggregate.map(normalizeFlowRunStepRecord)
              : [],
            artifacts: Array.isArray(raw.result.artifacts) ? raw.result.artifacts : [],
          },
        }
      : {}),
  };
}
