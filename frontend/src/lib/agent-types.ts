import type { TrustDiffReport } from './flow-types';
import type { HITLApprovalCard } from './settings-schema';

export type AgentSessionCategory = 'manual' | 'cron_report' | 'auto_diag' | 'multihost' | 'setup';

export type MultiHostExecMode = 'parallel' | 'serial' | 'canary';
export type MultiHostFailPolicy = 'stop_on_error' | 'continue_on_error';

export interface MultiHostHostStatus {
  hostId: string;
  hostName: string;
  status: 'pending' | 'waiting_confirm' | 'running' | 'pass' | 'fail' | 'skipped';
  exitCode: number;
  durationMs: number;
  logExcerpt?: string;
  error?: string;
}

export type SecretPromptKind =
  | 'host_create'
  | 'host_credential_update'
  | 'connector_secret'
  | 'api_key'
  | 'ssh_password'
  | 'ssh_private_key'
  | 'proxy_secret'
  | 'generic_secret';

export interface ConnectorSecretDraft {
  connectorId?: string;
  name?: string;
  baseUrl?: string;
  allowedHosts?: string[];
  authType?: string;
  authDescription?: string;
  defaultHeaders?: Record<string, string>;
  secretPaths?: string[];
  notes?: string;
}

export interface SubscriptionPublishHITLPreview {
  action?: string;
  profileId?: string;
  profileName?: string;
  targetFormat?: string;
  publishMode?: string;
  publishTarget?: string;
  routingProfileId?: string;
  routingProfileName?: string;
  selectionMode?: string;
  nodeCount?: number;
  externalSourceCount?: number;
  regionAutoGroups?: boolean;
  remoteQuotaHeaderMode?: string;
  injectRemoteQuotaNodes?: boolean;
  strictLocked?: boolean;
  cloudflareWorkerName?: string;
  cloudflareCustomDomain?: string;
  publishVersion?: number;
  compileOk?: boolean | null;
  summaryLines?: string[] | null;
  maskedUrl?: string;
}

export interface ConnectorHITLPreview {
  connectorId?: string;
  name?: string;
  baseUrl?: string;
  allowedHosts?: string[];
  authType?: string;
  authDescription?: string;
  secretPaths?: string[];
  requiresSecret?: boolean;
  method?: string;
  url?: string;
  path?: string;
  headers?: Record<string, string>;
  query?: Record<string, string>;
  bodyPreview?: string;
  slug?: string;
  targetPath?: string;
  title?: string;
  description?: string;
  contentPreview?: string;
}

export interface SecretPromptHostDraft {
  hostId?: string;
  hostName?: string;
  name?: string;
  host?: string;
  port?: number;
  username?: string;
  role?: string;
  tags?: string[];
  provider?: string;
  region?: string;
  expireDate?: string;
  monthlyBwGb?: number;
  networkMode?: string;
  portRange?: string;
  internalIp?: string;
  notes?: string;
}

export interface SecretPromptState {
  requestId: string;
  runId: string;
  sessionId: string;
  toolCallId?: string;
  toolName?: string;
  kind: SecretPromptKind;
  status: 'awaiting_secret_input' | 'completed' | 'cancelled' | 'expired';
  label: string;
  description?: string;
  vaultPrefix: string;
  allowExisting: boolean;
  hostDraft?: SecretPromptHostDraft;
  connectorDraft?: ConnectorSecretDraft;
  vaultRef?: string;
  hostId?: string;
  error?: string;
}

export interface ResolveSecretInputPayload {
  action: 'submit' | 'cancel';
  credMode?: 'ssh_password' | 'ssh_private_key' | 'existing' | 'secret';
  secret?: string;
  passphrase?: string;
  existingRef?: string;
  label?: string;
  hostDraft?: SecretPromptHostDraft;
}

export type ApprovalKind =
  | 'settings_patch'
  | 'ssh_exec'
  | 'sftp_transfer'
  | 'flow_run'
  | 'workflow_multihost'
  | 'workflow_rescue'
  | 'connector_register'
  | 'connector_http_call'
  | 'connector_save_skill'
  | 'sub_source_manage'
  | 'sub_node_manage'
  | 'sub_routing_save'
  | 'sub_profile_publish';

export type AgentRiskTier = 'L0' | 'L1' | 'L2';

export interface AirlockHit {
  kind: string;
  confidence: 'high' | 'suspicious' | string;
  hint: string;
  length: number;
  hostHint?: string;
  ephemeralRef?: string;
  placeholder?: string;
}

export interface AirlockPreviewResult {
  displayText: string;
  llmText?: string;
  hits: AirlockHit[];
  hasSecrets: boolean;
  hasSuspicious: boolean;
}

export interface UIMessagePart {
  type:
    | 'text'
    | 'reasoning'
    | 'tool-call'
    | 'tool-result'
    | 'approval-request'
    | 'secret-input-request'
    | 'data-progress';
  text?: string;
  airlockHits?: AirlockHit[];
  toolCallId?: string;
  toolName?: string;
  args?: Record<string, unknown>;
  result?: unknown;
  status?: 'running' | 'ok' | 'error';
  durationMs?: number;
  readOnly?: boolean;

  approvalId?: string;
  approvalKind?: ApprovalKind;
  summary?: string;
  risk?: 'high';
  riskTier?: AgentRiskTier;
  riskReason?: string;
  canGrantSessionHost?: boolean;
  approvalStatus?: 'pending' | 'approved' | 'rejected' | 'completed' | 'failed' | 'expired';
  command?: string;
  editedCommand?: string;
  remotePath?: string;
  hostIds?: string[];
  workflowId?: string;
  flowSlug?: string;
  flowTrustDiff?: TrustDiffReport | Record<string, unknown>;
  mode?: MultiHostExecMode;
  failPolicy?: MultiHostFailPolicy;
  diffCard?: HITLApprovalCard;
  matrix?: MultiHostHostStatus[];
  connectorPreview?: ConnectorHITLPreview;
  subscriptionPreview?: SubscriptionPublishHITLPreview;

  secretPrompt?: SecretPromptState;

  label?: string;
  completed?: number;
  total?: number;
  hostStatus?: MultiHostHostStatus;
}

export interface AgentContextRef {
  type: 'host' | 'file' | 'logs' | 'settings' | 'workflow' | 'flow' | 'subscription_profile';
  id: string;
  label: string;
  slug?: string;
  hostId?: string;
  path?: string;
  excerpt?: string;
}

export interface AgentSession {
  id: string;
  title: string;
  category: AgentSessionCategory;
  pinned: boolean;
  archived: boolean;
  unread: boolean;
  parentSessionId?: string;
  forkMessageId?: string;
  hostIds: string[];
  workflowId?: string;
  workflowRunId?: string;
  workflowNodeId?: string;
  providerId?: string;
  modelId?: string;
  setupKey?: string;
  compactedSummary?: string;
  messageCount: number;
  activeRunId?: string;
  createdAt: string;
  updatedAt: string;
}

export interface UIMessage {
  id: string;
  sessionId: string;
  seq: number;
  role: 'user' | 'assistant' | 'system';
  parts: UIMessagePart[];
  plainText: string;
  contextRefs?: AgentContextRef[];
  providerId?: string;
  modelId?: string;
  latencyMs?: number;
  compacted?: boolean;
  createdAt: string;
}

export interface AgentSessionDetail {
  session: AgentSession;
  messages: UIMessage[];
  activeRunId?: string;
}

export interface SendMessageInput {
  sessionId?: string;
  prompt: string;
  contextRefs?: AgentContextRef[];
  hostIds?: string[];
  providerId?: string;
  modelId?: string;
  category?: AgentSessionCategory;
  scenario?: 'chat' | 'patrol';
  retryFromMessageId?: string;
  interrupt?: boolean;
  sealSuspicious?: boolean;
}

export interface SendMessageAck {
  sessionId: string;
  runId: string;
  messageId: string;
}

export interface OpenSetupSessionInput {
  targetKind: 'connector' | 'probe_panel';
  targetId: string;
  mode?: 'setup' | 'rotate' | 'deploy' | 'migrate' | 'use';
  locale?: string;
}

export interface OpenSetupSessionResult {
  sessionId: string;
  created: boolean;
  resumed: boolean;
  setupKey: string;
  session: AgentSessionDetail;
}

export interface AgentExportResult {
  sessionId: string;
  format: 'md' | 'json';
  filename: string;
  content: string;
}

export type MagpieDiscoverySource =
  | 'custom'
  | 'env'
  | 'metadata'
  | 'process'
  | 'cli'
  | 'fallback';

export interface MagpieStatus {
  detected: boolean;
  endpoint: string;
  models: string[];
  latencyMs: number;
  error?: string;
  discoverySource?: MagpieDiscoverySource | string;
  version?: string;
  pid?: number;
}

/** Ad-hoc provider endpoint probe: GET {base}/models with optional auth. */
export interface ProviderModelProbeInput {
  endpoint: string;
  kind: string;
  /** Transient plaintext typed by the user; never persisted by the probe. */
  apiKey?: string;
  /** Alternative to apiKey once the provider is saved. */
  secretRef?: string;
}

export interface ProviderModelProbeResult {
  ok: boolean;
  endpoint: string;
  modelsUrl: string;
  models: string[];
  latencyMs: number;
  /** 'bearer' | 'x-api-key' | 'none' — never the credential itself. */
  authUsed: string;
  error?: string;
  /** Machine-readable failure category, e.g. 'auth_rejected'. */
  hint?: string;
}

export interface CatalogModel {
  id: string;
  providerId: string;
  name: string;
  contextLen: number;
  outputLen: number;
  toolCall: boolean;
  reasoning: boolean;
  inputCost: number;
  outputCost: number;
}

export interface CatalogProvider {
  id: string;
  name: string;
  api: string;
  models: CatalogModel[];
}

export interface ModelsDevCatalog {
  source: 'online' | 'cache' | 'seed';
  syncedAt: string;
  providerCount: number;
  modelCount: number;
  syncWarning?: string;
  providers: CatalogProvider[];
}

export interface CapabilityMeta {
  key: string;
  toolNames: string[];
  enabled: boolean;
  riskTier: string;
  manualOnly: boolean;
}

export type AgentStreamStopReason =
  | 'stop'
  | 'length'
  | 'max_tool_rounds'
  | 'tool_loop'
  | 'waiting_hitl'
  | 'awaiting_secret_input'
  | 'aborted'
  | 'error';

export interface AgentStreamEvent {
  sessionId: string;
  runId: string;
  messageId: string;
  eventType: 'start' | 'part' | 'finish' | 'error' | 'aborted';
  part?: UIMessagePart;
  providerId?: string;
  modelId?: string;
  latencyMs?: number;
  error?: string;
  stopReason?: AgentStreamStopReason | string;
  truncated?: boolean;
}

export interface AgentHITLState {
  approvalId: string;
  runId: string;
  sessionId: string;
  kind: ApprovalKind;
  status: 'pending' | 'approved' | 'rejected' | 'completed' | 'failed' | 'expired';
  summary: string;
  riskTier?: AgentRiskTier;
  riskReason?: string;
  canGrantSessionHost?: boolean;
  command?: string;
  editedCommand?: string;
  remotePath?: string;
  hostIds?: string[];
  workflowId?: string;
  flowSlug?: string;
  flowTrustDiff?: TrustDiffReport | Record<string, unknown>;
  mode?: MultiHostExecMode;
  failPolicy?: MultiHostFailPolicy;
  diffCard?: HITLApprovalCard;
  matrix?: MultiHostHostStatus[];
  connectorPreview?: ConnectorHITLPreview;
  subscriptionPreview?: SubscriptionPublishHITLPreview;
  canaryPending?: boolean;
  error?: string;
}

/** Alias for D8 approval payload shape used by Agent HITL cards & batch handlers. */
export type AgentHITLApproval = AgentHITLState;

export interface AgentContextSeed {
  nonce: number;
  hostIds: string[];
  contextRefs: AgentContextRef[];
  prompt: string;
  flowSlug?: string;
  flowRunId?: string;
  flowStepId?: string;
  startNewChat?: boolean;
  suppressSeedCard?: boolean;
}

export interface ChatTransport {
  send(input: SendMessageInput): Promise<SendMessageAck>;
  abort(runId: string): Promise<void>;
  approveHitl(
    approvalId: string,
    editedCommand?: string,
    mode?: MultiHostExecMode,
    failPolicy?: MultiHostFailPolicy,
  ): Promise<AgentHITLState>;
  approveHitlWithScope?(
    approvalId: string,
    editedCommand?: string,
    grantSessionHost?: boolean,
  ): Promise<AgentHITLState>;
  approveHitlBatch?(
    approvalIds: string[],
    grantSessionHost?: boolean,
  ): Promise<AgentHITLState[]>;
  rejectHitlBatch?(approvalIds: string[], reason?: string): Promise<AgentHITLState[]>;
  rejectHitl(approvalId: string, reason?: string): Promise<AgentHITLState>;
  retryHost(approvalId: string, hostId: string): Promise<AgentHITLState>;
  resolveSecretInput(
    sessionId: string,
    requestId: string,
    payload: ResolveSecretInputPayload,
  ): Promise<SecretPromptState>;
}
