export type WorkflowExecMode = 'parallel' | 'serial' | 'canary';
export type WorkflowFailPolicy = 'stop_on_error' | 'continue_on_error';
export type WorkflowCategory = 'trigger' | 'scope' | 'inspect' | 'gate' | 'action' | 'agent';
export type WorkflowRiskBadge = 'trigger' | 'scope' | 'read-only' | 'gate' | 'remote-write' | 'ai';

export interface BlockParamField {
  key: string;
  labelZh: string;
  labelEn: string;
  kind: 'text' | 'number' | 'boolean' | 'select' | 'expr' | 'textarea' | string;
  options?: string[];
  placeholder?: string;
}

export interface BlockMeta {
  type: string;
  code: string;
  category: WorkflowCategory;
  riskBadge: WorkflowRiskBadge;
  titleZh: string;
  titleEn: string;
  summaryZh: string;
  summaryEn: string;
  isSubVariant: boolean;
  variantOf?: string;
  ports: string[];
  zeroWrite: boolean;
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

export interface WorkflowNode {
  id: string;
  blockType: string;
  title: string;
  posX: number;
  posY: number;
  ruleSummary?: string;
  params?: Record<string, unknown>;
  policy?: ExecPolicy;
}

export interface WorkflowEdge {
  id: string;
  fromNodeId: string;
  fromPort: string;
  toNodeId: string;
  label?: string;
}

export interface WorkflowDefinition {
  id: string;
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
  hostIds?: string[];
  mode?: string;
  failPolicy?: string;
  triggerSource?: string;
  triggerPayload?: Record<string, unknown>;
  definition?: WorkflowDefinition;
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
  refundEvidence?: {
    hostId: string;
    hostName: string;
    locale: string;
    zeroWrite: boolean;
    mutatingOps: number;
    header: string;
    summary: string;
    plainText: string;
    isPureAscii: boolean;
  };
  startedAt?: string;
  finishedAt?: string;
}

export interface RunDetail {
  id: string;
  workflowId: string;
  workflowName: string;
  triggerSource: string;
  mode: string;
  failPolicy: string;
  status: string;
  hostIds: string[];
  canaryHostId?: string;
  pendingHitlId?: string;
  pendingNodeId?: string;
  definitionSnapshot: WorkflowDefinition;
  hostStates: Record<string, HostRunState>;
  steps: StepLogDTO[];
  refundEvidence?: Record<string, HostRunState['refundEvidence']>;
  summary: string;
  zeroTokens: boolean;
  startedAt: string;
  finishedAt: string;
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
