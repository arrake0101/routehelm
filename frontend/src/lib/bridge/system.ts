import { formatHostPort } from '../host-format';
import { ensureLocaleLoaded, persistLocaleHint, resolveEffectiveLocale } from '../i18n';
import type { PatchRequest, Settings } from '../settings-schema';
import { BUILTIN_PRESETS } from '../theme';
import type { ShellBootstrapState, PaletteItem, QuitGuardStatus, GuardChoice, UpdaterStatus, BackupSnapshotInfo } from './types';
import { detectRuntimeMode, callBackend, standalone, loadStandaloneRuntime, emitStandalone, applyStandalonePatch, LogsApi } from './shared';

export const ShellApi = {
  async getBootstrapState(): Promise<ShellBootstrapState> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<ShellBootstrapState>('ShellService.GetBootstrapState', {}, []);
      persistLocaleHint(raw?.settings?.ui?.locale);
      await ensureLocaleLoaded(raw?.settings?.ui?.locale);
      const needsConfirm = Boolean(raw.needsDataDirConfirm ?? raw.needsConfirm);
      return {
        ...raw,
        catalog: raw.catalog ?? {},
        locales: Array.isArray(raw.locales) ? raw.locales : [],
        recentLogs: Array.isArray(raw.recentLogs) ? raw.recentLogs : [],
        themePresets: Array.isArray(raw.themePresets) ? raw.themePresets : [],
        needsDataDirConfirm: needsConfirm,
        needsConfirm,
        recommendedDataDir: raw.recommendedDataDir || raw.dataDir,
      };
    }
    const loc = resolveEffectiveLocale(standalone.settings.ui.locale);
    const catalog = await ensureLocaleLoaded(loc);
    return {
      settings: JSON.parse(JSON.stringify(standalone.settings)) as Settings,
      effectiveLocale: loc,
      catalog,
      locales: [
        { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
        { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
      ],
      recentLogs: [...standalone.logs],
      themePresets: BUILTIN_PRESETS,
      homeDir: standalone.dataDirInfo.dataDir,
      dataDir: standalone.dataDirInfo.dataDir,
      cacheDir: standalone.dataDirInfo.cacheDir,
      dataDirMode: standalone.dataDirInfo.mode,
      needsDataDirConfirm: standalone.dataDirInfo.needsConfirm,
      needsConfirm: standalone.dataDirInfo.needsConfirm,
      recommendedDataDir: standalone.dataDirInfo.dataDir,
      legacyDir: standalone.dataDirInfo.legacyDir,
      legacyDetected: standalone.dataDirInfo.legacyDetected,
    };
  },

  async toggleThemeMode(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.ToggleThemeMode', {}, []);
    }
    const nextMode = standalone.settings.appearance.mode === 'dark' ? 'light' : 'dark';
    const nextTheme = nextMode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight';
    const ops: PatchRequest['ops'] = [
      { path: 'appearance.mode', value: nextMode },
      { path: 'appearance.theme', value: nextTheme },
    ];
    const curOverrides = standalone.settings.appearance.overrides;
    if (
      curOverrides?.['--rh-primary'] === '#0f766e' &&
      (curOverrides['--rh-brand-text'] === '#0f766e' || curOverrides['--rh-brand-text'] === '#2dd4bf')
    ) {
      ops.push({
        path: 'appearance.overrides',
        value: {
          ...curOverrides,
          '--rh-brand-text': nextMode === 'dark' ? '#2dd4bf' : '#0f766e',
          '--rh-primary-soft':
            nextMode === 'dark' ? 'rgba(20, 184, 166, 0.14)' : 'rgba(15, 118, 110, 0.10)',
          '--rh-primary-border':
            nextMode === 'dark' ? 'rgba(45, 212, 191, 0.30)' : 'rgba(15, 118, 110, 0.28)',
        },
      });
    }
    return applyStandalonePatch({
      caller: 'user',
      ops,
    }).settings;
  },

  async setRailExpanded(expanded: boolean): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.SetRailExpanded', { expanded }, [expanded]);
    }
    return applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.railExpanded', value: expanded }],
    }).settings;
  },

  async searchCommandPalette(query: string): Promise<PaletteItem[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PaletteItem[] | null>('ShellService.SearchCommandPalette', { query }, [
          query,
        ])) ?? []
      );
    }
    const isZh = resolveEffectiveLocale(standalone.settings.ui.locale).toLowerCase().startsWith('zh');
    const baseItems: PaletteItem[] = isZh
      ? [
          { id: 'nav-hosts', group: 'navigation', title: '主机管理工作台', subtitle: '切换至主机列表、SSH 终端与 SFTP 文件区', action: 'route:hosts' },
          { id: 'nav-agent', group: 'navigation', title: '对话', subtitle: '全屏对话运维、凭据自动加密封存与标准化上线执行', action: 'route:agent' },
          { id: 'act-add-host', group: 'action', title: '添加主机', subtitle: '打开表单手动添加或连接新主机', action: 'action:add-host' },
          { id: 'nav-workflows', group: 'navigation', title: '自动化流程', subtitle: '打开内置标准化运行手册与步骤编排执行', action: 'route:workflows' },
          { id: 'nav-subscriptions', group: 'navigation', title: '节点与订阅', subtitle: '管理代理节点池、外部订阅源、分级分流规则与静态发布交付', action: 'route:subscriptions' },
          { id: 'act-workflow-generate', group: 'workflow', title: 'AI 生成流程草案', subtitle: '打开 AI 助手并注入流程编排上下文', action: 'workflow:generate' },
          { id: 'nav-settings-appearance', group: 'settings', title: '设置：外观与主题', subtitle: '预设主题、界面密度、圆角与对比度检查', action: 'settings:appearance' },
          { id: 'nav-settings-agent', group: 'settings', title: '设置：模型与 AI 助手', subtitle: '模型服务商、AI 权限开关与模型路由', action: 'settings:agent' },
          { id: 'nav-settings-vault', group: 'settings', title: '设置：凭据保险箱', subtitle: '管理本地加密保存的凭据与句柄', action: 'settings:vault' },
          { id: 'nav-settings-probe-hub', group: 'settings', title: '设置：探针中枢', subtitle: '配置 Cloudflare Worker / 公网主机双模探针与实时遥测接收', action: 'settings:probeHub' },
          { id: 'nav-settings-general', group: 'settings', title: '设置：通用与语言', subtitle: '界面语言、AI 回复语言与更新策略', action: 'settings:general' },
          { id: 'act-theme-toggle', group: 'action', title: '切换浅色 / 暗色主题', subtitle: '在航舵晨光与黑曜炭影主题之间切换', action: 'action:toggle-theme' },
          { id: 'act-locale-en-us', group: 'settings', title: '切换界面语言：English (en-US)', subtitle: '将界面语言切换为 English (en-US)', action: 'locale:set:en-US' },
          { id: 'act-locale-zh-cn', group: 'settings', title: '切换界面语言：简体中文 (zh-CN)', subtitle: '将界面语言切换为 简体中文 (zh-CN)', action: 'locale:set:zh-CN' },
          { id: 'act-check-updates', group: 'action', title: '检查软件更新', subtitle: '按当前通道与代理/镜像源检查最新签名发布清单', action: 'action:check-updates' },
          { id: 'act-agent-drawer', group: 'action', title: '切换 AI 助手面板', subtitle: '展开或收起右侧 AI 助手侧边面板', action: 'action:toggle-agent', shortcut: 'Ctrl+J' },
          { id: 'act-log-toggle', group: 'action', title: '切换全局实时日志条', subtitle: '展开或收起底部实时日志流', action: 'action:toggle-logs' },
        ]
      : [
          { id: 'nav-hosts', group: 'navigation', title: 'Hosts Workbench', subtitle: 'Switch to hosts list, SSH terminal & SFTP workspace', action: 'route:hosts' },
          { id: 'nav-agent', group: 'navigation', title: 'Chat', subtitle: 'Full-stage conversational ops, sealed credentials & runbook execution', action: 'route:agent' },
          { id: 'act-add-host', group: 'action', title: 'Add Host', subtitle: 'Open form to add and connect a new host', action: 'action:add-host' },
          { id: 'nav-workflows', group: 'navigation', title: 'Flow Runbooks', subtitle: 'Open built-in runbook templates and step-by-step execution', action: 'route:workflows' },
          { id: 'nav-subscriptions', group: 'navigation', title: 'Nodes & Subscriptions', subtitle: 'Manage proxy node pool, external sources, tiered routing & static publishing', action: 'route:subscriptions' },
          { id: 'act-workflow-generate', group: 'workflow', title: 'Generate Workflow with AI', subtitle: 'Open AI Assistant with workflow authoring context', action: 'workflow:generate' },
          { id: 'nav-settings-appearance', group: 'settings', title: 'Settings: Appearance & Theme', subtitle: 'Presets, density, radius & contrast check', action: 'settings:appearance' },
          { id: 'nav-settings-agent', group: 'settings', title: 'Settings: Models & AI', subtitle: 'Providers, AI capabilities & model routing', action: 'settings:agent' },
          { id: 'nav-settings-vault', group: 'settings', title: 'Settings: Credential Vault', subtitle: 'Manage locally encrypted credentials', action: 'settings:vault' },
          { id: 'nav-settings-probe-hub', group: 'settings', title: 'Settings: Probe Hub', subtitle: 'Configure Cloudflare Worker / host fallback probe hub and live telemetry', action: 'settings:probeHub' },
          { id: 'nav-settings-general', group: 'settings', title: 'Settings: General & Language', subtitle: 'Interface language, AI reply language & updates', action: 'settings:general' },
          { id: 'act-theme-toggle', group: 'action', title: 'Toggle Light / Dark Theme', subtitle: 'Switch between RouteHelm Daylight and Obsidian Charcoal', action: 'action:toggle-theme' },
          { id: 'act-locale-en-us', group: 'settings', title: 'Switch UI Language: English (en-US)', subtitle: 'Set interface language to English (en-US)', action: 'locale:set:en-US' },
          { id: 'act-locale-zh-cn', group: 'settings', title: 'Switch UI Language: Simplified Chinese (zh-CN)', subtitle: 'Set interface language to Simplified Chinese (zh-CN)', action: 'locale:set:zh-CN' },
          { id: 'act-check-updates', group: 'action', title: 'Check for Updates', subtitle: 'Fetch signed release manifest using current channel and proxy', action: 'action:check-updates' },
          { id: 'act-agent-drawer', group: 'action', title: 'Toggle AI Assistant', subtitle: 'Open or close right AI Assistant drawer', action: 'action:toggle-agent', shortcut: 'Ctrl+J' },
          { id: 'act-log-toggle', group: 'action', title: 'Toggle Global Live Log Bar', subtitle: 'Expand or collapse bottom log stream', action: 'action:toggle-logs' },
        ];
    const rt = await loadStandaloneRuntime();
    const standaloneFlows = rt.standaloneFlowListFlows();
    const standaloneTemplates = rt.standaloneFlowListTemplates();
    const items: PaletteItem[] = [
      ...baseItems,
      ...standaloneTemplates.map((tpl) => ({
        id: `tpl-${tpl.id}`,
        group: 'workflow',
        title: tpl.name,
        subtitle: tpl.description,
        action: `flow:template:${tpl.id}`,
      })),
      ...standaloneFlows.map((fl) => ({
        id: `fl-${fl.slug}`,
        group: 'workflow',
        title: fl.name,
        subtitle: fl.description || fl.slug,
        action: `flow:open:${fl.slug}`,
      })),
      ...standalone.hosts.flatMap((h) => {
        const target = formatHostPort(h.host, h.port);
        return [
          {
            id: `host-${h.id}-ssh`,
            group: 'host',
            title: isZh ? `${h.name} · SSH 终端` : `${h.name} · SSH Terminal`,
            subtitle: isZh ? `打开 ${target} 交互式终端` : `Open interactive SSH terminal on ${target}`,
            action: `host:${h.id}:ssh`,
          },
          {
            id: `host-${h.id}-overview`,
            group: 'host',
            title: isZh ? `${h.name} · 主机概览` : `${h.name} · Overview`,
            subtitle: isZh
              ? `查看系统与硬件信息及解锁检测 (${target})`
              : `Inspect system & hardware info and unlock status (${target})`,
            action: `host:${h.id}:overview`,
          },
          {
            id: `host-${h.id}-sftp`,
            group: 'host',
            title: isZh ? `${h.name} · SFTP 文件` : `${h.name} · SFTP Files`,
            subtitle: isZh ? `浏览 ${target} 远端文件` : `Browse remote files on ${target}`,
            action: `host:${h.id}:sftp`,
          },
        ];
      }),
    ];
    const q = query.trim().toLowerCase();
    if (!q) return items;
    const titleMatches: PaletteItem[] = [];
    const otherMatches: PaletteItem[] = [];
    for (const item of items) {
      if (item.title.toLowerCase().includes(q)) {
        titleMatches.push(item);
      } else if (`${item.subtitle} ${item.action}`.toLowerCase().includes(q)) {
        otherMatches.push(item);
      }
    }
    return [...titleMatches, ...otherMatches];
  },

  async canQuit(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('ShellService.CanQuit', {}, []);
    }
    const sshSessions = standalone.sshSessions.size;
    const agentRuns = standalone.activeRuns.size;
    const pendingHitl =
      standalone.pendingHITL.size +
      Array.from(standalone.agentHitl.values()).filter((h) => h.status === 'pending').length;
    const updaterDownloading = standalone.updaterStatus.state === 'downloading';
    const totalBlocking = sshSessions + agentRuns + pendingHitl + (updaterDownloading ? 1 : 0);
    const reasons: string[] = [];
    if (sshSessions > 0) reasons.push(`${sshSessions} active SSH PTY session(s)`);
    if (agentRuns > 0) reasons.push(`${agentRuns} active Agent run(s)`);
    if (pendingHitl > 0) reasons.push(`${pendingHitl} pending approval(s)`);
    if (updaterDownloading) reasons.push('1 active update download in progress');
    return {
      allowed: totalBlocking === 0,
      reasons,
      counts: {
        sshSessions,
        sftpTransfers: 0,
        workflowRuns: 0,
        agentRuns,
        pendingHitl,
        updaterDownloading,
        totalBlocking,
      },
    };
  },

  async minimizeToTray(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.MinimizeToTray', {}, []);
      return;
    }
    emitStandalone('shell:minimized_to_tray', { ok: true });
  },

  async openMainWindow(route = ''): Promise<void> {
    const cleanRoute = route.trim();
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.OpenMainWindow', { route: cleanRoute }, [cleanRoute]);
      return;
    }
    if (cleanRoute) {
      emitStandalone('agent:ui_nav', { route: cleanRoute });
    }
  },

  async hideTrayPopover(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.HideTrayPopover', {}, []);
      return;
    }
  },

  async quitApp(): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('ShellService.QuitApp', {}, []);
      return;
    }
    const st = await ShellApi.canQuit();
    if (!st.allowed) {
      emitStandalone('shell:quit_blocked', st);
    }
  },

  async promptTunPrivilege(errMsg = '', startProxy = false): Promise<void> {
    const cleanErr = errMsg.trim();
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>(
        'ShellService.PromptTunPrivilege',
        { errMsg: cleanErr, startProxy },
        [cleanErr, startProxy],
      );
      return;
    }
    emitStandalone('agent:ui_nav', { route: 'proxy', tab: 'overview' });
    emitStandalone('proxy:tun_privilege_required', {
      source: 'tray',
      startProxy,
      error: cleanErr,
    });
  },
};

export const UpdaterApi = {
  async getStatus(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.GetStatus', {}, []);
    }
    const u = standalone.settings.updater;
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      channel: u.channel,
      checkInterval: u.checkInterval,
      downloadPolicy: u.downloadPolicy,
      proxyMode: u.proxyMode,
      skippedVersion: u.skippedVersion,
      installOnQuit: u.installOnQuit,
    };
    return { ...standalone.updaterStatus };
  },

  async checkNow(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CheckNow', {}, []);
    }
    const u = standalone.settings.updater;
    const latest = u.channel === 'beta' ? 'v2.2.0-beta.1' : 'v2.1.0';
    const skipped = Boolean(u.skippedVersion && u.skippedVersion === latest);
    const size = 40265318;
    const sameStaged =
      standalone.updaterStatus.verified &&
      standalone.updaterStatus.latestVersion === latest &&
      Boolean(standalone.updaterStatus.stagedPath);
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      currentVersion: '1.0.0',
      latestVersion: latest,
      channel: u.channel,
      checkInterval: u.checkInterval,
      downloadPolicy: u.downloadPolicy,
      proxyMode: u.proxyMode,
      state: sameStaged ? 'staged' : 'available',
      updateAvailable: !skipped,
      skipped,
      skippedVersion: u.skippedVersion,
      changelog: `RouteHelm ${latest} (${u.channel})\n- Resumable updater with Ed25519 + SHA-256 verification\n- Active task protection for SSH, SFTP, Workflow & pending approvals`,
      publishedAt: '2026-11-28T00:00:00Z',
      assetSize: size,
      totalBytes: size,
      downloadedBytes: sameStaged ? size : 0,
      progressPercent: sameStaged ? 100 : 0,
      verified: sameStaged,
      verifyStatus: sameStaged ? 'pass' : '',
      stagedPath: sameStaged ? standalone.updaterStatus.stagedPath : '',
      lastCheckedAt: new Date().toISOString(),
      lastError: '',
      installOnQuit: u.installOnQuit,
    };
    LogsApi.publishLocal(
      'system',
      'info',
      'updater.manifest',
      `latest=${latest} policy=${u.downloadPolicy} channel=${u.channel}`,
    );
    emitStandalone('updater:event', standalone.updaterStatus);
    if (u.downloadPolicy === 'auto-download' && !skipped) {
      return UpdaterApi.startDownload();
    }
    return { ...standalone.updaterStatus };
  },

  async startDownload(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.StartDownload', {}, []);
    }
    const cur = standalone.updaterStatus;
    const latest = cur.latestVersion || (standalone.settings.updater.channel === 'beta' ? 'v2.2.0-beta.1' : 'v2.1.0');
    const size = cur.assetSize || 40265318;
    standalone.updaterStatus = {
      ...cur,
      latestVersion: latest,
      state: 'staged',
      assetSize: size,
      totalBytes: size,
      downloadedBytes: size,
      progressPercent: 100,
      verifyStatus: 'pass',
      verified: true,
      stagedPath: `updates/staging/${latest}/routehelm-windows-amd64.exe`,
      lastError: '',
    };
    LogsApi.publishLocal('system', 'info', 'updater.verify', `SHA-256 + Ed25519 verify PASS for ${latest}`);
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async cancelDownload(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CancelDownload', {}, []);
    }
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      state: 'available',
      downloadedBytes: 0,
      progressPercent: 0,
      verified: false,
      verifyStatus: '',
      stagedPath: '',
    };
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async skipVersion(version?: string): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.SkipVersion', { version: version ?? '' }, [version ?? '']);
    }
    const ver = version === undefined ? (standalone.updaterStatus.latestVersion || 'v2.1.0') : version;
    standalone.settings.updater.skippedVersion = ver;
    const isSkipped = Boolean(ver && standalone.updaterStatus.latestVersion === ver);
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      skippedVersion: ver,
      skipped: isSkipped,
      updateAvailable: Boolean(standalone.updaterStatus.latestVersion && !isSkipped),
    };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async setInstallOnQuit(enabled: boolean): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.SetInstallOnQuit', { enabled }, [enabled]);
    }
    standalone.settings.updater.installOnQuit = enabled;
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      installOnQuit: enabled,
      pendingChoice: enabled ? 'install_on_quit' : '',
    };
    emitStandalone('settings:updated', standalone.settings);
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async checkRestartGuard(): Promise<QuitGuardStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<QuitGuardStatus>('UpdaterService.CheckRestartGuard', {}, []);
    }
    return ShellApi.canQuit();
  },

  async prepareInstall(choice: GuardChoice = ''): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.PrepareInstall', { choice }, [choice]);
    }
    const guard = await ShellApi.canQuit();
    if (!guard.allowed && !choice) {
      standalone.updaterStatus = {
        ...standalone.updaterStatus,
        state: 'waiting_guard',
        guardStatus: guard,
      };
      emitStandalone('updater:event', standalone.updaterStatus);
      const err = new Error('restart blocked by active operations') as Error & { details?: unknown };
      err.details = standalone.updaterStatus;
      throw err;
    }
    if (choice === 'install_on_quit') {
      return UpdaterApi.setInstallOnQuit(true);
    }
    if (choice === 'wait_completion' && !guard.allowed) {
      standalone.updaterStatus = {
        ...standalone.updaterStatus,
        state: 'waiting_guard',
        pendingChoice: 'wait_completion',
        guardStatus: guard,
      };
      emitStandalone('updater:event', standalone.updaterStatus);
      return { ...standalone.updaterStatus };
    }
    const snap = await UpdaterApi.createSnapshot(choice === 'force_snapshot_restart' ? 'pre_upgrade_force' : 'pre_upgrade');
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      state: 'applied',
      activeSnapshotId: snap.id,
      restartPending: true,
      guardStatus: undefined,
    };
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async cancelWait(): Promise<UpdaterStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<UpdaterStatus>('UpdaterService.CancelWait', {}, []);
    }
    standalone.updaterStatus = {
      ...standalone.updaterStatus,
      state: standalone.updaterStatus.verified ? 'staged' : 'available',
      pendingChoice: '',
    };
    emitStandalone('updater:event', standalone.updaterStatus);
    return { ...standalone.updaterStatus };
  },

  async createSnapshot(reason = 'manual'): Promise<BackupSnapshotInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<BackupSnapshotInfo>('UpdaterService.CreateSnapshot', { reason }, [reason]);
    }
    const id = `${new Date().toISOString().replace(/[-:.]/g, '').slice(0, 15)}Z-${standalone.updaterStatus.currentVersion}-${Math.random().toString(16).slice(2, 10)}`;
    const snap: BackupSnapshotInfo = {
      id,
      createdAt: new Date().toISOString(),
      version: standalone.updaterStatus.currentVersion,
      reason,
      dir: `backups/${id}`,
      settingsSha256: 'sha256-standalone-settings',
      dbSha256: 'sha256-standalone-db',
      files: ['settings.json', 'routehelm.db', 'snapshot.json'],
    };
    standalone.snapshots = [snap, ...standalone.snapshots];
    standalone.updaterStatus = { ...standalone.updaterStatus, activeSnapshotId: id };
    emitStandalone('updater:event', standalone.updaterStatus);
    return snap;
  },

  async listSnapshots(): Promise<BackupSnapshotInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<BackupSnapshotInfo[] | null>('UpdaterService.ListSnapshots', {}, [])) ?? [];
    }
    return standalone.snapshots.map((s) => ({ ...s }));
  },

  async rollbackSnapshot(snapshotId: string): Promise<BackupSnapshotInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<BackupSnapshotInfo>('UpdaterService.RollbackSnapshot', { snapshotId }, [snapshotId]);
    }
    const found = standalone.snapshots.find((s) => s.id === snapshotId) ?? standalone.snapshots[0];
    if (!found) throw new Error(`Snapshot not found: ${snapshotId}`);
    standalone.updaterStatus = { ...standalone.updaterStatus, activeSnapshotId: found.id };
    emitStandalone('updater:event', standalone.updaterStatus);
    return found;
  },
};
