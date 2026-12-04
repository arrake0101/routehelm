import {
  ActivityIcon,
  CheckCircle2Icon,
  GlobeIcon,
  Loader2,
  PlayIcon,
  RadarIcon,
  ShieldCheckIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import {
  Badge,
  Button,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import {
  DEFAULT_CONNECTIVITY_TARGETS,
  isPureAscii,
  safeMonoAscii,
  tFallback,
  type ConnectivityCheckResult,
  type ProxyRuntimeStatus,
  type STUNCheckResult,
} from '@/lib/proxy-types';
import type { RouteQueryType, SimulateRouteInput, SimulateRouteResult } from '@/lib/subscription-types';

export interface ProxyToolsViewProps {
  locale: string;
  status: ProxyRuntimeStatus;
  routingProfileId?: string;
  onRunConnectivityChecks: () => Promise<ConnectivityCheckResult[]>;
  onRunStunTest?: (server?: string) => Promise<STUNCheckResult>;
  onSimulateRoute?: (input: SimulateRouteInput) => Promise<SimulateRouteResult>;
}

const CARD_CLS =
  'flex min-w-0 flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[var(--rh-shadow-card)]';

export function ProxyToolsView({
  locale,
  status,
  routingProfileId,
  onRunConnectivityChecks,
  onRunStunTest,
  onSimulateRoute,
}: ProxyToolsViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState('');
  const [checks, setChecks] = useState<ConnectivityCheckResult[]>(() =>
    DEFAULT_CONNECTIVITY_TARGETS.map((item) => ({
      target: item.target,
      url: item.url,
      reachable: false,
      latencyMs: 0,
    })),
  );
  const [hasChecked, setHasChecked] = useState(false);

  const [stunServer, setStunServer] = useState('stun.l.google.com:19302');
  const [stunRunning, setStunRunning] = useState(false);
  const [stunResult, setStunResult] = useState<STUNCheckResult | null>(null);
  const [stunError, setStunError] = useState('');

  const [simTarget, setSimTarget] = useState('api.anthropic.com');
  const [simQueryType, setSimQueryType] = useState<RouteQueryType>('A');
  const [simRunning, setSimRunning] = useState(false);
  const [simResult, setSimResult] = useState<SimulateRouteResult | null>(null);
  const [simError, setSimError] = useState('');

  const handleRunChecks = async () => {
    setChecking(true);
    setCheckError('');
    try {
      const results = await onRunConnectivityChecks();
      setChecks(results);
      setHasChecked(true);
    } catch (err) {
      setCheckError(err instanceof Error ? err.message : String(err));
    } finally {
      setChecking(false);
    }
  };

  const handleRunStun = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!onRunStunTest) return;
    setStunError('');
    setStunRunning(true);
    try {
      const res = await onRunStunTest(stunServer.trim() || undefined);
      setStunResult(res);
    } catch (err) {
      setStunError(err instanceof Error ? err.message : String(err));
    } finally {
      setStunRunning(false);
    }
  };

  const handleSimulate = async (e: React.FormEvent) => {
    e.preventDefault();
    const target = simTarget.trim();
    if (!target || !onSimulateRoute) return;
    setSimError('');
    setSimRunning(true);
    try {
      const res = await onSimulateRoute({
        routingProfileId: routingProfileId || 'rp_official_tiered',
        target,
        queryType: simQueryType,
      });
      setSimResult(res);
    } catch (err) {
      setSimError(err instanceof Error ? err.message : String(err));
    } finally {
      setSimRunning(false);
    }
  };

  return (
    <section
      className="flex min-w-0 flex-col gap-5"
      aria-label={t('proxy.tools.aria', '网络诊断与防自环工具', 'Network Diagnostics & Anti-Loop Tools')}
      data-testid="proxy-view-tools"
    >
      {/* Section 1: Network Diagnostics (SFW-aligned) */}
      <div className="flex min-w-0 flex-col gap-3" data-testid="proxy-tools-section-network">
        <h3 className="m-0 px-0.5 text-[12px] font-semibold tracking-wide text-[var(--rh-text-muted)] uppercase">
          {t('proxy.tools.sectionNetwork', '网络诊断', 'Network Diagnostics')}
        </h3>

        {/* Card 1A: Connectivity Quick-Check */}
        <div className={CARD_CLS} data-testid="proxy-tools-connectivity">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <ActivityIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
              <span>{t('proxy.tools.connectivity', '连通性检测', 'Connectivity Check')}</span>
            </span>
            <Button
              size="xs"
              variant="primary"
              disabled={checking}
              data-testid="proxy-tools-check-btn"
              onClick={() => void handleRunChecks()}
            >
              {checking ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <PlayIcon className="h-3 w-3" />
              )}
              <span>{t('proxy.tools.startCheck', '开始检测', 'Run Check')}</span>
            </Button>
          </div>

          {checkError && (
            <div className="text-[12px] text-[var(--rh-danger)]" data-testid="proxy-tools-check-error">
              {checkError}
            </div>
          )}

          <div className="grid grid-cols-1 gap-2 @[540px]:grid-cols-2">
            {checks.map((item) => (
              <div
                key={item.target}
                data-testid={`proxy-check-${item.target.toLowerCase()}`}
                className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12.5px]"
              >
                <div className="flex min-w-0 items-center gap-2">
                  {!hasChecked ? (
                    <span className="inline-block h-2 w-2 shrink-0 rounded-full bg-[var(--rh-text-muted)]/40" />
                  ) : item.reachable ? (
                    <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
                  ) : (
                    <XCircleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" />
                  )}
                  <span className="truncate font-medium text-[var(--rh-text-primary)]">
                    {item.target}
                  </span>
                </div>
                <span
                  className={
                    !hasChecked
                      ? 'mono text-[12px] text-[var(--rh-text-muted)]'
                      : item.reachable
                        ? 'mono text-[12px] font-medium text-[var(--rh-success)]'
                        : 'mono text-[12px] font-medium text-[var(--rh-danger)]'
                  }
                >
                  {!hasChecked
                    ? '--'
                    : item.reachable
                      ? `${item.latencyMs} ms`
                      : 'ERR'}
                </span>
              </div>
            ))}
          </div>
        </div>

        {/* Card 1B: STUN NAT Type Detection */}
        <div className={CARD_CLS} data-testid="proxy-tools-stun">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <GlobeIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
              <span>{t('proxy.tools.stunTitle', 'STUN NAT 类型检测', 'STUN NAT Detection')}</span>
            </span>
            <Badge variant="neutral">
              <span className="mono">RFC 5780</span>
            </Badge>
          </div>

          <form onSubmit={(e) => void handleRunStun(e)} className="flex flex-wrap items-center gap-2">
            <Input
              value={stunServer}
              onChange={(e) => setStunServer(e.target.value)}
              placeholder="stun.l.google.com:19302"
              aria-label={t('proxy.tools.stunServerAria', 'STUN 服务器地址', 'STUN server address')}
              data-testid="proxy-stun-server-input"
              className="min-w-[200px] flex-1"
            />
            <Button
              type="submit"
              size="default"
              variant="default"
              disabled={stunRunning || !onRunStunTest}
              data-testid="proxy-stun-run-btn"
            >
              {stunRunning ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <PlayIcon className="h-3.5 w-3.5" />
              )}
              <span>{t('proxy.tools.stunRunBtn', '检测 NAT', 'Run STUN')}</span>
            </Button>
          </form>

          {stunError && (
            <div className="text-[12px] text-[var(--rh-danger)]" data-testid="proxy-stun-error">
              {stunError}
            </div>
          )}

          {stunResult && (
            <div
              className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 text-[12.5px]"
              data-testid="proxy-stun-result"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.tools.stunMappedAddress', '公网映射地址', 'Mapped Address')}
                </span>
                <span
                  className={
                    isPureAscii(stunResult.mappedAddress || '-')
                      ? 'mono font-medium text-[var(--rh-text-primary)]'
                      : 'font-medium text-[var(--rh-text-primary)]'
                  }
                >
                  {isPureAscii(stunResult.mappedAddress || '-')
                    ? safeMonoAscii(stunResult.mappedAddress || '-')
                    : stunResult.mappedAddress}
                </span>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.tools.stunNatBehavior', 'NAT 行为', 'NAT Behavior')}
                </span>
                <span
                  className={
                    isPureAscii(stunResult.natBehavior || '-')
                      ? 'mono font-medium text-[var(--rh-text-primary)]'
                      : 'font-medium text-[var(--rh-text-primary)]'
                  }
                >
                  {isPureAscii(stunResult.natBehavior || '-')
                    ? safeMonoAscii(stunResult.natBehavior || '-')
                    : stunResult.natBehavior}
                </span>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.tools.stunLatency', '延迟', 'Latency')}
                </span>
                <Badge variant={stunResult.reachable ? 'success' : 'danger'}>
                  <span className="mono">
                    {stunResult.reachable ? `${stunResult.latencyMs} ms` : 'ERR'}
                  </span>
                </Badge>
              </div>
              {stunResult.error && (
                <div className="text-[11.5px] text-[var(--rh-danger)]">{stunResult.error}</div>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Section 2: RouteHelm Routing & Anti-Loop */}
      <div className="flex min-w-0 flex-col gap-3" data-testid="proxy-tools-section-routehelm">
        <h3 className="m-0 px-0.5 text-[12px] font-semibold tracking-wide text-[var(--rh-text-muted)] uppercase">
          {t('proxy.tools.sectionRouteHelm', 'RouteHelm 路由与防自环', 'RouteHelm Routing & Anti-Loop')}
        </h3>

        {/* Card 2A: Interactive SimulateRoute Tester */}
        <div className={CARD_CLS} data-testid="proxy-tools-simulator">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <RadarIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
              <span>{t('proxy.tools.simulateTitle', '分流规则命中模拟', 'Route Hit Simulator')}</span>
            </span>
            <Badge variant="neutral">
              <span className="mono">SimulateRoute</span>
            </Badge>
          </div>

          <form onSubmit={(e) => void handleSimulate(e)} className="flex flex-wrap items-center gap-2">
            <Input
              value={simTarget}
              onChange={(e) => setSimTarget(e.target.value)}
              placeholder="api.anthropic.com / 198.51.100.24"
              aria-label={t('proxy.tools.simulateInputAria', '模拟测试目标域名或 IP', 'Target domain or IP to simulate')}
              data-testid="proxy-sim-input"
              className="min-w-[180px] flex-1"
            />
            <div className="w-[100px] shrink-0">
              <Select
                value={simQueryType}
                onValueChange={(v) => {
                  if (v === 'A' || v === 'AAAA' || v === 'HTTPS') setSimQueryType(v);
                }}
              >
                <SelectTrigger aria-label="DNS Query Type" data-testid="proxy-sim-qtype">
                  <SelectValue>{simQueryType}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="A">A</SelectItem>
                  <SelectItem value="AAAA">AAAA</SelectItem>
                  <SelectItem value="HTTPS">HTTPS</SelectItem>
                </SelectPopup>
              </Select>
            </div>
            <Button
              type="submit"
              size="default"
              variant="default"
              disabled={simRunning || !onSimulateRoute}
              data-testid="proxy-sim-run-btn"
            >
              {simRunning && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              <span>{t('proxy.tools.simulateBtn', '测试命中', 'Simulate')}</span>
            </Button>
          </form>

          {simError && (
            <div className="text-[12px] text-[var(--rh-danger)]">{simError}</div>
          )}

          {simResult && (
            <div
              className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3 text-[12px]"
              data-testid="proxy-sim-result"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Badge variant="primary">
                    <span className="mono">{safeMonoAscii(simResult.matchedLayer)}</span>
                  </Badge>
                  <span className="font-medium text-[var(--rh-text-primary)]">
                    {t('proxy.tools.targetSlot', '命中分流槽位', 'Matched Slot')}:
                  </span>
                  <Badge variant={simResult.targetSlot === 'direct' ? 'success' : 'primary'}>
                    <span className="mono">{safeMonoAscii(simResult.targetSlot.toUpperCase())}</span>
                  </Badge>
                </div>
                <span
                  className={
                    isPureAscii(simResult.dnsRouteNote)
                      ? 'mono text-[11.5px] text-[var(--rh-text-muted)]'
                      : 'text-[11.5px] text-[var(--rh-text-muted)]'
                  }
                >
                  {isPureAscii(simResult.dnsRouteNote)
                    ? safeMonoAscii(simResult.dnsRouteNote)
                    : simResult.dnsRouteNote}
                </span>
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 text-[var(--rh-text-secondary)]">
                <span>{t('proxy.tools.matchedRule', '命中规则', 'Rule')}:</span>
                <span className={isPureAscii(simResult.matchedRule) ? 'mono break-all' : 'break-all'}>
                  {isPureAscii(simResult.matchedRule)
                    ? safeMonoAscii(simResult.matchedRule)
                    : simResult.matchedRule}
                </span>
              </div>
              {simResult.candidateSample.length > 0 && (() => {
                const candidateText = simResult.candidateSample.join(', ');
                const candidateAscii = isPureAscii(candidateText);
                return (
                  <div className="flex flex-wrap items-center justify-between gap-2 text-[var(--rh-text-secondary)]">
                    <span>{t('proxy.tools.candidates', '候选出站', 'Candidates')}:</span>
                    <span
                      className={
                        candidateAscii
                          ? 'mono text-[11.5px] text-[var(--rh-text-primary)]'
                          : 'text-[11.5px] text-[var(--rh-text-primary)]'
                      }
                    >
                      {candidateAscii ? safeMonoAscii(candidateText) : candidateText}
                    </span>
                  </div>
                );
              })()}
            </div>
          )}
        </div>

        {/* Card 2B: RouteHelm Anti-Loop Exemption Ledger */}
        <div className={CARD_CLS} data-testid="proxy-tools-antiloop">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
              <ShieldCheckIcon className="h-4 w-4 shrink-0 text-[var(--rh-success)]" />
              <span>{t('proxy.tools.antiLoopTitle', 'RouteHelm 防自环直连豁免台账', 'RouteHelm Anti-Loop Direct Ledger')}</span>
            </span>
            <Badge variant="success">
              {t('proxy.tools.autoSync', '自动同步', 'Auto Synced')}
            </Badge>
          </div>

          <div className="flex flex-col gap-2 text-[12.5px]">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[var(--rh-text-muted)]">
                {t('proxy.tools.managedSsh', '纳管 VPS 管理 SSH 地址', 'Managed VPS SSH Endpoints')}
              </span>
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                {`${status.antiLoopHostCount} IPs -> Direct`}
              </span>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[var(--rh-text-muted)]">
                {t('proxy.tools.probeHub', '探针中枢上报与订阅端点', 'Probe Hub & Subscription Endpoint')}
              </span>
              {(() => {
                const probeLine = `${status.antiLoopProbeDomain || 'probe-hub'} -> Direct`;
                return (
                  <span
                    className={
                      isPureAscii(probeLine)
                        ? 'mono font-medium text-[var(--rh-text-primary)]'
                        : 'font-medium text-[var(--rh-text-primary)]'
                    }
                  >
                    {isPureAscii(probeLine) ? safeMonoAscii(probeLine) : probeLine}
                  </span>
                );
              })()}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[var(--rh-text-muted)]">
                {t('proxy.tools.privateLan', '本机回环与局域网段', 'Loopback & Private RFC1918')}
              </span>
              <span className="mono font-medium text-[var(--rh-text-primary)]">
                127.0.0.1 / RFC1918 -&gt; Direct
              </span>
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
