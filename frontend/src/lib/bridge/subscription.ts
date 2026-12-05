import { normalizeCompilePreview, normalizeProfileConnectivityResult, normalizeProxyNode, normalizeRoutingProfile, normalizeSimulateRouteResult, normalizeSubscriptionProfile, type CompilePreviewResult, type ImportNodesInput, type ImportNodesResult, type NodeTier, type ProfileConnectivityResult, type ProxyNode, type PublishHostProbeResult, type PublishLog, type PublishResult, type RevealedPublishURL, type RoutingProfile, type SaveSourceInput, type SimulateRouteInput, type SimulateRouteResult, type SubscriptionNodeFilter, type SubscriptionProfile, type SubscriptionSource, type SyncSourceResult } from '../subscription-types';
import { detectRuntimeMode, callBackend, loadStandaloneRuntime, emitStandalone } from './shared';

export const SubscriptionsApi = {
  async listSources(): Promise<SubscriptionSource[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<SubscriptionSource[] | null>('SubscriptionService.ListSources', {}, [])) ??
        []
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListSources();
  },

  async saveSource(input: SaveSourceInput): Promise<SubscriptionSource> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SubscriptionSource>('SubscriptionService.SaveSource', input, [input]);
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveSource(input);
    emitStandalone('subscription:updated', { entity: 'source', id: saved.id });
    return saved;
  },

  async deleteSource(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteSource', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteSource(id);
    emitStandalone('subscription:updated', { entity: 'source', id });
  },

  async syncSource(id: string): Promise<SyncSourceResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SyncSourceResult>('SubscriptionService.SyncSource', { id }, [id]);
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneSyncSource(id);
    emitStandalone('subscription:updated', { entity: 'sync', id });
    return res;
  },

  async listNodes(filter?: SubscriptionNodeFilter): Promise<ProxyNode[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const f = filter ?? {};
      const list =
        (await callBackend<ProxyNode[] | null>('SubscriptionService.ListNodes', f, [f])) ?? [];
      return list.map(normalizeProxyNode);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListNodes(filter);
  },

  async saveNode(node: ProxyNode): Promise<ProxyNode> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProxyNode(
        await callBackend<ProxyNode>('SubscriptionService.SaveNode', node, [node]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveNode(node);
    emitStandalone('subscription:updated', { entity: 'node', id: saved.id });
    return saved;
  },

  async updateNodeTier(
    id: string,
    tier: NodeTier,
    confirmStrict = false,
  ): Promise<ProxyNode> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProxyNode(
        await callBackend<ProxyNode>(
          'SubscriptionService.UpdateNodeTier',
          { id, tier, confirmStrict },
          [id, tier, confirmStrict],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    const updated = rt.standaloneUpdateNodeTier(id, tier, confirmStrict);
    emitStandalone('subscription:updated', { entity: 'node', id });
    return updated;
  },

  async setHostPrimaryNode(hostId: string, nodeId: string): Promise<ProxyNode[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<ProxyNode[] | null>(
          'SubscriptionService.SetHostPrimaryNode',
          { hostId, nodeId },
          [hostId, nodeId],
        )) ?? [];
      return list.map(normalizeProxyNode);
    }
    const rt = await loadStandaloneRuntime();
    const list = rt.standaloneSetHostPrimaryNode(hostId, nodeId);
    emitStandalone('subscription:updated', { entity: 'node', id: nodeId });
    return list;
  },

  async deleteNode(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteNode', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteNode(id);
    emitStandalone('subscription:updated', { entity: 'node', id });
  },

  async importNodesFromText(input: ImportNodesInput): Promise<ImportNodesResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<ImportNodesResult>(
        'SubscriptionService.ImportNodesFromText',
        input,
        [input],
      );
      return {
        ...res,
        nodes: Array.isArray(res.nodes) ? res.nodes.map(normalizeProxyNode) : [],
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneImportNodesFromText(input);
    emitStandalone('subscription:updated', { entity: 'import' });
    return res;
  },

  async listRoutingProfiles(): Promise<RoutingProfile[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<RoutingProfile[] | null>(
          'SubscriptionService.ListRoutingProfiles',
          {},
          [],
        )) ?? [];
      return list.map(normalizeRoutingProfile);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListRoutingProfiles();
  },

  async saveRoutingProfile(profile: RoutingProfile): Promise<RoutingProfile> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeRoutingProfile(
        await callBackend<RoutingProfile>(
          'SubscriptionService.SaveRoutingProfile',
          profile,
          [profile],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveRoutingProfile(profile);
    emitStandalone('subscription:updated', { entity: 'routing', id: saved.id });
    return saved;
  },

  async deleteRoutingProfile(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteRoutingProfile', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteRoutingProfile(id);
    emitStandalone('subscription:updated', { entity: 'routing', id });
  },

  async listSubscriptionProfiles(): Promise<SubscriptionProfile[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<SubscriptionProfile[] | null>(
          'SubscriptionService.ListSubscriptionProfiles',
          {},
          [],
        )) ?? [];
      return list.map(normalizeSubscriptionProfile);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListSubscriptionProfiles();
  },

  async saveSubscriptionProfile(profile: SubscriptionProfile): Promise<SubscriptionProfile> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeSubscriptionProfile(
        await callBackend<SubscriptionProfile>(
          'SubscriptionService.SaveSubscriptionProfile',
          profile,
          [profile],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneSaveSubscriptionProfile(profile);
    emitStandalone('subscription:updated', { entity: 'profile', id: saved.id });
    return saved;
  },

  async deleteSubscriptionProfile(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SubscriptionService.DeleteSubscriptionProfile', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneDeleteSubscriptionProfile(id);
    emitStandalone('subscription:updated', { entity: 'profile', id });
  },

  async previewCompile(profileId: string): Promise<CompilePreviewResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeCompilePreview(
        await callBackend<CompilePreviewResult>(
          'SubscriptionService.PreviewCompile',
          { profileId },
          [profileId],
        ),
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standalonePreviewCompile(profileId);
  },

  async publishSubscription(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.PublishSubscription',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
        ...(res.preview ? { preview: normalizeCompilePreview(res.preview) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standalonePublishSubscription(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async initPublishHost(hostId: string, confirmed = false): Promise<PublishHostProbeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PublishHostProbeResult>(
        'SubscriptionService.InitPublishHost',
        { hostId, confirmed },
        [hostId, confirmed],
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneInitPublishHost(hostId, confirmed);
  },

  async rotatePublishToken(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.RotatePublishToken',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
        ...(res.preview ? { preview: normalizeCompilePreview(res.preview) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneRotatePublishToken(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async revokeSubscription(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.RevokeSubscription',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneRevokeSubscription(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async exportLocalSubscription(profileId: string): Promise<PublishResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<PublishResult>(
        'SubscriptionService.ExportLocalSubscription',
        { profileId },
        [profileId],
      );
      return {
        ...res,
        profile: normalizeSubscriptionProfile(res.profile),
        ...(res.preview ? { preview: normalizeCompilePreview(res.preview) } : {}),
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneExportLocalSubscription(profileId);
    emitStandalone('subscription:published', { profileId, log: res.log });
    return res;
  },

  async revealPublishURL(profileId: string): Promise<RevealedPublishURL> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RevealedPublishURL>(
        'SubscriptionService.RevealPublishURL',
        { profileId },
        [profileId],
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneRevealPublishURL(profileId);
  },

  async listPublishLogs(profileId = '', limit = 30): Promise<PublishLog[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PublishLog[] | null>(
          'SubscriptionService.ListPublishLogs',
          { profileId, limit },
          [profileId, limit],
        )) ?? []
      );
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneListPublishLogs(profileId, limit);
  },

  async simulateRoute(
    input: SimulateRouteInput,
    draftOverride?: RoutingProfile,
  ): Promise<SimulateRouteResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const payload: SimulateRouteInput = {
        routingProfileId: input.routingProfileId,
        target: input.target,
        ...(input.queryType ? { queryType: input.queryType } : {}),
      };
      return normalizeSimulateRouteResult(
        await callBackend<SimulateRouteResult>(
          'SubscriptionService.SimulateRoute',
          payload,
          [payload],
        ),
      );
    }
    const rt = await import('../subscription-standalone');
    return rt.standaloneSimulateRoute(input, draftOverride);
  },

  async testProfileConnectivity(profileId: string): Promise<ProfileConnectivityResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeProfileConnectivityResult(
        await callBackend<ProfileConnectivityResult>(
          'SubscriptionService.TestProfileConnectivity',
          { profileId },
          [profileId],
        ),
      );
    }
    const rt = await import('../subscription-standalone');
    return rt.standaloneTestProfileConnectivity(profileId);
  },
};
