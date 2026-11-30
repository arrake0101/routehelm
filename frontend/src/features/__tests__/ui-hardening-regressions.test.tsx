import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AgentCapabilitiesModal } from '@/features/agent/AgentCapabilitiesModal';
import { AgentComposer } from '@/features/agent/AgentComposer';
import { HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { InlineVaultInputCard } from '@/features/agent/InlineVaultInputCard';
import { MarkdownMessage } from '@/features/agent/MarkdownMessage';
import { ToolTraceCollapsible } from '@/features/agent/ToolTraceCollapsible';
import { EditHostModal } from '@/features/host/EditHostModal';
import { HostFlowsLogsTab } from '@/features/host/HostFlowsLogsTab';
import { HostOverviewTab } from '@/features/host/HostOverviewTab';
import { HostWorkbench } from '@/features/host/HostWorkbench';
import { SftpFilesTab } from '@/features/host/SftpFilesTab';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import { GeneralI18nTab } from '@/features/settings/GeneralI18nTab';
import { HitlDiffModal } from '@/features/settings/HitlDiffModal';
import { VaultTab } from '@/features/settings/VaultTab';
import { CommandPalette } from '@/features/shell/CommandPalette';
import { LiveLogBar } from '@/features/shell/LiveLogBar';
import {
  AgentApi,
  HostsApi,
  SftpApi,
  ShellApi,
  VaultApi,
  getHttpAuthHeaders,
  getHttpBridgeToken,
  type CredentialMeta,
  type HostRecord,
} from '@/lib/bridge';
import { formatHostAddress, formatHostPort, formatUserHostPort } from '@/lib/host-format';
import { hasCjk } from '@/lib/i18n';
import { enUS } from '@/lib/locales/en-US';
import { zhCN } from '@/lib/locales/zh-CN';
import { defaultSettings } from '@/lib/settings-schema';

function makeHost(overrides: Partial<HostRecord> = {}): HostRecord {
  return {
    id: 'host-test-1',
    name: 'JP-Test-01',
    host: '203.0.113.10',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/test_jp01',
    hostKeyFp: '',
    tagsJson: '["direct"]',
    role: 'direct',
    provider: 'Bandwagon',
    region: 'Tokyo',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    expireDate: '2027-01-01',
    monthlyBwGb: 1000,
    usedBwGb: 120,
    notes: '',
    status: 'unknown',
    lastRttMs: 0,
    factsJson: '',
    probeJson: '',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    createdAt: '2026-11-01T00:00:00Z',
    updatedAt: '2026-11-01T00:00:00Z',
    ...overrides,
  };
}

describe('P0/P1 UI Hardening Regressions', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.querySelector('meta[name="rh-bridge-token"]')?.remove();
  });

  it('VaultTab P0: real Rotate Secret dialog validates input, preserves scope/label, supports PEM passphrase, and wipes on close', async () => {
    const creds: CredentialMeta[] = [
      {
        ref: 'vault://ssh/pem_key_01',
        label: 'Tokyo PEM',
        kind: 'ssh_private_key',
        hint: '****KEY',
        keyVersion: 1,
        refCount: 0,
        createdAt: '2026-11-01T00:00:00Z',
        updatedAt: '2026-11-01T00:00:00Z',
      },
    ];
    const rotateSpy = vi.spyOn(VaultApi, 'rotate').mockResolvedValue({
      ...creds[0],
      hint: '****NEW',
    });
    const onRefresh = vi.fn();

    render(<VaultTab credentials={creds} locale="en-US" onRefresh={onRefresh} />);

    // Clicking Rotate opens dialog and does NOT overwrite immediately with dummy data
    fireEvent.click(screen.getByTestId('vault-rotate-vault://ssh/pem_key_01'));
    await screen.findByTestId('vault-rotate-dialog');
    expect(rotateSpy).not.toHaveBeenCalled();

    // PEM kind renders textarea + passphrase SecretInput
    const secretEl = screen.getByTestId('vault-rotate-secret-input') as HTMLTextAreaElement;
    expect(secretEl.tagName).toBe('TEXTAREA');
    const passEl = screen.getByTestId('vault-rotate-passphrase-input') as HTMLInputElement;
    expect(passEl.type).toBe('password');

    // Closing dialog wipes typed secret
    fireEvent.change(secretEl, { target: { value: '-----BEGIN OPENSSH PRIVATE KEY-----\nabc' } });
    fireEvent.change(passEl, { target: { value: 'temp-pass' } });
    fireEvent.click(screen.getByTestId('vault-rotate-cancel-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('vault-rotate-dialog')).not.toBeInTheDocument();
    });

    // Reopen -> fields must be wiped clean
    fireEvent.click(screen.getByTestId('vault-rotate-vault://ssh/pem_key_01'));
    await screen.findByTestId('vault-rotate-dialog');
    expect((screen.getByTestId('vault-rotate-secret-input') as HTMLTextAreaElement).value).toBe('');
    expect((screen.getByTestId('vault-rotate-passphrase-input') as HTMLInputElement).value).toBe('');

    // Submit real PEM + passphrase -> preserves existing scope/label/kind
    fireEvent.change(screen.getByTestId('vault-rotate-secret-input'), {
      target: { value: '-----BEGIN OPENSSH PRIVATE KEY-----\nREAL_KEY' },
    });
    fireEvent.change(screen.getByTestId('vault-rotate-passphrase-input'), {
      target: { value: 'my-passphrase' },
    });
    fireEvent.click(screen.getByTestId('vault-rotate-confirm-btn'));

    await waitFor(() => {
      expect(rotateSpy).toHaveBeenCalledWith('vault://ssh/pem_key_01', {
        scope: 'ssh',
        kind: 'ssh_private_key',
        label: 'Tokyo PEM',
        secret: '-----BEGIN OPENSSH PRIVATE KEY-----\nREAL_KEY',
        passphrase: 'my-passphrase',
      });
    });
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });

  it('SftpFilesTab P0: ConfirmDialog gates remote delete and clears open editor; dirty edits prompt discard confirm', async () => {
    const host = makeHost();
    vi.spyOn(SftpApi, 'listDir').mockResolvedValue([
      { name: 'app.conf', path: '/app.conf', isDir: false, size: 32, mode: '-rw-r--r--', modTime: '2026-11-01T00:00:00Z' },
      { name: 'other.conf', path: '/other.conf', isDir: false, size: 20, mode: '-rw-r--r--', modTime: '2026-11-01T00:00:00Z' },
    ]);
    vi.spyOn(SftpApi, 'readTextPreview').mockResolvedValue({
      path: '/app.conf',
      content: 'port=443',
      size: 8,
      isBinary: false,
      tooLarge: false,
    });
    const removeSpy = vi.spyOn(SftpApi, 'remove').mockResolvedValue(undefined);

    render(
      <SftpFilesTab
        host={host}
        locale="en-US"
        onHostMutated={vi.fn()}
        onAttachToAgent={vi.fn()}
      />,
    );

    // Open app.conf and make dirty edits
    fireEvent.click(await screen.findByRole('button', { name: 'app.conf' }));
    const editor = (await screen.findByTestId('sftp-editor-textarea')) as HTMLTextAreaElement;
    fireEvent.change(editor, { target: { value: 'port=8443' } });
    expect(screen.getByTestId('sftp-dirty-badge')).toBeInTheDocument();

    // Switching to other.conf while dirty opens discard confirmation
    fireEvent.click(screen.getByRole('button', { name: 'other.conf' }));
    await screen.findByTestId('sftp-discard-confirm');
    fireEvent.click(screen.getByTestId('sftp-discard-confirm-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('sftp-discard-confirm')).not.toBeInTheDocument();
    });
    expect((screen.getByTestId('sftp-editor-textarea') as HTMLTextAreaElement).value).toBe('port=8443');

    // Open row menu -> Delete -> opens ConfirmDialog -> Confirm removes file & clears open editor
    fireEvent.click(screen.getByRole('button', { name: 'Actions for app.conf' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete' }));
    await screen.findByTestId('sftp-delete-confirm');
    expect(removeSpy).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('sftp-delete-confirm-confirm'));
    await waitFor(() => {
      expect(removeSpy).toHaveBeenCalledWith(host.id, '/app.conf');
      expect(screen.queryByTestId('sftp-editor-textarea')).not.toBeInTheDocument();
    });
  });

  it('HostWorkbench P0: Delete Host requires ConfirmDialog and clears selectedHostId when deleting last host', async () => {
    const onlyHost = makeHost();
    vi.spyOn(HostsApi, 'list')
      .mockResolvedValueOnce([onlyHost])
      .mockResolvedValueOnce([]);
    const deleteSpy = vi.spyOn(HostsApi, 'delete').mockResolvedValue(undefined);
    const onSelectHost = vi.fn();

    render(
      <HostWorkbench
        locale="en-US"
        effectiveMode="light"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId={onlyHost.id}
        activeTab="overview"
        onSelectHost={onSelectHost}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    fireEvent.click(await screen.findByTestId('host-delete-btn'));
    await screen.findByTestId('host-delete-confirm');
    expect(deleteSpy).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('host-delete-confirm-confirm'));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith(onlyHost.id);
      expect(onSelectHost).toHaveBeenCalledWith('');
    });
  });

  it('InlineVaultInputCard P0: matches ssh_password select, enforces strict vault namespace scoping, and wipes secret on mode change', async () => {
    const creds: CredentialMeta[] = [
      {
        ref: 'vault://ssh/my_server',
        label: 'My Server SSH',
        kind: 'ssh_password',
        hint: '****11',
        keyVersion: 1,
        refCount: 1,
        createdAt: '',
        updatedAt: '',
      },
      {
        ref: 'vault://connector/narwhal',
        label: 'Narwhal Token',
        kind: 'connector_secret',
        hint: '****22',
        keyVersion: 1,
        refCount: 1,
        createdAt: '',
        updatedAt: '',
      },
    ];

    const { rerender } = render(
      <InlineVaultInputCard
        locale="en-US"
        credentials={creds}
        prompt={{
          requestId: 'p-ssh-1',
          runId: 'run-1',
          sessionId: 'sess-1',
          label: 'JP-Tokyo-01',
          vaultPrefix: 'vault://ssh/',
          allowExisting: true,
          kind: 'ssh_password',
          status: 'awaiting_secret_input',
          hostDraft: { name: 'JP-Tokyo-01', host: '203.0.113.1', port: 22, username: 'root' },
        }}
        onResolve={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    // SecretInput is masked by default, ssh_password matches Select value, and switching credMode wipes secret state
    const clickOption = (opt: HTMLElement) => {
      fireEvent.pointerDown(opt);
      fireEvent.mouseDown(opt);
      fireEvent.pointerUp(opt);
      fireEvent.mouseUp(opt);
      fireEvent.click(opt);
    };
    const secretInput = screen.getByTestId('inline-vault-secret-p-ssh-1') as HTMLInputElement;
    expect(secretInput.type).toBe('password');
    fireEvent.change(secretInput, { target: { value: 'TopSecretSSH!' } });
    fireEvent.click(screen.getByTestId('inline-vault-mode-p-ssh-1'));
    clickOption(await screen.findByRole('option', { name: /Use existing Vault credential/i }));
    await waitFor(() => {
      expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('inline-vault-mode-p-ssh-1'));
    clickOption(await screen.findByRole('option', { name: /Enter new secret/i }));
    await waitFor(() => {
      expect(screen.getByTestId('inline-vault-secret-p-ssh-1')).toBeInTheDocument();
    });
    expect((screen.getByTestId('inline-vault-secret-p-ssh-1') as HTMLInputElement).value).toBe('');

    // Connector prompt must strictly scope existing credentials to vault://connector/ (never leak SSH creds)
    rerender(
      <InlineVaultInputCard
        locale="en-US"
        credentials={[creds[0]]}
        prompt={{
          requestId: 'p-conn-1',
          runId: 'run-1',
          sessionId: 'sess-1',
          label: 'Cloudflare API',
          vaultPrefix: 'vault://connector/',
          allowExisting: true,
          kind: 'connector_secret',
          status: 'awaiting_secret_input',
          connectorDraft: {
            connectorId: 'cf',
            name: 'Cloudflare',
            baseUrl: 'https://api.cloudflare.com',
            allowedHosts: ['api.cloudflare.com'],
            authType: 'bearer',
          },
        }}
        onResolve={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    // Because no vault://connector/ credential exists, existing handle toggle is disabled/hidden and SSH cred never leaks
    expect(screen.queryByTestId('inline-vault-existing-p-conn-1')).not.toBeInTheDocument();
    expect(screen.queryByText(/vault:\/\/ssh\/my_server/)).not.toBeInTheDocument();
  });

  it('HitlDiffModal P0: keeps scrollable body and diff bounds so footer Approve/Reject never clips', async () => {
    render(
      <HitlDiffModal
        locale="en-US"
        card={{
          token: 'tok-1',
          summary: 'Update agent capabilities',
          unifiedDiff: Array.from({ length: 120 }, (_, i) => `+line ${i}`).join('\n'),
          expiresAt: new Date(Date.now() + 60_000).toISOString(),
          diffs: [{ path: 'agent.capabilities.sshExec', oldValue: false, newValue: true, risk: 'high' }],
        }}
        onApprove={vi.fn()}
        onReject={vi.fn()}
      />,
    );
    const modal = await screen.findByTestId('hitl-diff-modal');
    expect(modal.querySelector('.overflow-y-auto')).not.toBeNull();
    expect(modal.querySelector('.max-h-\\[45vh\\]')).not.toBeNull();
    expect(within(modal).getByTestId('hitl-approve-btn')).toBeInTheDocument();
    expect(within(modal).getByTestId('hitl-reject-btn')).toBeInTheDocument();
  });

  it('AgentSettingsTab P0/P1: surfaces probe error even when Add form is collapsed and passes orphan Vault cleanup callback', async () => {
    vi.spyOn(AgentApi, 'listCatalogProviders').mockResolvedValue({
      providers: [],
      source: 'cache',
      syncedAt: '',
      providerCount: 0,
      modelCount: 0,
    });
    vi.spyOn(AgentApi, 'probeMagpie').mockRejectedValue(new Error('Magpie daemon unreachable'));
    vi.spyOn(VaultApi, 'create').mockResolvedValue({
      ref: 'vault://providers/temp_key',
      label: 'Custom LLM API Key',
      kind: 'llm_api_key',
      hint: '****99',
      keyVersion: 1,
      refCount: 0,
      createdAt: '',
      updatedAt: '',
    });
    const onPropose = vi.fn().mockResolvedValue(undefined);

    render(
      <AgentSettingsTab
        settings={defaultSettings()}
        locale="en-US"
        onProposeHighRiskPatch={onPropose}
      />,
    );

    // Probe error is visible even while showAddProvider is false
    fireEvent.click(screen.getByTestId('agent-probe-magpie-btn'));
    const errAlert = await screen.findByTestId('agent-provider-form-error');
    expect(errAlert.textContent).toContain('Magpie daemon unreachable');

    // Open Add Provider, fill API key, submit -> onPropose receives orphanSecretRefOnReject
    fireEvent.click(screen.getByTestId('agent-add-provider-toggle-btn'));
    fireEvent.change(screen.getByTestId('agent-provider-id-input'), { target: { value: 'custom-ai' } });
    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), {
      target: { value: 'https://api.custom.ai/v1' },
    });
    fireEvent.change(screen.getByTestId('agent-provider-apikey-input'), {
      target: { value: 'sk-secret-orphan-test' },
    });
    fireEvent.click(screen.getByTestId('agent-provider-save-btn'));

    await waitFor(() => {
      expect(onPropose).toHaveBeenCalledTimes(1);
    });
    expect(onPropose.mock.calls[0][1]).toEqual({
      orphanSecretRefOnReject: 'vault://providers/temp_key',
    });
  });

  it('GeneralI18nTab P0/P1: renders dismissible updaterError, localized neverChecked, and ConfirmDialog for Rollback', async () => {
    const onDismiss = vi.fn();
    const onRollback = vi.fn().mockResolvedValue(undefined);
    render(
      <GeneralI18nTab
        settings={defaultSettings()}
        effectiveLocale="en-US"
        locales={[{ code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true }]}
        updaterStatus={{
          currentVersion: '1.0.0',
          latestVersion: '1.0.0',
          channel: 'stable',
          checkInterval: 'daily',
          downloadPolicy: 'notify-only',
          proxyMode: 'system',
          state: 'idle',
          updateAvailable: false,
          skipped: false,
          assetSize: 0,
          downloadedBytes: 0,
          totalBytes: 0,
          progressPercent: 0,
          verifyStatus: '',
          verified: false,
          installOnQuit: false,
          restartPending: false,
        }}
        snapshots={[
          {
            id: 'snap-001',
            createdAt: '2026-11-29T10:00:00Z',
            version: '1.0.0',
            reason: 'manual',
            dir: '/backups/snap-001',
            settingsSha256: 'abc123',
            dbSha256: 'def456',
            files: ['settings.json'],
          },
        ]}
        updaterBusy={false}
        updaterError="Snapshot checksum mismatch"
        onClearUpdaterError={onDismiss}
        onLowRiskPatch={vi.fn()}
        onHighRiskPatch={vi.fn()}
        onLocalesReloaded={vi.fn()}
        onCheckUpdates={vi.fn()}
        onDownloadUpdate={vi.fn()}
        onCancelDownload={vi.fn()}
        onSkipVersion={vi.fn()}
        onToggleInstallOnQuit={vi.fn()}
        onRestartAndUpdate={vi.fn()}
        onCreateSnapshot={vi.fn()}
        onRollbackSnapshot={onRollback}
      />,
    );

    expect(screen.getByTestId('updater-action-error-alert').textContent).toContain(
      'Snapshot checksum mismatch',
    );
    expect(screen.getByTestId('updater-last-checked').textContent).toBe('Never');

    fireEvent.click(screen.getByTestId('updater-action-error-dismiss'));
    expect(onDismiss).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('snapshot-rollback-snap-001'));
    await screen.findByTestId('snapshot-rollback-confirm');
    expect(onRollback).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('snapshot-rollback-confirm-confirm'));
    await waitFor(() => {
      expect(onRollback).toHaveBeenCalledWith('snap-001');
    });
  });

  it('ToolTraceCollapsible & AgentComposer & MarkdownMessage P1: accurate action trace labels, preserved newlines on @ mention, wide table scroll wrapper', async () => {
    // 1. Mutating tools are NOT labeled as read-only checks; read_skill displays cleanly
    render(
      <ToolTraceCollapsible
        locale="en-US"
        isOlderTurn={false}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 't1',
            toolName: 'vps_create_host',
            status: 'ok',
            readOnly: false,
            args: { name: 'JP-01' },
          },
          {
            type: 'tool-call',
            toolCallId: 't2',
            toolName: 'read_skill',
            status: 'ok',
            readOnly: true,
            args: { slug: 'sing-box-guide' },
          },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 't2',
            toolName: 'read_skill',
            status: 'ok',
            result: { slug: 'sing-box-guide', title: 'sing-box Guide' },
          },
        ]}
      />,
    );
    const toggle = screen.getByTestId('agent-tool-trace-trigger');
    expect(toggle.textContent).not.toContain('read-only checks');
    expect(toggle.textContent).toContain('1 read-only');
    expect(toggle.textContent).toContain('1 action');
    // isOlderTurn=false starts expanded, so read_skill badge row is immediately visible
    expect(screen.getByTestId('agent-trace-skill-read-row')).toBeInTheDocument();

    // 2. AgentComposer preserves \n\n newlines when selecting @ mention
    function StatefulComposer() {
      const [draft, setDraft] = useState('');
      return (
        <AgentComposer
          locale="en-US"
          settings={defaultSettings()}
          draft={draft}
          hosts={[makeHost({ name: 'Tokyo-Edge' })]}
          workflows={[]}
          contextRefs={[]}
          magpie={{
            detected: true,
            endpoint: 'http://127.0.0.1:11434/v1',
            models: ['default'],
            latencyMs: 12,
          }}
          catalog={null}
          selectedProviderId="magpie"
          selectedModelId="default"
          streaming={false}
          onDraftChange={setDraft}
          onAddContextRef={vi.fn()}
          onRemoveContextRef={vi.fn()}
          onSelectModel={vi.fn()}
          onChangeAutonomy={vi.fn()}
          onOpenCapabilitiesModal={vi.fn()}
          onOpenAgentSettings={vi.fn()}
          onSend={vi.fn()}
          onStop={vi.fn()}
        />
      );
    }
    render(<StatefulComposer />);
    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'Line 1\n\nLine 2 @Tok', selectionStart: 19 } });
    const mentionItem = await screen.findByTestId('agent-mention-option-host:host-test-1');
    fireEvent.mouseDown(mentionItem);
    expect(textarea.value).toContain('Line 1\n\nLine 2');

    // 3. MarkdownMessage wide table container has overflow-x-auto + min-w-0 max-w-full
    const { container } = render(
      <MarkdownMessage
        locale="en-US"
        text={'| Host | IP | Region | Latency | Fraud | Unlock |\n|---|---|---|---|---|---|\n| JP-01 | 1.1.1.1 | Tokyo | 20ms | 5 | OK |'}
      />,
    );
    const tableWrap = screen.getByTestId('agent-md-table-container');
    expect(tableWrap.className).toContain('min-w-0');
    expect(tableWrap.className).toContain('max-w-full');
    expect(container.querySelector('.overflow-x-auto')).not.toBeNull();
  });

  it('HostOverviewTab & HostFlowsLogsTab P1: neutral Not Probed state without fake 1 vCPU, and .catch() error alert on logs load', async () => {
    const unprobed = makeHost({ probeJson: '', status: 'unknown' });
    const { container } = render(
      <HostOverviewTab
        host={unprobed}
        locale="en-US"
        probing={false}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-overview-tab').textContent).toContain('Not Checked');
    expect(screen.getByTestId('host-overview-tab').textContent).not.toContain('1 vCPU');
    expect(screen.getByTestId('host-overview-tab').textContent).toContain('Public IP');
    for (const el of Array.from(container.querySelectorAll('.mono'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }

    vi.spyOn(HostsApi, 'listWorkflowRuns').mockRejectedValueOnce(new Error('SQLite busy'));
    vi.spyOn(HostsApi, 'listLogs').mockResolvedValueOnce([]);
    render(
      <HostFlowsLogsTab
        host={unprobed}
        locale="en-US"
        onOpenWorkflowRun={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );
    const logErr = await screen.findByTestId('host-logs-error-alert');
    expect(logErr.textContent).toContain('SQLite busy');
  });

  it('CommandPalette, LiveLogBar & bridge.ts P1: keyboard ArrowDown/Enter, localized group badges, filtered Ask Agent logs, and bridge token headers', async () => {
    vi.spyOn(ShellApi, 'searchCommandPalette').mockResolvedValue([
      { id: 'i1', group: 'navigation', title: 'First Item', subtitle: 'Sub 1', action: 'route:hosts' },
      { id: 'i2', group: 'settings', title: 'Second Item', subtitle: 'Sub 2', action: 'settings:vault' },
    ]);
    const onExec = vi.fn();
    render(
      <CommandPalette
        open={true}
        locale="zh-CN"
        onOpenChange={vi.fn()}
        onExecuteAction={onExec}
      />,
    );

    const input = await screen.findByTestId('palette-input');
    await screen.findByText('Second Item');
    // Group badges are localized into Chinese (not raw "navigation"/"settings")
    expect(screen.getByText('导航')).toBeInTheDocument();
    expect(screen.getByText('设置')).toBeInTheDocument();

    // ArrowDown highlights second item and Enter executes it
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onExec).toHaveBeenCalledWith('settings:vault');

    // LiveLogBar passes filtered logs to Ask Agent and renders empty state on unmatched filter
    const onAskAgent = vi.fn();
    render(
      <LiveLogBar
        expanded={true}
        locale="en-US"
        logs={[
          { id: 'l1', timestamp: '2026-11-30T01:00:00Z', category: 'workflow', level: 'info', source: 'wf', message: 'alpha ok' },
          { id: 'l2', timestamp: '2026-11-30T01:00:01Z', category: 'alert', level: 'error', source: 'sing-box', message: 'tls failure' },
        ]}
        onToggleExpanded={vi.fn()}
        onAskAgent={onAskAgent}
      />,
    );
    fireEvent.change(screen.getByTestId('logbar-search'), { target: { value: 'sing-box' } });
    fireEvent.click(screen.getByTestId('logbar-ask-agent'));
    expect(onAskAgent).toHaveBeenCalledTimes(1);
    expect(onAskAgent.mock.calls[0][0]).toContain('tls failure');
    expect(onAskAgent.mock.calls[0][0]).not.toContain('alpha ok');

    fireEvent.change(screen.getByTestId('logbar-search'), { target: { value: 'no-such-log-xyz' } });
    expect(screen.getByTestId('logbar-empty')).toBeInTheDocument();

    // bridge.ts reads <meta name="rh-bridge-token"> into Authorization Bearer headers
    const meta = document.createElement('meta');
    meta.name = 'rh-bridge-token';
    meta.content = 'deadbeef0123456789';
    document.head.appendChild(meta);
    expect(getHttpBridgeToken()).toBe('deadbeef0123456789');
    expect(getHttpAuthHeaders()).toEqual({ Authorization: 'Bearer deadbeef0123456789' });
  });

  it('Business-Logic Addendum (#109): IPv6 [host]:port display, EditHostModal clearable optional fields & NAT auto-sync, bandwidth overage >100%, and partial/aborted run statuses', async () => {
    // 1. IPv6 helper formatting (bare & bracketed IPv6 never double-bracketed or unbracketed)
    expect(formatHostAddress('[2001:db8::1]')).toBe('2001:db8::1');
    expect(formatHostPort('2001:db8::1', 22)).toBe('[2001:db8::1]:22');
    expect(formatHostPort('[2001:db8::1]', 2222)).toBe('[2001:db8::1]:2222');
    expect(formatHostPort('203.0.113.10', 22)).toBe('203.0.113.10:22');
    expect(formatUserHostPort('root', '2001:db8::1', 22)).toBe('root@[2001:db8::1]:22');

    // HostWorkbench header brackets bare IPv6 cleanly
    const ipv6Host = makeHost({
      id: 'ipv6-node-1',
      name: 'JP-IPv6',
      host: '2001:db8::42',
      port: 2222,
      networkMode: 'ipv6_only',
    });
    vi.spyOn(HostsApi, 'list').mockResolvedValue([ipv6Host]);
    const { unmount: unmountWb } = render(
      <HostWorkbench
        locale="en-US"
        effectiveMode="light"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId={ipv6Host.id}
        activeTab="overview"
        onSelectHost={vi.fn()}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );
    expect((await screen.findByTestId('host-header-target')).textContent).toBe('[2001:db8::42]:2222');
    unmountWb();

    // 2. EditHostModal clears optional fields with replaceOptional: true and auto-syncs networkMode on portRange
    const updateSpy = vi.spyOn(HostsApi, 'update').mockImplementation(async (input) => ({
      ...makeHost(),
      ...input,
      tagsJson: JSON.stringify(input.tags ?? []),
    }));
    const onUpdated = vi.fn();
    const { unmount: unmountEdit } = render(
      <EditHostModal
        host={makeHost({
          host: '[2001:db8::1]',
          provider: 'OldVendor',
          region: 'Tokyo',
          expireDate: '2027-01-01',
          monthlyBwGb: 1000,
          portRange: '10000-10050',
          networkMode: 'nat',
          notes: 'old note',
          tagsJson: '["alpha","beta"]',
        })}
        locale="en-US"
        credentials={[]}
        onClose={vi.fn()}
        onHostUpdated={onUpdated}
      />,
    );

    // Clear all optional fields including portRange -> networkMode auto-switches nat -> public_ip
    fireEvent.change(screen.getByTestId('edit-host-provider-input'), { target: { value: '' } });
    fireEvent.change(screen.getByTestId('edit-host-region-input'), { target: { value: '' } });
    fireEvent.change(screen.getByTestId('edit-host-expire-input'), { target: { value: '' } });
    fireEvent.change(screen.getByTestId('edit-host-bw-input'), { target: { value: '0' } });
    fireEvent.change(screen.getByTestId('edit-host-port-range-input'), { target: { value: '' } });
    fireEvent.change(screen.getByTestId('edit-host-tags-input'), { target: { value: '' } });
    fireEvent.change(screen.getByTestId('edit-host-notes-input'), { target: { value: '' } });
    fireEvent.click(screen.getByTestId('edit-host-save-btn'));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledTimes(1);
    });
    expect(updateSpy.mock.calls[0][0]).toMatchObject({
      host: '2001:db8::1',
      provider: '',
      region: '',
      expireDate: '',
      monthlyBwGb: 0,
      portRange: '',
      networkMode: 'public_ip',
      notes: '',
      tags: [],
      replaceOptional: true,
    });
    unmountEdit();

    // 3. HostOverviewTab displays unclamped overage % (140%) while Progress bar clamps at 100%, with since-boot note
    const overageHost = makeHost({ usedBwGb: 1400, monthlyBwGb: 1000 });
    const { unmount: unmountOv } = render(
      <HostOverviewTab
        host={overageHost}
        locale="en-US"
        probing={false}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-bw-pct').textContent).toBe('140%');
    expect(screen.getByTestId('host-bw-since-boot-note').textContent).toContain('/proc/net/dev');
    const prog = screen.getByRole('progressbar');
    expect(prog.getAttribute('aria-valuenow')).toBe('100');
    unmountOv();

    // 4. HostFlowsLogsTab renders localized partial & aborted run statuses cleanly
    vi.spyOn(HostsApi, 'listWorkflowRuns').mockResolvedValueOnce([
      {
        id: 'run-partial-1',
        hostId: overageHost.id,
        workflowId: 'wf-1',
        workflowName: 'Fleet Hardening',
        triggerSource: 'manual',
        status: 'partial',
        summary: '2/3 hosts passed',
        logsJson: '[]',
        zeroWrite: false,
        startedAt: '2026-11-30T00:00:00Z',
        finishedAt: '2026-11-30T00:01:00Z',
        createdAt: '2026-11-30T00:00:00Z',
      },
      {
        id: 'run-aborted-2',
        hostId: overageHost.id,
        workflowId: 'wf-2',
        workflowName: 'Audit Flow',
        triggerSource: 'manual',
        status: 'aborted',
        summary: 'Cancelled by operator',
        logsJson: '[]',
        zeroWrite: true,
        startedAt: '2026-11-30T00:02:00Z',
        finishedAt: '2026-11-30T00:02:30Z',
        createdAt: '2026-11-30T00:02:00Z',
      },
    ]);
    vi.spyOn(HostsApi, 'listLogs').mockResolvedValueOnce([]);
    render(
      <HostFlowsLogsTab
        host={overageHost}
        locale="en-US"
        onOpenWorkflowRun={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );
    expect(await screen.findByText('Partial')).toBeInTheDocument();
    expect(screen.getByText('Aborted')).toBeInTheDocument();
  });

  it('renders terminal failed/expired HITL and expired Secret cards read-only and hides SSH Retry on workflow_run approvals', () => {
    const noop = vi.fn().mockResolvedValue(undefined);

    const { unmount: u1 } = render(
      <HitlApprovalCard
        part={{
          type: 'approval-request',
          approvalId: 'hitl_failed_conn',
          approvalKind: 'connector_http_call',
          approvalStatus: 'failed',
          summary: 'POST /v1/deploy',
        }}
        locale="en-US"
        onApprove={noop}
        onReject={noop}
        onRetryHost={noop}
      />,
    );
    expect(screen.getByTestId('agent-hitl-card-hitl_failed_conn').getAttribute('data-hitl-status')).toBe('failed');
    expect(screen.getByText('Failed')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-hitl-approve-btn-hitl_failed_conn')).not.toBeInTheDocument();
    u1();

    const { unmount: u2 } = render(
      <HitlApprovalCard
        part={{
          type: 'approval-request',
          approvalId: 'hitl_wf_no_ssh_retry',
          approvalKind: 'workflow_multihost',
          approvalStatus: 'completed',
          workflowId: 'wf_demo',
          command: 'workflow.run(wf_demo)',
          summary: 'Dispatch workflow wf_demo',
          matrix: [
            { hostId: 'jp-tokyo-01', hostName: 'JP-Tokyo-01', status: 'fail', exitCode: 1, durationMs: 500 },
          ],
        }}
        locale="en-US"
        onApprove={noop}
        onReject={noop}
        onRetryHost={noop}
      />,
    );
    expect(screen.queryByTestId('agent-hitl-retry-host-jp-tokyo-01')).not.toBeInTheDocument();
    u2();

    render(
      <InlineVaultInputCard
        prompt={{
          requestId: 'sp_expired_1',
          runId: 'run_1',
          sessionId: 'sess_1',
          kind: 'api_key',
          status: 'expired',
          label: 'Expired Key',
          vaultPrefix: 'vault://api/',
          allowExisting: false,
        }}
        locale="en-US"
        credentials={[]}
        onResolve={noop}
      />,
    );
    expect(screen.getByTestId('inline-vault-cancelled-sp_expired_1').getAttribute('data-secret-status')).toBe('expired');
    expect(screen.queryByTestId('inline-vault-submit-sp_expired_1')).not.toBeInTheDocument();
  });

  it('Wave 9 Copy Polish: zero banned jargon in zh-CN/en-US locales, localized capability risk badges with zero CJK in .mono, and no VPS fallback in HostOverviewTab', () => {
    const bannedZh = [
      /\bVPS\b/i,
      /HostFacts/i,
      /\bHITL\b/i,
      /金丝雀/,
      /积木/,
      /验货/,
      /落盘/,
      /热预览/,
      /\bSchema\b/i,
      /物理网卡/,
      /防误杀/,
      /硬熔断/,
      /红线熔断/,
      /\bVault\b/,
    ];
    const bannedEn = [
      /\bVPS\b/i,
      /HostFacts/i,
      /\bHITL\b/i,
      /Hot[- ]Preview/i,
      /\bSchema\b/i,
      /Anti-Kill/i,
      /\b22\+5\b/,
      /\bPRD\b/,
    ];
    for (const [k, v] of Object.entries(zhCN)) {
      for (const re of bannedZh) {
        expect(re.test(v), `zhCN[${k}] matched ${re}: ${v}`).toBe(false);
      }
    }
    for (const [k, v] of Object.entries(enUS)) {
      for (const re of bannedEn) {
        expect(re.test(v), `enUS[${k}] matched ${re}: ${v}`).toBe(false);
      }
    }

    // AgentCapabilitiesModal renders localized risk badges (zh-CN) with zero raw tags & zero CJK in .mono
    const { unmount: uZh } = render(
      <AgentCapabilitiesModal
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onOpenChange={vi.fn()}
        onToggleCapability={vi.fn()}
        onOpenFullSettings={vi.fn()}
      />,
    );
    const modalZh = screen.getByTestId('agent-capabilities-modal');
    for (const expectedBadge of ['低风险', '只读', '预览', '凭据隔离', '本地加密', '需确认', '高风险', '需手动开启']) {
      expect(modalZh.textContent).toContain(expectedBadge);
    }
    for (const rawTag of ['low-impact', 'read-only', 'vault-gated', 'zero-trust', 'hitl-gated', 'high-risk', 'manual-only']) {
      expect(modalZh.textContent).not.toContain(rawTag);
    }
    for (const monoEl of Array.from(modalZh.querySelectorAll('.mono'))) {
      expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
    }
    uZh();

    // AgentCapabilitiesModal renders clean English risk badges (en-US)
    const { unmount: uEn } = render(
      <AgentCapabilitiesModal
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onOpenChange={vi.fn()}
        onToggleCapability={vi.fn()}
        onOpenFullSettings={vi.fn()}
      />,
    );
    const modalEn = screen.getByTestId('agent-capabilities-modal');
    for (const expectedBadge of ['Low Risk', 'Read-Only', 'Preview', 'Vault-Isolated', 'Local Encrypted', 'Approval', 'High Risk', 'Manual Opt-In']) {
      expect(modalEn.textContent).toContain(expectedBadge);
    }
    uEn();

    // HostOverviewTab never displays hardcoded "VPS" when provider is empty
    const noProviderHost = makeHost({ provider: '' });
    render(
      <HostOverviewTab
        host={noProviderHost}
        locale="en-US"
        probing={false}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-overview-tab').textContent).not.toMatch(/\bVPS\b/);
  });
});
