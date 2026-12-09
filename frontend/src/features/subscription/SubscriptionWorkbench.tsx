import {
  GlobeIcon,
  LayersIcon,
  Link2Icon,
  RefreshCwIcon,
  Share2Icon,
  UploadCloudIcon,
} from 'lucide-react';
import type * as React from 'react';
import { lazy, memo, startTransition, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from '@/components/ui';
import { LogsApi, SubscriptionsApi, type HostRecord } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import type {
  ImportNodesInput,
  NodeTier,
  ProxyNode,
  PublishLog,
  RoutingProfile,
  SaveSourceInput,
  SubscriptionProfile,
  SubscriptionSource,
} from '@/lib/subscription-types';
import { NodesPoolTab } from './NodesPoolTab';

const LazyPublishTab = lazy(() =>
  import('./PublishTab').then((m) => ({ default: m.PublishTab })),
);
const LazyRoutingTab = lazy(() =>
  import('./RoutingTab').then((m) => ({ default: m.RoutingTab })),
);
const LazySourcesTab = lazy(() =>
  import('./SourcesTab').then((m) => ({ default: m.SourcesTab })),
);

export type SubscriptionTabKey = 'nodes' | 'sources' | 'routing' | 'publish';

export interface SubscriptionWorkbenchProps {
  locale: string;
  hosts: HostRecord[];
  onJumpToHost?: (hostId: string) => void;
  onAskAgentForProfile?: (profile: SubscriptionProfile) => void;
  initialTab?: SubscriptionTabKey;
}

function SubscriptionWorkbenchImpl({
  locale,
  hosts,
  onJumpToHost,
  onAskAgentForProfile,
  initialTab = 'nodes',
}: SubscriptionWorkbenchProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const [activeTab, setActiveTab] = useState<SubscriptionTabKey>(initialTab);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');

  const [sources, setSources] = useState<SubscriptionSource[]>([]);
  const [nodes, setNodes] = useState<ProxyNode[]>([]);
  const [routingProfiles, setRoutingProfiles] = useState<RoutingProfile[]>([]);
  const [subscriptionProfiles, setSubscriptionProfiles] = useState<SubscriptionProfile[]>([]);
  const [publishLogs, setPublishLogs] = useState<PublishLog[]>([]);

  const reloadInFlightRef = useRef(false);
  const reloadQueuedRef = useRef(false);

  const reloadAll = useCallback(async () => {
    if (reloadInFlightRef.current) {
      reloadQueuedRef.current = true;
      return;
    }
    reloadInFlightRef.current = true;
    setLoading(true);
    setLoadError('');
    try {
      do {
        reloadQueuedRef.current = false;
        const [srcList, nodeList, rpList, spList, logList] = await Promise.all([
          SubscriptionsApi.listSources(),
          SubscriptionsApi.listNodes(),
          SubscriptionsApi.listRoutingProfiles(),
          SubscriptionsApi.listSubscriptionProfiles(),
          SubscriptionsApi.listPublishLogs('', 40),
        ]);
        setSources(srcList);
        setNodes(nodeList);
        setRoutingProfiles(rpList);
        setSubscriptionProfiles(spList);
        setPublishLogs(logList);
      } while (reloadQueuedRef.current);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    } finally {
      reloadInFlightRef.current = false;
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void reloadAll();
  }, [reloadAll]);

  useEffect(() => {
    let debounceTimer: number | null = null;
    const unsub = LogsApi.subscribe(
      (ev) => {
        if (ev === 'subscription:updated' || ev === 'subscription:published') {
          if (debounceTimer !== null) {
            window.clearTimeout(debounceTimer);
          }
          debounceTimer = window.setTimeout(() => {
            debounceTimer = null;
            void reloadAll();
          }, 100);
        }
      },
      { events: ['subscription:updated', 'subscription:published'] },
    );
    return () => {
      if (debounceTimer !== null) {
        window.clearTimeout(debounceTimer);
      }
      unsub();
    };
  }, [reloadAll]);

  const handleSaveSource = async (input: SaveSourceInput) => {
    const saved = await SubscriptionsApi.saveSource(input);
    const [srcList, nodeList] = await Promise.all([
      SubscriptionsApi.listSources(),
      SubscriptionsApi.listNodes(),
    ]);
    setSources(srcList);
    setNodes(nodeList);
    return saved;
  };

  const handleDeleteSource = async (id: string) => {
    await SubscriptionsApi.deleteSource(id);
    const [srcList, nodeList] = await Promise.all([
      SubscriptionsApi.listSources(),
      SubscriptionsApi.listNodes(),
    ]);
    setSources(srcList);
    setNodes(nodeList);
  };

  const handleSyncSource = async (id: string) => {
    const res = await SubscriptionsApi.syncSource(id);
    const [srcList, nodeList] = await Promise.all([
      SubscriptionsApi.listSources(),
      SubscriptionsApi.listNodes(),
    ]);
    setSources(srcList);
    setNodes(nodeList);
    return res;
  };

  const handleUpdateNodeTier = async (id: string, tier: NodeTier, confirmStrict: boolean) => {
    await SubscriptionsApi.updateNodeTier(id, tier, confirmStrict);
    setNodes(await SubscriptionsApi.listNodes());
  };

  const handleSetHostPrimary = async (hostId: string, nodeId: string) => {
    const updated = await SubscriptionsApi.setHostPrimaryNode(hostId, nodeId);
    setNodes(updated.length > 0 ? updated : await SubscriptionsApi.listNodes());
  };

  const handleSaveNode = async (node: ProxyNode) => {
    await SubscriptionsApi.saveNode(node);
    setNodes(await SubscriptionsApi.listNodes());
  };

  const handleDeleteNode = async (id: string) => {
    await SubscriptionsApi.deleteNode(id);
    const [nodeList, srcList] = await Promise.all([
      SubscriptionsApi.listNodes(),
      SubscriptionsApi.listSources(),
    ]);
    setNodes(nodeList);
    setSources(srcList);
  };

  const handleImportText = async (input: ImportNodesInput) => {
    const res = await SubscriptionsApi.importNodesFromText(input);
    setNodes(await SubscriptionsApi.listNodes());
    return res;
  };

  const handleSaveRouting = async (profile: RoutingProfile) => {
    const saved = await SubscriptionsApi.saveRoutingProfile(profile);
    setRoutingProfiles(await SubscriptionsApi.listRoutingProfiles());
    return saved;
  };

  const handleDeleteRouting = async (id: string) => {
    await SubscriptionsApi.deleteRoutingProfile(id);
    const [rpList, spList] = await Promise.all([
      SubscriptionsApi.listRoutingProfiles(),
      SubscriptionsApi.listSubscriptionProfiles(),
    ]);
    setRoutingProfiles(rpList);
    setSubscriptionProfiles(spList);
  };

  const handleSaveSubProfile = async (profile: SubscriptionProfile) => {
    const saved = await SubscriptionsApi.saveSubscriptionProfile(profile);
    setSubscriptionProfiles(await SubscriptionsApi.listSubscriptionProfiles());
    return saved;
  };

  const handleDeleteSubProfile = async (id: string) => {
    await SubscriptionsApi.deleteSubscriptionProfile(id);
    setSubscriptionProfiles(await SubscriptionsApi.listSubscriptionProfiles());
  };

  const refreshPublishState = async () => {
    const [spList, logList] = await Promise.all([
      SubscriptionsApi.listSubscriptionProfiles(),
      SubscriptionsApi.listPublishLogs('', 40),
    ]);
    setSubscriptionProfiles(spList);
    setPublishLogs(logList);
  };

  const handlePublish = async (profileId: string) => {
    const res = await SubscriptionsApi.publishSubscription(profileId);
    await refreshPublishState();
    return res;
  };

  const handleRotate = async (profileId: string) => {
    const res = await SubscriptionsApi.rotatePublishToken(profileId);
    await refreshPublishState();
    return res;
  };

  const handleRevoke = async (profileId: string) => {
    const res = await SubscriptionsApi.revokeSubscription(profileId);
    await refreshPublishState();
    return res;
  };

  const handleExportLocal = async (profileId: string) => {
    const res = await SubscriptionsApi.exportLocalSubscription(profileId);
    await refreshPublishState();
    return res;
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)] p-3.5"
      data-testid="subscription-workbench"
    >
      {/* Top Module Header */}
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--rh-radius-md)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]">
            <Share2Icon className="h-4 w-4" />
          </div>
          <div className="min-w-0">
            <h1 className="truncate text-[15px] font-semibold text-[var(--rh-text-primary)]">
              {t('sub.workbench.title')}
            </h1>
            <p className="truncate text-[11.5px] text-[var(--rh-text-muted)]">
              {t('sub.workbench.subtitle')}
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="neutral" className="mono">
            {nodes.length} nodes
          </Badge>
          <Badge variant="neutral" className="mono">
            {sources.length} sources
          </Badge>
          <Badge variant="neutral" className="mono">
            {subscriptionProfiles.length} profiles
          </Badge>
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={loading}
            data-testid="sub-workbench-refresh-btn"
            onClick={() => void reloadAll()}
          >
            <RefreshCwIcon className={`h-3 w-3 ${loading ? 'animate-spin' : ''}`} />
            {t('sub.common.refresh')}
          </Button>
        </div>
      </div>

      {loadError && (
        <Alert variant="danger" className="mb-3" data-testid="sub-workbench-error">
          <AlertDescription>{loadError}</AlertDescription>
        </Alert>
      )}

      {/* 4-Tab Route A Navigation */}
      <Tabs
        value={activeTab}
        onValueChange={(v) => startTransition(() => setActiveTab(v as SubscriptionTabKey))}
        className="flex min-h-0 flex-1 flex-col overflow-hidden"
      >
        <TabsList className="mb-3 w-fit shrink-0" data-testid="sub-workbench-tabs">
          <TabsTab value="nodes" data-testid="sub-tab-nodes" className="gap-1.5">
            <GlobeIcon className="h-3.5 w-3.5" />
            <span>{t('sub.tabs.nodes')}</span>
          </TabsTab>
          <TabsTab value="sources" data-testid="sub-tab-sources" className="gap-1.5">
            <Link2Icon className="h-3.5 w-3.5" />
            <span>{t('sub.tabs.sources')}</span>
          </TabsTab>
          <TabsTab value="routing" data-testid="sub-tab-routing" className="gap-1.5">
            <LayersIcon className="h-3.5 w-3.5" />
            <span>{t('sub.tabs.routing')}</span>
          </TabsTab>
          <TabsTab value="publish" data-testid="sub-tab-publish" className="gap-1.5">
            <UploadCloudIcon className="h-3.5 w-3.5" />
            <span>{t('sub.tabs.publish')}</span>
          </TabsTab>
        </TabsList>

        <TabsPanel value="nodes" className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <NodesPoolTab
            locale={locale}
            nodes={nodes}
            sources={sources}
            hosts={hosts}
            loading={loading}
            onUpdateNodeTier={handleUpdateNodeTier}
            onSetHostPrimary={handleSetHostPrimary}
            onSaveNode={handleSaveNode}
            onDeleteNode={handleDeleteNode}
            onImportText={handleImportText}
            onJumpToHost={onJumpToHost}
            onOpenSources={() => startTransition(() => setActiveTab('sources'))}
          />
        </TabsPanel>

        <TabsPanel value="sources" className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === 'sources' && (
            <Suspense fallback={null}>
              <LazySourcesTab
                locale={locale}
                sources={sources}
                loading={loading}
                onSaveSource={handleSaveSource}
                onDeleteSource={handleDeleteSource}
                onSyncSource={handleSyncSource}
              />
            </Suspense>
          )}
        </TabsPanel>

        <TabsPanel value="routing" className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === 'routing' && (
            <Suspense fallback={null}>
              <LazyRoutingTab
                locale={locale}
                profiles={routingProfiles}
                nodes={nodes}
                loading={loading}
                onSaveProfile={handleSaveRouting}
                onDeleteProfile={handleDeleteRouting}
              />
            </Suspense>
          )}
        </TabsPanel>

        <TabsPanel value="publish" className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === 'publish' && (
            <Suspense fallback={null}>
              <LazyPublishTab
                locale={locale}
                profiles={subscriptionProfiles}
                routingProfiles={routingProfiles}
                nodes={nodes}
                sources={sources}
                hosts={hosts}
                strictNodeCount={
                  nodes.filter((n) => n.tier === 'strict' && n.status !== 'dead' && n.status !== 'disabled').length
                }
                publishLogs={publishLogs}
                loading={loading}
                onSaveProfile={handleSaveSubProfile}
                onDeleteProfile={handleDeleteSubProfile}
                onPreviewCompile={(pid) => SubscriptionsApi.previewCompile(pid)}
                onTestConnectivity={(pid) => SubscriptionsApi.testProfileConnectivity(pid)}
                onPublishSubscription={handlePublish}
                onInitPublishHost={(hid, confirmed) =>
                  SubscriptionsApi.initPublishHost(hid, confirmed)
                }
                onRotatePublishToken={handleRotate}
                onRevokeSubscription={handleRevoke}
                onExportLocal={handleExportLocal}
                onRevealPublishURL={(pid) => SubscriptionsApi.revealPublishURL(pid)}
                onAskAgent={onAskAgentForProfile}
              />
            </Suspense>
          )}
        </TabsPanel>
      </Tabs>
    </div>
  );
}

export const SubscriptionWorkbench = memo(SubscriptionWorkbenchImpl);
