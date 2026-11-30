import { BotIcon, KeyRoundIcon, PowerOffIcon, RefreshCwIcon, TerminalIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { Alert, Badge, Button } from '@/components/ui';
import { SshApi, type HostRecord } from '@/lib/bridge';
import { formatHostPort, formatUserHostPort } from '@/lib/host-format';
import { stripCjkInMono, translate } from '@/lib/i18n';
import {
  attachHostTerminal,
  disconnectHostTerminal,
  getHostTerminalSnapshot,
  getSelectionOrTail,
  hasHostTerminalEntry,
  sendRawInput,
  type PtyConnectionState,
} from './sshSessionPool';

export interface SshTerminalTabProps {
  host: HostRecord;
  locale: string;
  mode: 'light' | 'dark';
  fontSize: number;
  scrollback: number;
  hasBackendActiveSession?: boolean;
  onSessionStateChanged: () => void;
  onOpenVaultSettings: () => void;
  onAskAgent: (payload: { hostIds: string[]; prompt: string }) => void;
}

const QUICK_COMMANDS = [
  'ss -tulnp',
  'journalctl -u sing-box -n 30',
  'df -h',
  'uname -r && echo $USER',
];

export function SshTerminalTab({
  host,
  locale,
  mode,
  fontSize,
  scrollback,
  hasBackendActiveSession = false,
  onSessionStateChanged,
  onOpenVaultSettings,
  onAskAgent,
}: SshTerminalTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const mountRef = useRef<HTMLDivElement | null>(null);
  const onSessionStateChangedRef = useRef(onSessionStateChanged);
  onSessionStateChangedRef.current = onSessionStateChanged;
  const modeRef = useRef(mode);
  modeRef.current = mode;
  const fontSizeRef = useRef(fontSize);
  fontSizeRef.current = fontSize;
  const manualDisconnectRef = useRef(false);
  const lastHandledNonceRef = useRef(0);

  const poolSnap = getHostTerminalSnapshot(host.id);
  const hasLocalEntry = hasHostTerminalEntry(host.id);
  const [activeHostId, setActiveHostId] = useState<string>(() =>
    poolSnap.hasActiveSession || (!hasLocalEntry && hasBackendActiveSession) ? host.id : '',
  );
  const [ptyState, setPtyState] = useState<PtyConnectionState>(() => {
    if (poolSnap.hasActiveSession) return poolSnap.state;
    if (!hasLocalEntry && hasBackendActiveSession) return 'connecting';
    return 'idle';
  });
  const [ptyError, setPtyError] = useState<string | undefined>(() =>
    poolSnap.hasActiveSession ? poolSnap.error : undefined,
  );
  const [connectRequest, setConnectRequest] = useState<{
    hostId: string;
    nonce: number;
    force: boolean;
  }>({ hostId: '', nonce: 0, force: false });

  const shouldShowTerminal =
    activeHostId === host.id ||
    poolSnap.hasActiveSession ||
    (!hasLocalEntry && hasBackendActiveSession);

  useEffect(() => {
    const snap = getHostTerminalSnapshot(host.id);
    const hasEntry = hasHostTerminalEntry(host.id);
    if (snap.hasActiveSession || (!hasEntry && hasBackendActiveSession)) {
      setActiveHostId(host.id);
    } else {
      setActiveHostId((cur) => (cur && cur !== host.id ? '' : cur));
    }
  }, [host.id, hasBackendActiveSession]);

  // Decoupled from mode/fontSize so theme/font updates happen in-place via updateAllTerminalsTheme without DOM re-append
  useEffect(() => {
    if (!shouldShowTerminal) {
      setPtyState('idle');
      setPtyError(undefined);
      return;
    }
    const el = mountRef.current;
    if (!el) return;
    let cleanup: (() => void) | undefined;
    let cancelled = false;
    const isExplicitConnect =
      connectRequest.hostId === host.id &&
      connectRequest.force &&
      connectRequest.nonce > lastHandledNonceRef.current;
    if (connectRequest.hostId === host.id && connectRequest.nonce > lastHandledNonceRef.current) {
      lastHandledNonceRef.current = connectRequest.nonce;
    }

    void attachHostTerminal(host.id, el, {
      fontSize: fontSizeRef.current,
      scrollback,
      mode: modeRef.current,
      forceReconnect: isExplicitConnect,
      onState: (st, err) => {
        if (cancelled || manualDisconnectRef.current) return;
        setPtyState(st);
        setPtyError(err);
        if (st !== 'connecting') {
          onSessionStateChangedRef.current();
        }
      },
    })
      .then((unsub) => {
        if (cancelled) unsub();
        else cleanup = unsub;
      })
      .catch(() => {});

    return () => {
      cancelled = true;
      cleanup?.();
    };
  }, [host.id, scrollback, shouldShowTerminal, connectRequest]);

  const handleConnectClick = () => {
    setActiveHostId(host.id);
    setPtyState('connecting');
    setPtyError(undefined);
    setConnectRequest((prev) => ({
      hostId: host.id,
      nonce: prev.nonce + 1,
      force: true,
    }));
  };

  const handleDisconnectClick = () => {
    manualDisconnectRef.current = true;
    const pending = disconnectHostTerminal(host.id);
    manualDisconnectRef.current = false;
    setActiveHostId('');
    setPtyState('idle');
    setPtyError(undefined);
    void pending
      .catch(() => {})
      .finally(() => {
        onSessionStateChangedRef.current();
      });
  };

  const stateLabel = (st: PtyConnectionState): string => {
    if (st === 'connected') return t('host.ssh.state.connected');
    if (st === 'connecting') return t('host.ssh.connecting');
    if (st === 'auth_failed') return t('host.ssh.state.authFailed');
    if (st === 'disconnected') return t('host.header.disconnected');
    return t('host.ssh.state.idle');
  };

  const handleSendToAgent = async () => {
    const { text, lineCount } = getSelectionOrTail(host.id, 30);
    const fallback =
      text ||
      t('host.ssh.agentFallbackPrompt', {
        name: host.name,
        target: formatHostPort(host.host, host.port),
      });
    let scrubbed = fallback;
    try {
      scrubbed = await SshApi.prepareAgentDiagnostic(host.id, fallback);
    } catch {
      // fall back to local excerpt on transient IPC/HTTP error
    }
    onAskAgent({
      hostIds: [host.id],
      prompt: `${t('host.ssh.agentLinesHeader', { name: host.name, count: lineCount || 1 })}\n${scrubbed}`,
    });
  };

  if (!shouldShowTerminal) {
    const targetAddr = stripCjkInMono(formatUserHostPort(host.username, host.host, host.port));
    const safeCredRef = host.credRef ? stripCjkInMono(host.credRef) : '';
    return (
      <div className="flex flex-1 flex-col items-center justify-center p-6" data-testid="host-ssh-tab">
        <div
          className="flex w-full max-w-[440px] flex-col items-center rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] p-6 text-center shadow-[var(--rh-shadow-sm)]"
          data-testid="ssh-idle-connect-panel"
        >
          <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-primary)]">
            <TerminalIcon className="h-5 w-5" aria-hidden="true" />
          </div>
          <div className="text-[11px] font-medium text-[var(--rh-text-muted)]">
            {t('host.ssh.idleTitle')}
          </div>
          <h3 className="mt-1 text-[15px] font-semibold text-[var(--rh-text-primary)]">
            {host.name}
          </h3>
          <div className="mt-2.5 flex flex-wrap items-center justify-center gap-1.5">
            {targetAddr && (
              <Badge variant="neutral" className="mono">
                {targetAddr}
              </Badge>
            )}
            {safeCredRef ? (
              <Badge variant="primary" className="mono gap-1">
                <KeyRoundIcon className="h-3 w-3" />
                <span>{safeCredRef}</span>
              </Badge>
            ) : (
              <Badge variant="neutral" className="gap-1">
                <KeyRoundIcon className="h-3 w-3" />
                <span>{t('host.overview.unbound')}</span>
              </Badge>
            )}
          </div>
          <p className="mt-3 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
            {t('host.ssh.idleDesc')}
          </p>
          <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
            <Button
              size="sm"
              variant="primary"
              aria-label={t('host.ssh.connectBtn')}
              data-testid="ssh-connect-btn"
              onClick={handleConnectClick}
            >
              <TerminalIcon className="h-3.5 w-3.5" />
              <span>{t('host.ssh.connectBtn')}</span>
            </Button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-1 flex-col gap-2.5 p-3.5" data-testid="host-ssh-tab">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[11.5px] font-medium text-[var(--rh-text-muted)]">
            {t('host.ssh.quickCmds')}:
          </span>
          {QUICK_COMMANDS.map((cmd) => (
            <Button
              key={cmd}
              size="xs"
              variant="outline"
              aria-label={cmd}
              className="mono"
              disabled={ptyState !== 'connected'}
              onClick={() => sendRawInput(host.id, `${cmd}\n`)}
            >
              {cmd}
            </Button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <Badge
            variant={
              ptyState === 'connected'
                ? 'success'
                : ptyState === 'auth_failed'
                  ? 'danger'
                  : 'warning'
            }
            data-testid="ssh-pty-state-badge"
            data-pty-state={ptyState}
          >
            <TerminalIcon className="h-3 w-3" />
            <span>{stateLabel(ptyState)}</span>
          </Badge>
          <Button
            size="xs"
            variant="outline"
            aria-label={t('host.ssh.interrupt')}
            disabled={ptyState !== 'connected'}
            onClick={() => sendRawInput(host.id, '\x03')}
          >
            Ctrl+C
          </Button>
          {ptyState === 'connected' || ptyState === 'connecting' ? (
            <Button
              size="xs"
              variant="outline"
              aria-label={t('host.ssh.disconnect')}
              data-testid="ssh-disconnect-btn"
              onClick={handleDisconnectClick}
            >
              <PowerOffIcon className="h-3 w-3" />
              <span>{t('host.ssh.disconnect')}</span>
            </Button>
          ) : (
            <Button
              size="xs"
              variant="primary"
              aria-label={t('host.header.reconnect')}
              data-testid="ssh-reconnect-btn"
              onClick={handleConnectClick}
            >
              <RefreshCwIcon className="h-3 w-3" />
              <span>{t('host.header.reconnect')}</span>
            </Button>
          )}
          <Button
            size="xs"
            variant="agent"
            aria-label={t('host.ssh.sendToAgent')}
            data-testid="ssh-send-agent-btn"
            onClick={() => void handleSendToAgent()}
          >
            <BotIcon className="h-3 w-3" />
            <span>{t('host.ssh.sendToAgent')}</span>
          </Button>
        </div>
      </div>

      {ptyState === 'auth_failed' && (
        <Alert variant="danger" data-testid="ssh-auth-failed-alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              {t('host.ssh.authFailed')} {ptyError ? `(${ptyError})` : ''}
            </span>
            <Button
              size="xs"
              variant="outline"
              aria-label={t('host.ssh.editCredential')}
              onClick={onOpenVaultSettings}
            >
              <KeyRoundIcon className="h-3 w-3" />
              <span>{t('host.ssh.editCredential')}</span>
            </Button>
          </div>
        </Alert>
      )}

      {ptyState === 'disconnected' && (
        <Alert variant="warning" data-testid="ssh-disconnected-alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              {t('host.ssh.disconnectedBanner')} {ptyError ? `(${ptyError})` : ''}
            </span>
            <Button
              size="xs"
              variant="primary"
              aria-label={t('host.header.reconnect')}
              onClick={handleConnectClick}
            >
              {t('host.header.reconnect')}
            </Button>
          </div>
        </Alert>
      )}

      <div
        ref={mountRef}
        className="rh-term-xterm"
        aria-label={t('host.ssh.terminalAria', { name: host.name })}
        data-testid={`ssh-xterm-${host.id}`}
      />
    </div>
  );
}
