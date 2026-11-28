import type { HITLApprovalCard } from './settings-schema';

export type AgentSessionCategory = 'manual' | 'cron_report' | 'auto_diag' | 'multihost';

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

export interface UIMessagePart {
  type: 'text' | 'reasoning' | 'tool-call' | 'tool-result' | 'approval-request' | 'data-progress';
  text?: string;
  toolCallId?: string;
  toolName?: string;
  args?: Record<string, unknown>;
  result?: unknown;
  status?: 'running' | 'ok' | 'error';
  durationMs?: number;
  readOnly?: boolean;

  approvalId?: string;
  approvalKind?: 'settings_patch' | 'ssh_exec' | 'sftp_transfer' | 'workflow_multihost' | 'workflow_rescue';
  summary?: string;
  risk?: 'high';
  approvalStatus?: 'pending' | 'approved' | 'rejected' | 'completed';
  command?: string;
  editedCommand?: string;
  remotePath?: string;
  hostIds?: string[];
  mode?: MultiHostExecMode;
  failPolicy?: MultiHostFailPolicy;
  diffCard?: HITLApprovalCard;
  matrix?: MultiHostHostStatus[];

  label?: string;
  completed?: number;
  total?: number;
  hostStatus?: MultiHostHostStatus;
}

export interface AgentContextRef {
  type: 'host' | 'file' | 'logs' | 'settings' | 'workflow';
  id: string;
  label: string;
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
  compactedSummary?: string;
  messageCount: number;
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
}

export interface SendMessageAck {
  sessionId: string;
  runId: string;
  messageId: string;
}

export interface AgentExportResult {
  sessionId: string;
  format: 'md' | 'json';
  filename: string;
  content: string;
}

export interface MagpieStatus {
  detected: boolean;
  endpoint: string;
  models: string[];
  latencyMs: number;
  error?: string;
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
}

export interface AgentHITLState {
  approvalId: string;
  runId: string;
  sessionId: string;
  kind: 'settings_patch' | 'ssh_exec' | 'sftp_transfer' | 'workflow_multihost' | 'workflow_rescue';
  status: 'pending' | 'approved' | 'rejected' | 'completed';
  summary: string;
  command?: string;
  editedCommand?: string;
  remotePath?: string;
  hostIds?: string[];
  mode?: MultiHostExecMode;
  failPolicy?: MultiHostFailPolicy;
  diffCard?: HITLApprovalCard;
  matrix?: MultiHostHostStatus[];
  canaryPending?: boolean;
  error?: string;
}

export interface AgentContextSeed {
  nonce: number;
  hostIds: string[];
  contextRefs: AgentContextRef[];
  prompt: string;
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
  rejectHitl(approvalId: string, reason?: string): Promise<AgentHITLState>;
  retryHost(approvalId: string, hostId: string): Promise<AgentHITLState>;
}
