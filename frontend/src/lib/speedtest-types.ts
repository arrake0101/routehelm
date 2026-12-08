export type SpeedtestMode = 'single' | 'multi';
export type SpeedtestTargetGroup = 'cloudflare' | 'cachefly' | 'custom';
export type SpeedtestSubTabId = 'live' | 'schedules' | 'logs';
export type RouteTraceViewMode = 'dual' | 'return' | 'outbound';

export interface SpeedtestQueueItemDTO {
  jobId: string;
  toolCallId?: string;
  nodeId: string;
  nodeName: string;
  hostId?: string;
  protocol: string;
  triggerSource: string;
  mode: SpeedtestMode | string;
  targetGroup: SpeedtestTargetGroup | string;
  uploadEnabled: boolean;
  status: 'running' | 'queued' | string;
  enqueuedAt: string;
}

export interface SpeedtestQueueStateDTO {
  running: boolean;
  active?: SpeedtestQueueItemDTO | null;
  queued: SpeedtestQueueItemDTO[];
}

export interface SpeedtestV2Progress {
  jobId: string;
  toolCallId?: string;
  nodeId: string;
  nodeName: string;
  hostId?: string;
  protocol: string;
  chainSummary?: string;
  triggerSource: string;
  mode: SpeedtestMode | string;
  targetGroup: SpeedtestTargetGroup | string;
  uploadEnabled: boolean;
  phase: 'starting' | 'ping' | 'download' | 'upload' | 'done' | 'error' | 'cancelled' | string;
  progressPct: number;
  physicalNic?: string;
  physicalIp?: string;
  idleRttMs: number;
  jitterMs: number;
  lossPct: number;
  coldTtfbMs: number;
  warmTtfbMs: number;
  sustainedDownMbps: number;
  loadedDownRttMs: number;
  sustainedUpMbps: number;
  loadedUpRttMs: number;
  bytesUsed: number;
  durationMs: number;
  pings?: number[];
  downTrend?: number[];
  upTrend?: number[];
  earlyStopped?: boolean;
  error?: string;
}

export interface EnqueueSpeedtestsRequest {
  nodeIds: string[];
  mode?: SpeedtestMode;
  targetGroup?: SpeedtestTargetGroup;
  customProbeUrl?: string;
  uploadEnabled?: boolean;
  triggerSource?: string;
  quotaBreakPct?: number;
}

export interface RunSpeedtestRequest {
  nodeId: string;
  mode?: SpeedtestMode;
  targetGroup?: SpeedtestTargetGroup;
  customProbeUrl?: string;
  uploadEnabled?: boolean;
  triggerSource?: string;
  toolCallId?: string;
  quotaBreakPct?: number;
}

export interface SpeedtestRunFilter {
  nodeId?: string;
  hostId?: string;
  sourceType?: string;
  mode?: string;
  triggerSource?: string;
  limit?: number;
}

export interface SpeedtestRunDTO {
  id: string;
  jobId?: string;
  nodeId: string;
  nodeName: string;
  hostId?: string;
  sourceType: string;
  protocol: string;
  chainSummary?: string;
  triggerSource: string;
  mode: SpeedtestMode | string;
  targetGroup: SpeedtestTargetGroup | string;
  uploadEnabled: boolean;
  physicalNic?: string;
  physicalIp?: string;
  reachable: boolean;
  skippedQuota?: boolean;
  idleRttMs: number;
  jitterMs: number;
  lossPct: number;
  coldTtfbMs: number;
  warmTtfbMs: number;
  sustainedDownMbps: number;
  loadedDownRttMs: number;
  bufferbloatDownMs: number;
  sustainedUpMbps: number;
  loadedUpRttMs: number;
  bufferbloatUpMs: number;
  bytesUsed: number;
  durationMs: number;
  pings: number[];
  downTrend: number[];
  upTrend: number[];
  error?: string;
  createdAt: string;
}

export interface SpeedtestAnalyticsDTO {
  nodeId?: string;
  hostId?: string;
  totalRuns: number;
  reachableRuns: number;
  daytimeRuns: number;
  daytimeAvgMbps: number;
  eveningPeakRuns: number;
  eveningPeakAvgMbps: number;
  eveningDropPct: number;
  medianIdleRttMs: number;
  avgBufferbloatMs: number;
  totalBytesUsed: number;
}

export interface SpeedtestScheduleDTO {
  id: string;
  slug: string;
  name: string;
  cronExpr: string;
  enabled: boolean;
  scopeMode: 'nodes' | 'hosts' | 'all_self_hosted' | string;
  nodeIds: string[];
  hostIds: string[];
  mode: SpeedtestMode | string;
  targetGroup: SpeedtestTargetGroup | string;
  uploadEnabled: boolean;
  quotaBreakPct: number;
  lastRunAt?: string;
  nextRunAt?: string;
  updatedAt?: string;
}

export interface SaveSpeedtestScheduleInput {
  id?: string;
  name: string;
  cronExpr: string;
  enabled: boolean;
  scopeMode?: 'nodes' | 'hosts' | 'all_self_hosted' | string;
  nodeIds?: string[];
  hostIds?: string[];
  mode?: SpeedtestMode | string;
  targetGroup?: SpeedtestTargetGroup | string;
  uploadEnabled?: boolean;
  quotaBreakPct?: number;
}

export interface RouteHopDTO {
  hop: number;
  ip: string;
  maskedIp: string;
  rttMs: number;
  minRttMs?: number;
  maxRttMs?: number;
  lossPct: number;
  asn?: string;
  backbone: string;
  backboneLabel: string;
  tier: 'premium' | 'standard' | 'congested' | 'local' | 'timeout' | string;
  icmpRateLimited: boolean;
  realBottleneck: boolean;
}

export interface RouteTargetDTO {
  targetType: 'host' | 'node' | string;
  targetId: string;
  name: string;
  address: string;
  port: number;
  region?: string;
  provider?: string;
  sourceCategory: 'self_hosted' | 'bare_host' | 'external_node' | string;
  hostId?: string;
  nodeId?: string;
  protocol?: string;
  chainSummary?: string;
  isBareHost: boolean;
  canReturn: boolean;
  nodeCount: number;
  lastOutboundGrade?: string;
  lastReturnGrade?: string;
  lastDirectRttMs: number;
  lastTestedAt?: string;
}

export type RouteProbeSource =
  | 'auto_public'
  | 'cm_public'
  | 'ct_public'
  | 'cu_public'
  | 'local_nic';

export interface RunRouteTraceInput {
  targetType?: 'host' | 'node' | string;
  targetId: string;
  probeSource?: RouteProbeSource | string;
  outboundOnly?: boolean;
  returnOnly?: boolean;
  toolCallId?: string;
}

export interface RouteTraceProgress {
  runId: string;
  toolCallId?: string;
  targetType: string;
  targetId: string;
  targetName: string;
  targetAddress: string;
  hostId?: string;
  phase: 'starting' | 'outbound' | 'return' | 'done' | 'error' | string;
  progressPct: number;
  canReturn: boolean;
  outboundGrade?: string;
  returnGrade?: string;
  outboundHops?: RouteHopDTO[];
  returnHops?: RouteHopDTO[];
  detourAnomaly?: string;
  summary?: string;
  directRttMs: number;
  error?: string;
}

export interface RouteTraceRunDTO {
  id: string;
  targetType: string;
  targetId: string;
  targetName: string;
  targetAddress: string;
  hostId?: string;
  physicalNic?: string;
  canReturn: boolean;
  outboundGrade: string;
  returnGrade: string;
  outboundHops: RouteHopDTO[];
  returnHops: RouteHopDTO[];
  detourAnomaly?: string;
  summary: string;
  directRttMs: number;
  error?: string;
  createdAt: string;
}
