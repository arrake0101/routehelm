/**
 * Lazy-loaded standalone browser preview runtime.
 *
 * Loaded via dynamic `import('./standalone-runtime')` ONLY when
 * `detectRuntimeMode() === 'standalone'`. In production Wails desktop and HTTP
 * server modes, this chunk is never fetched, parsed, or evaluated.
 */
import type {
  CreateFlowRequest,
  ExportFlowZipResult,
  FlowBinding,
  FlowFullDTO,
  FlowListItemDTO,
  FlowRunDetailDTO,
  FlowRunRecord,
  FlowRunStepRecord,
  FlowSchedule,
  FlowTemplateMeta,
  FlowTrust,
  ImportFlowZipRequest,
  ImportFlowZipResult,
  LocalPreflightResult,
  RunFlowRequest,
  RunFlowResponse,
  TrustDiffReport,
  UpdateFlowMetaRequest,
  WriteFlowFileRequest,
} from './flow-types';

export {
  standaloneAdoptPanelServer,
  standaloneApplyCFSMTheme,
  standaloneClearDeployCFToken,
  standaloneConnectCFServerMonitor,
  standaloneDeployCFServerMonitor,
  standaloneDeployCloudflareHub,
  standaloneDeployHostHub,
  standaloneDeployProbeToHosts,
  standaloneGetAllTelemetry,
  standaloneGetCloudflareTokenTemplate,
  standaloneGetHostTelemetry,
  standaloneGetHubStatus,
  standaloneGetProbeHubConfig,
  standaloneListCFSMThemes,
  standaloneListPanelServers,
  standalonePreviewCFSMTheme,
  standaloneReconnectHub,
  standaloneRotateHubTokens,
  standaloneSaveHubConfig,
  standaloneTestHubConnection,
  standaloneVerifyCloudflareToken,
} from './probe-standalone';

export {
  standaloneDeleteNode,
  standaloneDeleteRoutingProfile,
  standaloneDeleteSource,
  standaloneDeleteSubscriptionProfile,
  standaloneExportLocalSubscription,
  standaloneImportNodesFromText,
  standaloneInitPublishHost,
  standaloneListNodes,
  standaloneListPublishLogs,
  standaloneListRoutingProfiles,
  standaloneListSources,
  standaloneListSubscriptionProfiles,
  standalonePreviewCompile,
  standalonePublishSubscription,
  standaloneRevealPublishURL,
  standaloneRevokeSubscription,
  standaloneRotatePublishToken,
  standaloneSaveNode,
  standaloneSaveRoutingProfile,
  standaloneSaveSource,
  standaloneSaveSubscriptionProfile,
  standaloneSetHostPrimaryNode,
  standaloneSimulateRoute,
  standaloneSyncSource,
  standaloneUpdateNodeTier,
} from './subscription-standalone';

// --- Compact in-memory Flow v2 preview store (<180 LOC, browser standalone / spec ui-check ONLY) ---

interface StandaloneFlowRecord {
  dto: FlowFullDTO;
  files: Record<string, string>;
  undoSnapshot: Record<string, string> | null;
}

const FLOW_TEMPLATES_V2: FlowTemplateMeta[] = [
  {
    id: 'vps-onboarding',
    defaultSlug: 'vps-onboarding',
    name: '新主机四步上线',
    description: '采集主机环境 -> 评估 IP 与解锁 -> 检查与部署 sing-box -> 本机网卡直连测速',
    stepCount: 4,
    readOnly: false,
    effects: ['host.update_facts', 'host.update_ip_quality', 'node.upsert', 'artifact.emit'],
  },
  {
    id: 'vps-5step-onboarding',
    defaultSlug: 'vps-5step-onboarding',
    name: '新主机 5 步上线与测速交付',
    description: '基础画像 -> 隐私验 IP -> 部署 sing-box 双协议 -> 本机隔离测速入池 -> 安装轻量探针',
    stepCount: 5,
    readOnly: false,
    effects: ['host.auto_tags', 'proxy_node.register', 'probe.verify'],
  },
  {
    id: 'read-only-inspect',
    defaultSlug: 'read-only-inspect',
    name: '主机只读体检与解锁评估',
    description: '零写入采集系统画像与多源 IP 风险 / 流媒体解锁并更新主机自动标签',
    stepCount: 2,
    readOnly: true,
    effects: ['host.auto_tags'],
  },
  {
    id: 'blank',
    defaultSlug: 'custom-flow',
    name: '空白自定义流程',
    description: '从空白开始，自由添加脚本与内置步骤',
    stepCount: 0,
    readOnly: false,
    effects: [],
  },
];

function quickDigest(files: Record<string, string>): string {
  const joined = Object.keys(files).sort().map((k) => `${k}:${files[k]}`).join('\n');
  let h = 2166136261;
  for (let i = 0; i < joined.length; i++) {
    h ^= joined.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return `sha256:demo${(h >>> 0).toString(16).padStart(8, '0')}`;
}

function makeSeedFlow(slug: string, templateId: string, name?: string, description?: string): StandaloneFlowRecord {
  const now = new Date().toISOString();
  const isOnboarding4 = templateId === 'vps-onboarding';
  const isReadOnly = templateId === 'read-only-inspect';
  const isBlank = templateId === 'blank';

  const defaultName = isOnboarding4
    ? '新主机四步上线'
    : isReadOnly
      ? '主机只读体检与解锁评估'
      : isBlank
        ? '空白自定义流程'
        : '新主机 5 步上线与测速交付';

  const defaultDesc = isOnboarding4
    ? '采集主机环境 -> 评估 IP 与解锁 -> 检查与部署 sing-box -> 本机网卡直连测速'
    : isReadOnly
      ? '零写入采集主机画像与 IP 质量'
      : isBlank
        ? '从空白开始，自由添加脚本与内置步骤'
        : '5 步线性上线、双协议部署、测速入池与探针验收';

  const steps = isBlank
    ? []
    : isOnboarding4
      ? [
          { id: '01-inspect', title: '采集主机环境', kind: 'script', enabled: true, readOnly: true, scriptDir: 'scripts/01-inspect', entry: 'run.sh', effects: ['host.update_facts'] },
          { id: '02-ip-quality', title: '评估 IP 与解锁', kind: 'script', enabled: true, readOnly: true, scriptDir: 'scripts/02-ip-quality', entry: 'run.sh', effects: ['host.update_ip_quality'] },
          { id: '03-reconcile-singbox', title: '检查与部署 sing-box', kind: 'app', enabled: true, readOnly: false, uses: 'app.singbox_reconcile', onError: 'agent_rescue', effects: ['node.upsert'] },
          { id: '04-speedtest', title: '本机网卡直连测速', kind: 'app', enabled: true, readOnly: false, uses: 'app.speedtest_and_register', effects: ['node.upsert', 'artifact.emit'] },
        ]
      : isReadOnly
        ? [
            { id: '01-inspect', title: '采集主机画像', kind: 'script', enabled: true, readOnly: true, scriptDir: 'scripts/01-inspect', entry: 'run.sh', effects: ['host.auto_tags'] },
            { id: '02-ip-quality', title: '隐私模式 IP 评估', kind: 'script', enabled: true, readOnly: true, scriptDir: 'scripts/02-ip-quality', entry: 'run.sh', effects: ['host.auto_tags'] },
          ]
        : [
            { id: '01-inspect', title: '采集主机画像', kind: 'script', enabled: true, readOnly: true, scriptDir: 'scripts/01-inspect', entry: 'run.sh', effects: ['host.auto_tags'] },
            { id: '02-ip-quality', title: '隐私模式 IP 评估', kind: 'script', enabled: true, readOnly: true, scriptDir: 'scripts/02-ip-quality', entry: 'run.sh', effects: ['host.auto_tags'] },
            { id: '03-deploy-singbox', title: '部署 sing-box 双协议', kind: 'script', enabled: true, readOnly: false, scriptDir: 'scripts/03-deploy-singbox', entry: 'run.sh', onError: 'agent_rescue', effects: ['proxy_node.register'] },
            { id: '04-speedtest', title: '本机隔离测速并入池', kind: 'app', enabled: true, readOnly: false, uses: 'app.speedtest_and_register', effects: ['proxy_node.register', 'host.auto_tags'] },
            { id: '05-install-probe', title: '安装轻量探针并验收心跳', kind: 'script', enabled: true, readOnly: false, scriptDir: 'scripts/05-install-probe', entry: 'run.sh', onError: 'continue', effects: ['probe.verify', 'host.auto_tags'] },
          ];

  const finalName = name || defaultName;
  const finalDesc = description || defaultDesc;
  const files: Record<string, string> = {
    'flow.yaml': `version: 2\nname: ${finalName}\nreadOnly: ${isReadOnly}\n`,
  };
  if (!isBlank) {
    files['scripts/01-inspect/run.sh'] = '#!/usr/bin/env sh\nset -eu\nuname -a\n';
    files['scripts/02-ip-quality/run.sh'] = '#!/usr/bin/env sh\nset -eu\necho "{\\"risk\\":\\"low\\"}"\n';
  }
  if (!isBlank && !isReadOnly && !isOnboarding4) {
    files['scripts/03-deploy-singbox/run.sh'] = '#!/usr/bin/env sh\nset -eu\necho "sing-box deployed"\n';
    files['scripts/05-install-probe/run.sh'] = '#!/usr/bin/env sh\nset -eu\necho "cfsm-agent installed"\n';
  }

  const params = isOnboarding4
    ? [
        {
          name: 'reconcile_action',
          label: 'Existing sing-box policy',
          type: 'select',
          default: 'auto',
          options: ['auto', 'unattended', 'reuse', 'reinstall'],
        },
      ]
    : [];

  const digest = quickDigest(files);
  const effects = Array.from(new Set(steps.flatMap((s) => s.effects ?? [])));
  return {
    files,
    undoSnapshot: null,
    dto: {
      detail: {
        summary: {
          slug,
          name: finalName,
          description: finalDesc,
          origin: templateId ? 'template' : 'user',
          readOnly: isReadOnly,
          stepCount: steps.length,
          fileCount: Object.keys(files).length,
          codeDigest: digest,
          declaredEffects: effects,
          hasUndo: false,
          modTime: now,
          dirPath: `~/RouteHelm/flows/${slug}`,
        },
        spec: {
          version: 2,
          name: finalName,
          description: description || '',
          origin: templateId ? 'template' : 'user',
          readOnly: isReadOnly,
          params,
          steps,
        },
        rawYaml: files['flow.yaml'],
        files: Object.entries(files).map(([p, c]) => ({
          path: p,
          size: c.length,
          sha256: quickDigest({ [p]: c }),
          modTime: now,
        })),
      },
      trust: { slug, codeDigest: digest, trustedAt: now, trustedSnapshotJson: '{}' },
      trustDiff: {
        slug,
        firstTrust: false,
        trusted: true,
        readOnly: isReadOnly,
        oldDigest: digest,
        newDigest: digest,
        declaredEffects: effects,
        changedFiles: [],
        summary: 'Trusted code digest matches disk',
      },
      binding: {
        slug,
        mode: 'static',
        hostIds: ['jp-tokyo-01'],
        selector: null,
        params: isOnboarding4 ? { reconcile_action: 'auto' } : {},
        canaryFirst: false,
        updatedAt: now,
      },
      schedules: [],
      runs: [],
    },
  };
}

const standaloneFlows = new Map<string, StandaloneFlowRecord>([
  ['vps-onboarding', makeSeedFlow('vps-onboarding', 'vps-onboarding')],
  ['vps-5step-onboarding', makeSeedFlow('vps-5step-onboarding', 'vps-5step-onboarding')],
]);
const standaloneRunDetails = new Map<string, FlowRunDetailDTO>();

function toListItem(rec: StandaloneFlowRecord): FlowListItemDTO {
  const { summary } = rec.dto.detail;
  const trusted = Boolean(rec.dto.trust && rec.dto.trust.codeDigest === summary.codeDigest);
  return {
    ...summary,
    trusted,
    trustedDigest: rec.dto.trust?.codeDigest,
    trustedAt: rec.dto.trust?.trustedAt,
    binding: rec.dto.binding,
    schedules: rec.dto.schedules,
    lastRun: rec.dto.runs[0] ?? null,
  };
}

export function standaloneFlowListTemplates(): FlowTemplateMeta[] {
  return JSON.parse(JSON.stringify(FLOW_TEMPLATES_V2)) as FlowTemplateMeta[];
}

export function standaloneFlowCheckLocalPreflight(): LocalPreflightResult {
  return { available: true, os: 'windows', bashPath: 'C:/Program Files/Git/bin/bash.exe', message: 'Local bash runtime ready' };
}

export function standaloneFlowListFlows(): FlowListItemDTO[] {
  return Array.from(standaloneFlows.values()).map((r) => JSON.parse(JSON.stringify(toListItem(r))) as FlowListItemDTO);
}

export function standaloneFlowGetFlow(slug: string): FlowFullDTO {
  const rec = standaloneFlows.get(slug);
  if (!rec) throw new Error(`Flow not found: ${slug}`);
  return JSON.parse(JSON.stringify(rec.dto)) as FlowFullDTO;
}

export function standaloneFlowCreateFlow(req: CreateFlowRequest): FlowFullDTO {
  const slug = (req.slug || req.templateId || `flow-${Date.now().toString(36)}`).trim().toLowerCase().replace(/[^a-z0-9-_]/g, '-');
  if (standaloneFlows.has(slug) && !req.overwrite) throw new Error(`Flow already exists: ${slug}`);
  const rec = makeSeedFlow(slug, req.templateId || '', req.name, req.description);
  if (req.rawYaml) rec.files['flow.yaml'] = req.rawYaml;
  if (req.files) Object.assign(rec.files, req.files);
  standaloneFlows.set(slug, rec);
  return standaloneFlowGetFlow(slug);
}

export function standaloneFlowUpdateMeta(req: UpdateFlowMetaRequest): FlowFullDTO {
  const rec = standaloneFlows.get(req.slug);
  if (!rec) throw new Error(`Flow not found: ${req.slug}`);
  if (req.recordUndo) {
    rec.undoSnapshot = { ...rec.files };
    rec.dto.detail.summary.hasUndo = true;
  }
  if (req.patch.name) {
    rec.dto.detail.summary.name = req.patch.name;
    rec.dto.detail.spec.name = req.patch.name;
  }
  if (req.patch.description !== undefined && req.patch.description !== null) {
    rec.dto.detail.summary.description = req.patch.description;
    rec.dto.detail.spec.description = req.patch.description;
  }
  if (req.patch.stepPatches?.length) {
    for (const sp of req.patch.stepPatches) {
      const target = rec.dto.detail.spec.steps.find((s) => s.id === sp.id);
      if (!target) continue;
      if (sp.title !== undefined && sp.title !== null) target.title = sp.title;
      if (sp.enabled !== undefined && sp.enabled !== null) target.enabled = sp.enabled;
      if (sp.onError !== undefined && sp.onError !== null) target.onError = sp.onError;
      if (sp.when !== undefined && sp.when !== null) target.when = sp.when;
      if (sp.params) target.params = sp.replaceParams ? { ...sp.params } : { ...(target.params ?? {}), ...sp.params };
    }
  }
  if (req.patch.addSteps?.length) rec.dto.detail.spec.steps.push(...req.patch.addSteps);
  if (req.patch.removeSteps?.length) {
    const rm = new Set(req.patch.removeSteps);
    rec.dto.detail.spec.steps = rec.dto.detail.spec.steps.filter((s) => !rm.has(s.id));
  }
  rec.dto.detail.summary.stepCount = rec.dto.detail.spec.steps.length;
  rec.dto.detail.summary.modTime = new Date().toISOString();
  return standaloneFlowGetFlow(req.slug);
}

export function standaloneFlowDelete(slug: string): void {
  standaloneFlows.delete(slug);
}

export function standaloneFlowReadFile(slug: string, relPath: string): string {
  const rec = standaloneFlows.get(slug);
  if (!rec || !(relPath in rec.files)) throw new Error(`File not found: ${slug}/${relPath}`);
  return rec.files[relPath];
}

export function standaloneFlowWriteFile(req: WriteFlowFileRequest): FlowFullDTO {
  const rec = standaloneFlows.get(req.slug);
  if (!rec) throw new Error(`Flow not found: ${req.slug}`);
  if (req.recordUndo) {
    rec.undoSnapshot = { ...rec.files };
    rec.dto.detail.summary.hasUndo = true;
  }
  rec.files[req.relPath] = req.content;
  if (req.relPath === 'flow.yaml') rec.dto.detail.rawYaml = req.content;
  const now = new Date().toISOString();
  const nextDigest = quickDigest(rec.files);
  rec.dto.detail.summary.codeDigest = nextDigest;
  rec.dto.detail.summary.fileCount = Object.keys(rec.files).length;
  rec.dto.detail.summary.modTime = now;
  rec.dto.detail.files = Object.entries(rec.files).map(([p, c]) => ({ path: p, size: c.length, sha256: quickDigest({ [p]: c }), modTime: now }));
  const trusted = Boolean(rec.dto.trust && rec.dto.trust.codeDigest === nextDigest);
  rec.dto.trustDiff = { ...rec.dto.trustDiff, trusted, newDigest: nextDigest, changedFiles: trusted ? [] : [{ path: req.relPath, status: 'modified', lines: [{ kind: 'add', newLine: 1, text: req.content.slice(0, 120) }] }] };
  return standaloneFlowGetFlow(req.slug);
}

export function standaloneFlowUndoLastAIChange(slug: string): FlowFullDTO {
  const rec = standaloneFlows.get(slug);
  if (!rec || !rec.undoSnapshot) throw new Error('No AI change to undo');
  rec.files = { ...rec.undoSnapshot };
  rec.undoSnapshot = null;
  rec.dto.detail.summary.hasUndo = false;
  rec.dto.detail.summary.codeDigest = quickDigest(rec.files);
  return standaloneFlowGetFlow(slug);
}

export function standaloneFlowOpenDir(slug: string): string {
  return standaloneFlows.get(slug)?.dto.detail.summary.dirPath ?? `~/RouteHelm/flows/${slug}`;
}

export function standaloneFlowImportZip(req: ImportFlowZipRequest): ImportFlowZipResult {
  const slug = req.targetSlug || `imported-${Date.now().toString(36)}`;
  const preview = { suggestedSlug: slug, name: slug, description: 'Imported Flow v2 archive', stepCount: 2, fileCount: 3, totalBytes: (req.zipBase64?.length ?? 256), codeDigest: 'sha256:demoimport', readOnly: false, declaredEffects: ['host.auto_tags'], files: ['flow.yaml', 'scripts/01-inspect/run.sh'] };
  if (req.inspectOnly) return { preview, flow: null };
  return { preview, flow: standaloneFlowCreateFlow({ slug, name: slug, templateId: 'read-only-inspect', overwrite: req.overwrite }) };
}

export function standaloneFlowExportZip(slug: string): ExportFlowZipResult {
  const rec = standaloneFlows.get(slug);
  if (!rec) throw new Error(`Flow not found: ${slug}`);
  const b64 = typeof btoa === 'function' ? btoa(unescape(encodeURIComponent(JSON.stringify(rec.files)))) : '';
  return { slug, filename: `${slug}.rhflow.zip`, zipBase64: b64, sizeBytes: b64.length };
}

export function standaloneFlowUpdateBinding(binding: FlowBinding): FlowBinding {
  const rec = standaloneFlows.get(binding.slug);
  if (!rec) throw new Error(`Flow not found: ${binding.slug}`);
  const next: FlowBinding = { ...binding, hostIds: [...(binding.hostIds ?? [])], updatedAt: new Date().toISOString() };
  rec.dto.binding = next;
  return JSON.parse(JSON.stringify(next)) as FlowBinding;
}

export function standaloneFlowUpdateSchedule(sched: FlowSchedule): FlowSchedule {
  const rec = standaloneFlows.get(sched.slug);
  if (!rec) throw new Error(`Flow not found: ${sched.slug}`);
  const next: FlowSchedule = { ...sched, id: sched.id || `fsc_${Date.now().toString(36)}`, updatedAt: new Date().toISOString() };
  rec.dto.schedules = [next, ...rec.dto.schedules.filter((s) => s.id !== next.id)];
  return JSON.parse(JSON.stringify(next)) as FlowSchedule;
}

export function standaloneFlowDeleteSchedule(id: string): void {
  for (const rec of standaloneFlows.values()) {
    rec.dto.schedules = rec.dto.schedules.filter((s) => s.id !== id);
  }
}

export function standaloneFlowGetTrustDiff(slug: string): TrustDiffReport {
  return standaloneFlowGetFlow(slug).trustDiff;
}

export function standaloneFlowTrust(slug: string, expectedDigest: string): FlowTrust {
  const rec = standaloneFlows.get(slug);
  if (!rec) throw new Error(`Flow not found: ${slug}`);
  const digest = rec.dto.detail.summary.codeDigest;
  if (expectedDigest && expectedDigest !== digest) throw new Error('Code digest changed since review');
  const trustMode = rec.dto.trust?.trustMode || 'digest';
  const trust: FlowTrust = {
    slug,
    codeDigest: digest,
    trustedAt: new Date().toISOString(),
    trustedSnapshotJson: '{}',
    trustMode,
    trustedBy: 'user',
    lastAppDigest: digest,
    lastAppActor: 'user',
    importReviewed: true,
  };
  rec.dto.trust = trust;
  rec.dto.trustDiff = {
    ...rec.dto.trustDiff,
    trusted: true,
    firstTrust: false,
    oldDigest: digest,
    newDigest: digest,
    changedFiles: [],
    riskTier: 'L0',
    escalationReasons: [],
    trustMode,
    trustedBy: 'user',
    importUnreviewed: false,
    externalDrift: false,
  };
  return trust;
}

export function standaloneFlowSetTrustMode(slug: string, mode: string): FlowTrust {
  const rec = standaloneFlows.get(slug);
  if (!rec) throw new Error(`Flow not found: ${slug}`);
  const cleanMode = mode === 'agent_managed' ? 'agent_managed' : 'digest';
  const prev = rec.dto.trust;
  const trust: FlowTrust = {
    slug,
    codeDigest: prev?.codeDigest ?? '',
    trustedAt: prev?.trustedAt ?? '',
    trustedSnapshotJson: prev?.trustedSnapshotJson ?? '{}',
    trustMode: cleanMode,
    trustedBy: prev?.trustedBy ?? 'user',
    lastAppDigest: prev?.lastAppDigest ?? rec.dto.detail.summary.codeDigest,
    lastAppActor: prev?.lastAppActor ?? 'user',
    importReviewed: prev?.importReviewed ?? true,
  };
  rec.dto.trust = trust;
  rec.dto.trustDiff = { ...rec.dto.trustDiff, trustMode: cleanMode };
  return trust;
}

function makeDemoStepSummary(stepId: string, fallbackTitle: string): string {
  switch (stepId) {
    case '01-inspect':
      return 'Debian 12 · x86_64 · 2 vCPU / 2 GiB · BBR';
    case '02-ip-quality':
      return '原生 ISP · 风险 8/100 · ChatGPT / Netflix 解锁';
    case '03-reconcile-singbox':
      return '已复用现有 sing-box 1.14.2 (:24443 / :24444)';
    case '03-deploy-singbox':
      return '已部署 sing-box 1.14.3 (:24443 / :24444)';
    case '04-speedtest':
      return 'VLESS :24443 最快 · 486 Mbps / 38 ms';
    case '05-install-probe':
      return '探针已就绪 · 实时心跳正常';
    default:
      return fallbackTitle;
  }
}

function makeDemoStepDurationMs(stepId: string): number {
  switch (stepId) {
    case '01-inspect':
      return 240;
    case '02-ip-quality':
      return 780;
    case '03-reconcile-singbox':
      return 320;
    case '04-speedtest':
      return 1840;
    default:
      return 210;
  }
}

function makeDemoStepOutput(stepId: string, hostId: string): Record<string, unknown> {
  if (stepId === '01-inspect') {
    return {
      os: 'Debian GNU/Linux 12',
      arch: 'x86_64',
      serviceManager: 'systemd',
      bbrStatus: 'bbr',
      publicIp: hostId === 'sg-bgp-02' ? '198.51.100.24' : '203.0.113.42',
    };
  }
  if (stepId === '02-ip-quality') {
    return {
      asn: 'AS20473 Native ISP',
      fraudScore: 8,
      riskLevel: 'low',
    };
  }
  if (stepId === '03-reconcile-singbox') {
    return {
      reconcileState: 'reused',
      reusedExisting: true,
      version: '1.14.2',
      configPath: '/etc/sing-box/config.json',
      protocolSummary: 'VLESS+Reality (:24443), AnyTLS (:24444)',
    };
  }
  if (stepId === '03-deploy-singbox') {
    return {
      reconcileState: 'provisioned',
      version: '1.14.3',
      configPath: '/etc/sing-box/config.json',
      protocolSummary: 'VLESS+Reality (:24443), AnyTLS (:24444)',
    };
  }
  if (stepId === '04-speedtest') {
    return {
      recommendedProto: 'vless-reality',
      protocols: [
        {
          protocol: 'vless-reality',
          port: 24443,
          reachable: true,
          ttfbMs: 38,
          singleMbps: 242,
          multiMbps: 486,
          recommended: true,
        },
        {
          protocol: 'anytls-reality',
          port: 24444,
          reachable: true,
          ttfbMs: 44,
          singleMbps: 215,
          multiMbps: 412,
          recommended: false,
        },
      ],
    };
  }
  return {};
}

export function standaloneFlowRun(req: RunFlowRequest): RunFlowResponse {
  const rec = standaloneFlows.get(req.slug);
  if (!rec) throw new Error(`Flow not found: ${req.slug}`);
  if (req.trustCodeDigest) standaloneFlowTrust(req.slug, req.trustCodeDigest);
  const now = new Date().toISOString();
  const runId = `flr_${Date.now().toString(36)}`;
  const hostIds = req.hostIdsOverride?.length
    ? req.hostIdsOverride
    : (rec.dto.binding?.hostIds ?? ['jp-tokyo-01']);

  const enabledSteps = rec.dto.detail.spec.steps.filter((s) => s.enabled !== false);
  let priorDefs: typeof enabledSteps = [];
  let stepsToRun: typeof enabledSteps = enabledSteps;
  if (req.onlyStepId) {
    const idx = enabledSteps.findIndex((s) => s.id === req.onlyStepId);
    priorDefs = idx > 0 ? enabledSteps.slice(0, idx) : [];
    stepsToRun = idx >= 0 ? [enabledSteps[idx]] : [];
  } else if (req.startFromStepId) {
    const idx = enabledSteps.findIndex((s) => s.id === req.startFromStepId);
    priorDefs = idx > 0 ? enabledSteps.slice(0, idx) : [];
    stepsToRun = idx >= 0 ? enabledSteps.slice(idx) : enabledSteps;
  }

  const run: FlowRunRecord = {
    id: runId,
    slug: req.slug,
    flowName: rec.dto.detail.summary.name,
    triggerSource: req.triggerSource || 'manual',
    status: 'succeeded',
    codeDigest: rec.dto.detail.summary.codeDigest,
    hostIds,
    summary: `${hostIds.length}/${hostIds.length} succeeded`,
    startedAt: now,
    finishedAt: now,
    createdAt: now,
  };
  const allSteps: FlowRunStepRecord[] = [];
  const hosts: Record<
    string,
    {
      hostId: string;
      status: string;
      priorSteps: FlowRunStepRecord[];
      hostFacts: Record<string, unknown>;
      steps: FlowRunStepRecord[];
    }
  > = {};
  for (const hid of hostIds) {
    const priorSteps: FlowRunStepRecord[] = priorDefs.map((s, i) => ({
      runId: `${runId}-prior`,
      slug: req.slug,
      hostId: hid,
      stepId: s.id,
      stepIndex: i,
      kind: s.kind,
      status: 'succeeded',
      summary: makeDemoStepSummary(s.id, s.title || s.id),
      output: makeDemoStepOutput(s.id, hid),
      durationMs: makeDemoStepDurationMs(s.id),
      startedAt: now,
      finishedAt: now,
    }));
    const hSteps: FlowRunStepRecord[] = stepsToRun.map((s, i) => ({
      runId,
      slug: req.slug,
      hostId: hid,
      stepId: s.id,
      stepIndex: priorDefs.length + i,
      kind: s.kind,
      status: 'succeeded',
      summary: makeDemoStepSummary(s.id, s.title || s.id),
      output: makeDemoStepOutput(s.id, hid),
      durationMs: makeDemoStepDurationMs(s.id),
      startedAt: now,
      finishedAt: now,
    }));
    hosts[hid] = {
      hostId: hid,
      status: 'succeeded',
      priorSteps,
      hostFacts: makeDemoStepOutput('01-inspect', hid),
      steps: hSteps,
    };
    allSteps.push(...hSteps);
  }
  rec.dto.runs = [run, ...rec.dto.runs];
  standaloneRunDetails.set(runId, { run, steps: allSteps });
  return {
    result: {
      run,
      hosts,
      aggregate: [],
      artifacts: [],
      reusedPrior: Boolean(req.onlyStepId || req.startFromStepId || priorDefs.length > 0),
    },
  };
}

export function standaloneFlowListRuns(slug: string, limit = 30): FlowRunRecord[] {
  return (standaloneFlows.get(slug)?.dto.runs ?? []).slice(0, limit);
}

export function standaloneFlowGetRunDetail(runId: string): FlowRunDetailDTO {
  const det = standaloneRunDetails.get(runId);
  if (!det) throw new Error(`Flow run not found: ${runId}`);
  return JSON.parse(JSON.stringify(det)) as FlowRunDetailDTO;
}

export function standaloneFlowListHostRuns(hostId: string, limit = 30): FlowRunRecord[] {
  const out: FlowRunRecord[] = [];
  for (const rec of standaloneFlows.values()) {
    for (const r of rec.dto.runs) {
      if (r.hostIds.includes(hostId)) out.push(r);
    }
  }
  return out.slice(0, limit);
}
