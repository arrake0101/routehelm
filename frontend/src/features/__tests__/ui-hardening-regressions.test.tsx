import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  CodeBlock,
  CodeBlockCode,
  CodeBlockGroup,
  Loader,
  Message,
  MessageContent,
  PromptSuggestion,
  PromptSuggestionGroup,
  Reasoning,
  ReasoningContent,
  ReasoningTrigger,
  Tool,
  ToolContent,
  ToolHeader,
  TooltipProvider,
} from '@/components/ui';
import { AgentCapabilitiesModal } from '@/features/agent/AgentCapabilitiesModal';
import { AgentComposer } from '@/features/agent/AgentComposer';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import { HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { InlineVaultInputCard } from '@/features/agent/InlineVaultInputCard';
import { MarkdownMessage } from '@/features/agent/MarkdownMessage';
import { MessageActionBar } from '@/features/agent/MessageActionBar';
import { ModelPickerPopover } from '@/features/agent/ModelPickerPopover';
import { ToolTraceCollapsible } from '@/features/agent/ToolTraceCollapsible';
import { EditHostModal } from '@/features/host/EditHostModal';
import { HostFlowsLogsTab } from '@/features/host/HostFlowsLogsTab';
import { HostOverviewTab } from '@/features/host/HostOverviewTab';
import { HostWorkbench } from '@/features/host/HostWorkbench';
import { SftpFilesTab } from '@/features/host/SftpFilesTab';
import { SshTerminalTab } from '@/features/host/SshTerminalTab';
import { handleSshChunk, resetHostTerminal } from '@/features/host/sshSessionPool';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import { ConnectorsTab } from '@/features/settings/ConnectorsTab';
import { GeneralI18nTab } from '@/features/settings/GeneralI18nTab';
import { HitlDiffModal } from '@/features/settings/HitlDiffModal';
import { VaultTab } from '@/features/settings/VaultTab';
import { CommandPalette } from '@/features/shell/CommandPalette';
import { LiveLogBar } from '@/features/shell/LiveLogBar';
import {
  AgentApi,
  ConnectorsApi,
  HostsApi,
  SftpApi,
  ShellApi,
  SshApi,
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
import { defaultSettings, validateSettingsClient } from '@/lib/settings-schema';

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
    expect(toggle.textContent).toContain('Called 2 tool(s)');
    expect(toggle.textContent).toContain('vps_create_host');
    expect(toggle.textContent).toContain('read_skill');
    // Completed trace starts collapsed by default; expanding reveals read_skill badge row
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(toggle);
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
    // Group badges are localized into Chinese (not raw "navigation"/"settings"); Wave 20/21 auto-inject Subscriptions & Probe Hub items
    expect(screen.getAllByText('导航').length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText('设置').length).toBeGreaterThanOrEqual(1);

    // ArrowDown highlights injected Subscriptions item, second ArrowDown highlights Second Item and Enter executes it
    fireEvent.keyDown(input, { key: 'ArrowDown' });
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

  it('keeps Agent Reasoning collapsed by default during streaming and completion, and toggles cleanly on user click (#166)', () => {
    const baseMsg = {
      id: 'msg-reason-1',
      sessionId: 'sess-reason-1',
      seq: 1,
      role: 'assistant' as const,
      plainText: '检查完成。',
      createdAt: '2026-11-30T10:00:00Z',
      parts: [
        { type: 'reasoning' as const, text: '先读取节点画像，再核验端口与服务状态。' },
        { type: 'text' as const, text: '检查完成。' },
      ],
    };

    const { rerender } = render(
      <AgentMessageList
        sessionId="sess-reason-1"
        messages={[baseMsg]}
        streaming={true}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    // Default collapsed while streaming
    const toggle = screen.getByTestId('agent-reasoning-toggle-msg-reason-1');
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-msg-reason-1')).not.toBeInTheDocument();

    // Still collapsed once finished
    rerender(
      <AgentMessageList
        sessionId="sess-reason-1"
        messages={[baseMsg]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    expect(screen.getByTestId('agent-reasoning-toggle-msg-reason-1')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-msg-reason-1')).not.toBeInTheDocument();

    // Manual click expands & collapses cleanly
    fireEvent.click(screen.getByTestId('agent-reasoning-toggle-msg-reason-1'));
    expect(screen.getByTestId('agent-reasoning-toggle-msg-reason-1')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('agent-reasoning-body-msg-reason-1').textContent).toContain('先读取节点画像');

    fireEvent.click(screen.getByTestId('agent-reasoning-toggle-msg-reason-1'));
    expect(screen.getByTestId('agent-reasoning-toggle-msg-reason-1')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-msg-reason-1')).not.toBeInTheDocument();
  });

  it('keeps ToolTraceCollapsible default-collapsed while running & finished, showing active tool name and respecting manual toggle (#227)', () => {
    const runningCall = {
      type: 'tool-call' as const,
      toolCallId: 'tc-run-1',
      toolName: 'doc_fetch',
      status: 'running' as const,
      readOnly: true,
      args: { url: 'https://api.example.com/openapi.yaml' },
    };

    // 1. Starts collapsed while actively running and shows the exact active tool name in live row
    const { rerender, unmount } = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[runningCall]}
        toolResults={[]}
      />,
    );
    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    const liveRow = screen.getByTestId('agent-tool-live-row');
    expect(liveRow.textContent).toContain('正在调用');
    expect(liveRow.textContent).toContain('doc_fetch');

    // 2. Manual click expands timeline while running and stays open until user collapses it
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');

    // Transitioning to finished preserves user's manual open state and settles header
    rerender(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={false}
        toolCalls={[{ ...runningCall, status: 'ok', durationMs: 180 }]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'tc-run-1',
            toolName: 'doc_fetch',
            status: 'ok',
            result: { ok: true },
          },
        ]}
      />,
    );
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    const settledRow = screen.getByTestId('agent-tool-settled-row');
    expect(settledRow.textContent).toContain('已调用 1 个工具');
    expect(settledRow.textContent).toContain('doc_fetch');

    // Manual collapse closes timeline cleanly
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    unmount();

    // 3. Fresh finished turn defaults collapsed as well
    const { unmount: unmount2 } = render(
      <ToolTraceCollapsible
        locale="en-US"
        isOlderTurn={false}
        isStreaming={false}
        toolCalls={[{ ...runningCall, status: 'ok', durationMs: 240 }]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'tc-run-1',
            toolName: 'doc_fetch',
            status: 'ok',
            result: { ok: true },
          },
        ]}
      />,
    );
    const trigger2 = screen.getByTestId('agent-tool-trace-trigger');
    expect(trigger2).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByTestId('agent-tool-settled-row').textContent).toContain('Called 1 tool(s)');
    unmount2();
  });

  it('requires explicit Connect click in SshTerminalTab, re-attaches live sessions on return, and returns to idle on Disconnect (#167)', async () => {
    const hostA = makeHost({
      id: 'ssh-click-a',
      name: '东京节点-A',
      host: '203.0.113.55',
      port: 2222,
      username: 'ops',
      credRef: 'vault://ssh/click_a',
    });
    const hostB = makeHost({
      id: 'ssh-click-b',
      name: '新加坡节点-B',
      host: '2001:db8::99',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/click_b',
    });

    resetHostTerminal(hostA.id);
    resetHostTerminal(hostB.id);

    const openSpy = vi.spyOn(SshApi, 'openOrAttach').mockImplementation(async (hid) => ({
      sessionId: `pty_${hid}`,
      hostId: hid,
      hostName: hid,
      state: 'connected',
      reused: false,
      scrollback: 'Welcome\n',
      seq: 1,
      cols: 100,
      rows: 30,
    }));
    const closeSpy = vi.spyOn(SshApi, 'closeSession').mockResolvedValue();
    const onStateChanged = vi.fn();

    try {
      // 1. Initial render shows Ready-to-Connect idle panel and does NOT call OpenOrAttachPTY
      const { rerender, unmount } = render(
        <SshTerminalTab
          host={hostA}
          locale="zh-CN"
          mode="dark"
          fontSize={12}
          scrollback={5000}
          onSessionStateChanged={onStateChanged}
          onOpenVaultSettings={vi.fn()}
          onAskAgent={vi.fn()}
        />,
      );
      const idlePanel = screen.getByTestId('ssh-idle-connect-panel');
      expect(idlePanel.textContent).toContain('东京节点-A');
      expect(idlePanel.textContent).toContain('ops@203.0.113.55:2222');
      expect(idlePanel.textContent).toContain('vault://ssh/click_a');
      for (const monoEl of Array.from(idlePanel.querySelectorAll('.mono'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      expect(screen.queryByTestId(`ssh-xterm-${hostA.id}`)).not.toBeInTheDocument();
      expect(openSpy).toHaveBeenCalledTimes(0);

      // 2. Clicking Connect SSH opens PTY once and mounts xterm
      fireEvent.click(screen.getByTestId('ssh-connect-btn'));
      await screen.findByTestId(`ssh-xterm-${hostA.id}`);
      await waitFor(() => {
        expect(openSpy).toHaveBeenCalledTimes(1);
      });
      expect(screen.queryByTestId('ssh-idle-connect-panel')).not.toBeInTheDocument();

      // 3. Switching to unconnected hostB shows hostB Ready-to-Connect (IPv6 bracketed, 0 openOrAttach for hostB)
      rerender(
        <SshTerminalTab
          host={hostB}
          locale="zh-CN"
          mode="dark"
          fontSize={12}
          scrollback={5000}
          onSessionStateChanged={onStateChanged}
          onOpenVaultSettings={vi.fn()}
          onAskAgent={vi.fn()}
        />,
      );
      const idlePanelB = await screen.findByTestId('ssh-idle-connect-panel');
      expect(idlePanelB.textContent).toContain('root@[2001:db8::99]:22');
      expect(openSpy).toHaveBeenCalledTimes(1);

      // 4. Switching back in-place (hostB -> hostA) re-attaches live PTY AND preserves terminal + alert on remote disconnect
      rerender(
        <SshTerminalTab
          host={hostA}
          locale="zh-CN"
          mode="dark"
          fontSize={12}
          scrollback={5000}
          onSessionStateChanged={onStateChanged}
          onOpenVaultSettings={vi.fn()}
          onAskAgent={vi.fn()}
        />,
      );
      await screen.findByTestId(`ssh-xterm-${hostA.id}`);
      expect(screen.queryByTestId('ssh-idle-connect-panel')).not.toBeInTheDocument();
      expect(openSpy).toHaveBeenCalledTimes(1);

      // Remote server disconnect while viewing re-attached hostA must keep terminal & disconnected alert visible (not snap to idle panel)
      handleSshChunk({
        hostId: hostA.id,
        sessionId: `pty_${hostA.id}`,
        type: 'state',
        state: 'disconnected',
        error: 'remote peer closed session',
      });
      await screen.findByTestId('ssh-disconnected-alert');
      expect(screen.getByTestId(`ssh-xterm-${hostA.id}`)).toBeInTheDocument();
      expect(screen.queryByTestId('ssh-idle-connect-panel')).not.toBeInTheDocument();

      // Reconnecting from disconnected banner opens a new PTY
      fireEvent.click(screen.getByTestId('ssh-reconnect-btn'));
      await waitFor(() => {
        expect(openSpy).toHaveBeenCalledTimes(2);
      });

      // Unmounting & remounting tab on connected hostA re-attaches without calling openOrAttach again
      unmount();
      const { unmount: unmount2 } = render(
        <SshTerminalTab
          host={hostA}
          locale="zh-CN"
          mode="dark"
          fontSize={12}
          scrollback={5000}
          onSessionStateChanged={onStateChanged}
          onOpenVaultSettings={vi.fn()}
          onAskAgent={vi.fn()}
        />,
      );
      await screen.findByTestId(`ssh-xterm-${hostA.id}`);
      expect(screen.queryByTestId('ssh-idle-connect-panel')).not.toBeInTheDocument();
      expect(openSpy).toHaveBeenCalledTimes(2);

      // 5. Clicking Disconnect closes session and returns cleanly to Ready-to-Connect idle panel
      fireEvent.click(await screen.findByTestId('ssh-disconnect-btn'));
      await screen.findByTestId('ssh-idle-connect-panel');
      await waitFor(() => {
        expect(closeSpy).toHaveBeenCalledWith(`pty_${hostA.id}`);
      });
      expect(screen.queryByTestId(`ssh-xterm-${hostA.id}`)).not.toBeInTheDocument();
      expect(openSpy).toHaveBeenCalledTimes(2);
      unmount2();
    } finally {
      resetHostTerminal(hostA.id);
      resetHostTerminal(hostB.id);
    }
  });

  it('Wave 10 Track 3: renders PromptSuggestion cards/pills with highlight, MessageActionBar transient Copy checkmark feedback, and strict ASCII .mono', () => {
    vi.useFakeTimers();
    try {
      const onPick = vi.fn();
      const { container: suggestContainer, unmount: unmountSuggest } = render(
        <PromptSuggestionGroup data-testid="test-prompt-group">
          <PromptSuggestion
            variant="card"
            highlight="sing-box"
            data-testid="test-suggest-card"
            onClick={() => onPick('card')}
          >
            检查 sing-box 延迟与节点状态
          </PromptSuggestion>
          <PromptSuggestion
            variant="pill"
            size="sm"
            data-testid="test-suggest-pill"
            onClick={() => onPick('pill')}
          >
            Inspect DNS latency
          </PromptSuggestion>
        </PromptSuggestionGroup>,
      );

      const cardBtn = screen.getByTestId('test-suggest-card');
      expect(cardBtn).toHaveAttribute('data-variant', 'card');
      expect(cardBtn.className).toContain('motion-reduce:transition-none');
      expect(cardBtn.textContent).toBe('检查 sing-box 延迟与节点状态');
      fireEvent.click(cardBtn);
      fireEvent.click(screen.getByTestId('test-suggest-pill'));
      expect(onPick).toHaveBeenNthCalledWith(1, 'card');
      expect(onPick).toHaveBeenNthCalledWith(2, 'pill');
      expect(suggestContainer.querySelector('[data-slot="prompt-suggestion-group"]')).toBeInTheDocument();
      unmountSuggest();

      // MessageActionBar Copy feedback + Rewind & Edit / Fork streaming guards + strict ASCII .mono
      const onCopy = vi.fn();
      const onRewind = vi.fn();
      const onFork = vi.fn();
      const msg = {
        id: 'msg-act-1',
        sessionId: 'sess-act-1',
        seq: 2,
        role: 'assistant' as const,
        plainText: '巡检已完成，未发现异常。',
        providerId: 'magpie',
        modelId: 'qwen3-32b 中文测试',
        latencyMs: 1460,
        createdAt: '2026-11-30T10:00:00Z',
        parts: [{ type: 'text' as const, text: '巡检已完成，未发现异常。' }],
      };

      const { container: barContainer, rerender } = render(
        <TooltipProvider>
          <MessageActionBar
            message={msg}
            locale="zh-CN"
            streaming={true}
            isOlderTurn={false}
            onCopy={onCopy}
            onRewind={onRewind}
            onFork={onFork}
          />
        </TooltipProvider>,
      );

      // Rewind & Fork are disabled while streaming; Copy remains usable (all 3 actions present inside MessageActions)
      expect(barContainer.querySelector('[data-slot="message-actions"]')).toBeInTheDocument();
      expect(barContainer.querySelectorAll('[data-slot="message-action"]')).toHaveLength(3);
      expect(screen.getByTestId('agent-msg-rewind-msg-act-1')).toBeDisabled();
      expect(screen.getByTestId('agent-msg-fork-msg-act-1')).toBeDisabled();

      const copyBtn = screen.getByTestId('agent-msg-copy-msg-act-1');
      expect(copyBtn.textContent).toContain('复制');
      fireEvent.click(copyBtn);
      expect(onCopy).toHaveBeenCalledWith('巡检已完成，未发现异常。');
      expect(copyBtn.textContent).toContain('已复制');

      // Transient copied label resets cleanly after 1.5s
      act(() => {
        vi.advanceTimersByTime(1600);
      });
      rerender(
        <TooltipProvider>
          <MessageActionBar
            message={msg}
            locale="zh-CN"
            streaming={false}
            isOlderTurn={false}
            onCopy={onCopy}
            onRewind={onRewind}
            onFork={onFork}
          />
        </TooltipProvider>,
      );
      expect(screen.getByTestId('agent-msg-copy-msg-act-1').textContent).toContain('复制');
      expect(screen.getByTestId('agent-msg-rewind-msg-act-1')).not.toBeDisabled();
      expect(screen.getByTestId('agent-msg-fork-msg-act-1')).not.toBeDisabled();
      fireEvent.click(screen.getByTestId('agent-msg-rewind-msg-act-1'));
      fireEvent.click(screen.getByTestId('agent-msg-fork-msg-act-1'));
      expect(onRewind).toHaveBeenCalledWith(msg);
      expect(onFork).toHaveBeenCalledWith('msg-act-1');

      // Strict ASCII inside .mono metadata
      for (const monoEl of Array.from(barContainer.querySelectorAll('.mono'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      expect(barContainer.textContent).toContain('1.5s');
    } finally {
      vi.useRealTimers();
    }
  });

  it('Wave 12 Track 2: isolates AgentComposer local draft & IME composition, caps 600+ models in ModelPickerPopover, and displays ConnectorsTab learned endpoints', async () => {
    // 1. prompt-kit Loader & Message primitives render cleanly across variants/statuses
    const { unmount: unmountPrim } = render(
      <Message role="assistant" status="waiting" data-testid="w12-msg">
        <MessageContent>
          <Loader variant="typing" size="sm" data-testid="w12-loader-typing" />
          <Loader variant="wave" size="md" data-testid="w12-loader-wave" />
          <Loader variant="dots" size="sm" data-testid="w12-loader-dots" />
          <Loader variant="text-shimmer" text="Waiting..." data-testid="w12-loader-shimmer" />
        </MessageContent>
      </Message>,
    );
    expect(screen.getByTestId('w12-msg')).toHaveAttribute('data-message-status', 'waiting');
    expect(screen.getByTestId('w12-loader-typing')).toHaveAttribute('data-loader-variant', 'typing');
    expect(screen.getByTestId('w12-loader-wave')).toHaveAttribute('data-loader-variant', 'wave');
    expect(screen.getByTestId('w12-loader-dots')).toHaveAttribute('data-loader-variant', 'dots');
    expect(screen.getByTestId('w12-loader-shimmer')).toHaveAttribute('data-loader-variant', 'text-shimmer');
    unmountPrim();

    // 2. AgentComposer isolates draft locally (0 parent renders while typing) and guards IME composition
    let parentRenders = 0;
    const onSendSpy = vi.fn();
    function IsolatedParent() {
      parentRenders += 1;
      const [seed] = useState<{ nonce: number; text: string } | null>(null);
      return (
        <AgentComposer
          locale="zh-CN"
          settings={defaultSettings()}
          draftSeed={seed}
          hosts={[makeHost({ id: 'jp-01', name: 'JP-Edge-01' })]}
          workflows={[]}
          contextRefs={[]}
          magpie={{
            detected: true,
            endpoint: 'http://127.0.0.1:3425/v1',
            models: ['magpie/qwen3-32b'],
            latencyMs: 10,
          }}
          catalog={null}
          selectedProviderId="magpie-local"
          selectedModelId="magpie/qwen3-32b"
          streaming={false}
          onAddContextRef={vi.fn()}
          onRemoveContextRef={vi.fn()}
          onSelectModel={vi.fn()}
          onChangeAutonomy={vi.fn()}
          onOpenCapabilitiesModal={vi.fn()}
          onOpenAgentSettings={vi.fn()}
          onSend={onSendSpy}
          onStop={vi.fn()}
        />
      );
    }

    const { unmount: unmountComposer } = render(<IsolatedParent />);
    expect(parentRenders).toBe(1);
    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;

    // During IME composition, '@' does NOT open mention popover and parent never re-renders
    fireEvent.compositionStart(textarea);
    fireEvent.change(textarea, { target: { value: '@jp', selectionStart: 3 } });
    expect(screen.queryByTestId('agent-mention-popover')).not.toBeInTheDocument();
    expect(parentRenders).toBe(1);

    // After compositionEnd, mention popover resolves cleanly
    fireEvent.compositionEnd(textarea, { target: { value: '@jp', selectionStart: 3 } });
    expect(screen.getByTestId('agent-mention-popover')).toBeInTheDocument();

    // Typing regular prompt keeps parentRenders === 1, and clicking Send passes trimmed text & clears local draft
    fireEvent.change(textarea, { target: { value: '  检查节点延迟  ', selectionStart: 8 } });
    expect(parentRenders).toBe(1);
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    expect(onSendSpy).toHaveBeenCalledWith('检查节点延迟');
    expect(textarea.value).toBe('');
    unmountComposer();

    // 3. ModelPickerPopover shows ONLY configured/enabled providers, paginates at 10 per provider with explicit click-to-load-more, pins active selection, and never dumps unconfigured models.dev catalog (#236)
    const manyReadyModels = Array.from({ length: 125 }, (_, i) => `magpie/model-${String(i + 1).padStart(3, '0')}`);
    const manyDeepseekModels = Array.from({ length: 25 }, (_, i) => `deepseek-v${i + 1}`);
    const unconfiguredCatalogModels = Array.from({ length: 500 }, (_, i) => ({
      id: `cloud-model-${String(i + 1).padStart(3, '0')}`,
      providerId: 'openrouter',
      name: `Cloud Model ${i + 1}`,
      contextLen: 128000,
      outputLen: 8192,
      toolCall: true,
      reasoning: false,
      inputCost: 1,
      outputCost: 2,
    }));

    const pickerSettings = defaultSettings();
    pickerSettings.agent.providers.deepseek = {
      kind: 'openai-compat',
      endpoint: 'https://api.deepseek.com/v1',
      enabled: true,
      priority: 2,
      models: manyDeepseekModels,
    };
    const onOpenSettingsSpy = vi.fn();

    const { unmount: unmountPicker } = render(
      <ModelPickerPopover
        locale="en-US"
        settings={pickerSettings}
        magpie={{
          detected: true,
          endpoint: 'http://127.0.0.1:3425/v1',
          models: manyReadyModels,
          latencyMs: 8,
        }}
        catalog={{
          source: 'cache',
          syncedAt: '2026-11-30T10:00:00Z',
          providerCount: 1,
          modelCount: 500,
          providers: [
            {
              id: 'openrouter',
              name: 'OpenRouter',
              api: 'https://openrouter.ai/api/v1',
              models: unconfiguredCatalogModels,
            },
          ],
        }}
        selectedProviderId="magpie-local"
        selectedModelId="magpie/model-099"
        onSelectModel={vi.fn()}
        onConfigureInSettings={onOpenSettingsSpy}
      />,
    );

    // Closed: 0 option buttons mounted
    expect(document.querySelectorAll('[data-testid^="agent-model-option-"]')).toHaveLength(0);

    // Open: ONLY configured providers appear (zero unconfigured openrouter / disabled opencode-go), <= 10 models per provider (20 total)
    fireEvent.click(screen.getByTestId('agent-model-picker-trigger'));
    await screen.findByTestId('agent-model-search-input');
    expect(screen.queryByTestId('agent-model-group-openrouter')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-model-group-opencode-go')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-model-group-magpie-local')).toBeInTheDocument();
    expect(screen.getByTestId('agent-model-group-deepseek')).toBeInTheDocument();
    expect(document.querySelectorAll('[data-testid^="agent-model-option-"]')).toHaveLength(20);
    // Active selected model #099 is pinned into page 1
    expect(screen.getByTestId('agent-model-option-magpie-local-magpie/model-099')).toBeInTheDocument();
    expect(screen.getByTestId('agent-model-load-more-magpie-local').textContent).toContain('115 remaining');
    expect(screen.getByTestId('agent-model-load-more-deepseek').textContent).toContain('15 remaining');

    // Explicit click on Load More reveals next 15 models cleanly (10 -> 25 in magpie-local)
    fireEvent.click(screen.getByTestId('agent-model-load-more-magpie-local'));
    expect(screen.getByTestId('agent-model-load-more-magpie-local').textContent).toContain('100 remaining');
    expect(document.querySelectorAll('[data-testid^="agent-model-option-"]')).toHaveLength(35);

    // Searching filters ONLY configured providers (finds configured #120; never surfaces unconfigured openrouter)
    fireEvent.change(screen.getByTestId('agent-model-search-input'), {
      target: { value: 'model-120' },
    });
    expect(await screen.findByTestId('agent-model-option-magpie-local-magpie/model-120')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('agent-model-search-input'), {
      target: { value: 'cloud-model-499' },
    });
    expect(await screen.findByTestId('agent-model-empty-search')).toBeInTheDocument();

    // Footer button opens Settings -> Models & AI
    fireEvent.click(screen.getByTestId('agent-model-configure-settings-btn'));
    expect(onOpenSettingsSpy).toHaveBeenCalledTimes(1);
    unmountPicker();

    // 4. ConnectorsTab learned endpoints & linked playbook UI + Go↔TS schema parity validation
    const learnedConnector = {
      id: 'narwhal-cloud',
      name: '独角鲸云',
      baseUrl: 'https://api.narwhal.example/v2',
      allowedHosts: ['api.narwhal.example'],
      authType: 'bearer',
      secretRef: 'vault://connector/narwhal-cloud',
      docUrl: 'https://api.narwhal.example/openapi.yaml',
      playbookSkill: 'narwhal-cloud',
      endpoints: [
        { method: 'GET', path: '/vms', summary: '列出所有云主机' },
        { method: 'POST', path: '/vms/{id}/reboot', summary: '重启指定主机' },
      ],
      enabled: true,
    };
    vi.spyOn(ConnectorsApi, 'list').mockResolvedValue([learnedConnector]);

    const settingsWithConn = { ...defaultSettings(), connectors: [learnedConnector] };
    expect(validateSettingsClient(settingsWithConn).valid).toBe(true);

    // Invalid endpoint method / >64 endpoints / bad playbook slug rejected by schema parity
    const invalidConnSettings = {
      ...defaultSettings(),
      connectors: [
        {
          ...learnedConnector,
          playbookSkill: '../evil',
          endpoints: [{ method: 'TRACE', path: 'https://evil.com/x' }],
        },
      ],
    };
    const invalidRes = validateSettingsClient(invalidConnSettings);
    expect(invalidRes.valid).toBe(false);
    expect(invalidRes.errors.join(' ')).toContain('playbookSkill');
    expect(invalidRes.errors.join(' ')).toContain('method');
    expect(invalidRes.errors.join(' ')).toContain('path');

    const { container: connContainer } = render(
      <ConnectorsTab
        settings={settingsWithConn}
        locale="zh-CN"
        onConnectorsMutated={vi.fn()}
      />,
    );
    expect(await screen.findByTestId('connector-playbook-narwhal-cloud')).toHaveTextContent('narwhal-cloud');
    const epToggle = screen.getByTestId('connector-endpoints-toggle-narwhal-cloud');
    expect(epToggle).toHaveAttribute('aria-expanded', 'false');
    expect(epToggle.textContent).toContain('已学习 2 个接口');

    // Expanding shows learned endpoints cleanly with strict ASCII .mono
    fireEvent.click(epToggle);
    const epList = await screen.findByTestId('connector-endpoints-list-narwhal-cloud');
    expect(epList.textContent).toContain('GET');
    expect(epList.textContent).toContain('/vms');
    expect(epList.textContent).toContain('POST');
    expect(epList.textContent).toContain('/vms/{id}/reboot');
    expect(epList.textContent).toContain('列出所有云主机');
    for (const monoEl of Array.from(connContainer.querySelectorAll('.mono'))) {
      expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
    }
  });

  it('Wave 13 Track 2: delivers authentic prompt-kit Reasoning/Tool/CodeBlock/PromptInput primitives, sleek AgentComposer, and multi-turn Rewind-to-Composer preserving Fork', async () => {
    // 1. prompt-kit Reasoning, Tool & CodeBlock primitives default collapsed, lazy-mount, and uphold strict ASCII .mono
    const { container: primContainer, unmount: unmountPrim } = render(
      <div>
        <Reasoning isStreaming={true} data-testid="w13-reasoning">
          <ReasoningTrigger data-testid="w13-reasoning-trigger">思考中</ReasoningTrigger>
          <ReasoningContent data-testid="w13-reasoning-content">检查路由链路详情</ReasoningContent>
        </Reasoning>
        <Tool status="running" data-testid="w13-tool">
          <ToolHeader data-testid="w13-tool-header">正在调用 ssh_exec</ToolHeader>
          <ToolContent data-testid="w13-tool-content">
            <CodeBlock>
              <CodeBlockGroup>
                <span className="mono">bash</span>
              </CodeBlockGroup>
              <CodeBlockCode code={'echo "ok"\n# 中文备注'} language="bash" />
            </CodeBlock>
          </ToolContent>
        </Tool>
      </div>,
    );

    expect(screen.getByTestId('w13-reasoning')).toHaveAttribute('data-slot', 'reasoning');
    expect(screen.getByTestId('w13-reasoning-trigger')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('检查路由链路详情')).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId('w13-reasoning-trigger'));
    expect(screen.getByTestId('w13-reasoning-trigger')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('检查路由链路详情')).toBeInTheDocument();

    expect(screen.getByTestId('w13-tool')).toHaveAttribute('data-tool-status', 'running');
    expect(screen.getByTestId('w13-tool-header')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('bash')).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId('w13-tool-header'));
    expect(screen.getByTestId('w13-tool-header')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('bash')).toBeInTheDocument();
    for (const monoEl of Array.from(primContainer.querySelectorAll('.mono'))) {
      expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
    }
    unmountPrim();

    // 2. Sleek AgentComposer: rounded-[22px], no border-t divider, omits empty context row, circular + inside PromptInputActions
    const { container: compContainer, rerender: rerenderComp, unmount: unmountComp } = render(
      <TooltipProvider>
        <AgentComposer
          locale="zh-CN"
          settings={defaultSettings()}
          draftSeed={null}
          hosts={[makeHost({ id: 'jp-01', name: 'JP-Edge-01' })]}
          workflows={[]}
          contextRefs={[]}
          magpie={null}
          catalog={null}
          selectedProviderId="magpie-local"
          selectedModelId="magpie-default"
          streaming={false}
          onAddContextRef={vi.fn()}
          onRemoveContextRef={vi.fn()}
          onSelectModel={vi.fn()}
          onChangeAutonomy={vi.fn()}
          onOpenCapabilitiesModal={vi.fn()}
          onOpenAgentSettings={vi.fn()}
          onSend={vi.fn()}
          onStop={vi.fn()}
        />
      </TooltipProvider>,
    );

    const promptRoot = compContainer.querySelector('[data-slot="prompt-input"]') as HTMLElement;
    const promptActions = compContainer.querySelector('[data-slot="prompt-input-actions"]') as HTMLElement;
    expect(promptRoot.className).toContain('rounded-[22px]');
    expect(promptActions.className).not.toContain('border-t');
    // No empty top context row when zero chips are attached
    expect(screen.queryByTestId('agent-context-row')).not.toBeInTheDocument();
    // Circular '+' context trigger sits inside bottom PromptInputActions
    const addCtxBtn = screen.getByTestId('agent-add-context-btn');
    expect(promptActions.contains(addCtxBtn)).toBe(true);

    // Once a contextRef is attached, agent-context-row appears cleanly
    rerenderComp(
      <TooltipProvider>
        <AgentComposer
          locale="zh-CN"
          settings={defaultSettings()}
          draftSeed={null}
          hosts={[makeHost({ id: 'jp-01', name: 'JP-Edge-01' })]}
          workflows={[]}
          contextRefs={[{ type: 'host', id: 'jp-01', label: 'JP-Edge-01' }]}
          magpie={null}
          catalog={null}
          selectedProviderId="magpie-local"
          selectedModelId="magpie-default"
          streaming={false}
          onAddContextRef={vi.fn()}
          onRemoveContextRef={vi.fn()}
          onSelectModel={vi.fn()}
          onChangeAutonomy={vi.fn()}
          onOpenCapabilitiesModal={vi.fn()}
          onOpenAgentSettings={vi.fn()}
          onSend={vi.fn()}
          onStop={vi.fn()}
        />
      </TooltipProvider>,
    );
    expect(screen.getByTestId('agent-context-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-context-row').textContent).toContain('JP-Edge-01');
    unmountComp();

    // 3. Multi-turn Rewind-to-Composer in AgentDrawer truncates target + subsequent turns, restores prompt & contextRefs, and keeps Fork
    const sessionMeta = {
      id: 'sess-w13-rewind',
      title: 'Wave 13 Rewind Test',
      category: 'manual' as const,
      pinned: false,
      archived: false,
      unread: false,
      hostIds: ['jp-01'],
      providerId: 'magpie-local',
      modelId: 'magpie-default',
      messageCount: 6,
      createdAt: '2026-11-30T10:00:00Z',
      updatedAt: '2026-11-30T10:05:00Z',
    };
    const initialMessages = [
      {
        id: 'u1',
        sessionId: 'sess-w13-rewind',
        seq: 1,
        role: 'user' as const,
        plainText: '第一轮：检查基础连通性',
        createdAt: '2026-11-30T10:00:01Z',
        parts: [{ type: 'text' as const, text: '第一轮：检查基础连通性' }],
      },
      {
        id: 'a1',
        sessionId: 'sess-w13-rewind',
        seq: 2,
        role: 'assistant' as const,
        plainText: '第一轮回复：基础连通性正常。',
        createdAt: '2026-11-30T10:00:02Z',
        parts: [{ type: 'text' as const, text: '第一轮回复：基础连通性正常。' }],
      },
      {
        id: 'u2',
        sessionId: 'sess-w13-rewind',
        seq: 3,
        role: 'user' as const,
        plainText: '第二轮：分析节点延迟抖动',
        contextRefs: [{ type: 'host' as const, id: 'jp-01', label: 'JP-Edge-01' }],
        createdAt: '2026-11-30T10:01:01Z',
        parts: [{ type: 'text' as const, text: '第二轮：分析节点延迟抖动' }],
      },
      {
        id: 'a2',
        sessionId: 'sess-w13-rewind',
        seq: 4,
        role: 'assistant' as const,
        plainText: '第二轮回复：已检测到晚高峰抖动。',
        createdAt: '2026-11-30T10:01:02Z',
        parts: [{ type: 'text' as const, text: '第二轮回复：已检测到晚高峰抖动。' }],
      },
      {
        id: 'u3',
        sessionId: 'sess-w13-rewind',
        seq: 5,
        role: 'user' as const,
        plainText: '第三轮：生成切换方案',
        createdAt: '2026-11-30T10:02:01Z',
        parts: [{ type: 'text' as const, text: '第三轮：生成切换方案' }],
      },
      {
        id: 'a3',
        sessionId: 'sess-w13-rewind',
        seq: 6,
        role: 'assistant' as const,
        plainText: '第三轮回复：建议切换至备用线路。',
        createdAt: '2026-11-30T10:02:02Z',
        parts: [{ type: 'text' as const, text: '第三轮回复：建议切换至备用线路。' }],
      },
    ];
    let currentMessages = [...initialMessages];

    vi.spyOn(AgentApi, 'listSessions').mockImplementation(async () => [
      { ...sessionMeta, messageCount: currentMessages.length },
    ]);
    vi.spyOn(AgentApi, 'getSession').mockImplementation(async () => ({
      session: { ...sessionMeta, messageCount: currentMessages.length },
      messages: [...currentMessages],
    }));
    const rewindSpy = vi.spyOn(AgentApi, 'rewindSession').mockImplementation(async (_sid, fromId) => {
      const cutIdx = currentMessages.findIndex((m) => m.id === fromId);
      currentMessages = cutIdx >= 0 ? currentMessages.slice(0, cutIdx) : currentMessages;
      return {
        session: { ...sessionMeta, messageCount: currentMessages.length },
        messages: [...currentMessages],
      };
    });

    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost({ id: 'jp-01', name: 'JP-Edge-01' })]);
    render(
      <TooltipProvider>
        <AgentDrawer
          open={true}
          settings={defaultSettings()}
          locale="zh-CN"
          onClose={vi.fn()}
          onOpenAgentSettings={vi.fn()}
        />
      </TooltipProvider>,
    );

    // Open History and select the 3-turn session through the real user flow
    fireEvent.click(await screen.findByTestId('agent-history-toggle-btn'));
    const histCard = await screen.findByTestId('agent-history-card-sess-w13-rewind');
    fireEvent.click(within(histCard).getByText('Wave 13 Rewind Test'));

    await screen.findByTestId('agent-msg-rewind-a2');
    // Fork remains available on assistant messages (#253)
    expect(screen.getByTestId('agent-msg-fork-a2')).toBeInTheDocument();
    expect(screen.getByTestId('agent-msg-user-u3')).toBeInTheDocument();

    // Clicking Rewind & Edit on turn 2 assistant truncates turns 2 & 3, restores turn 2 prompt + @JP-Edge-01 contextRef
    fireEvent.click(screen.getByTestId('agent-msg-rewind-a2'));
    await waitFor(() => {
      expect(rewindSpy).toHaveBeenCalledWith('sess-w13-rewind', 'u2');
    });
    const drawerTextarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    await waitFor(() => {
      expect(drawerTextarea.value).toBe('第二轮：分析节点延迟抖动');
    });
    expect(screen.getByTestId('agent-context-row').textContent).toContain('JP-Edge-01');
    expect(screen.getByTestId('agent-msg-user-u1')).toBeInTheDocument();
    expect(screen.getByTestId('agent-msg-fork-a1')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-msg-user-u2')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-msg-user-u3')).not.toBeInTheDocument();

    // Clicking subtle hover Rewind on turn 1 user bubble rewinds turn 1 back into composer as well
    fireEvent.click(screen.getByTestId('agent-user-rewind-u1'));
    await waitFor(() => {
      expect(rewindSpy).toHaveBeenCalledWith('sess-w13-rewind', 'u1');
    });
    await waitFor(() => {
      expect(drawerTextarea.value).toBe('第一轮：检查基础连通性');
    });
    expect(screen.queryByTestId('agent-msg-user-u1')).not.toBeInTheDocument();
  });
});
