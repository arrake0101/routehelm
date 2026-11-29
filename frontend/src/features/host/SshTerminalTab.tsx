import { BotIcon, KeyRoundIcon, PowerOffIcon, RefreshCwIcon, TerminalIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { Alert, Badge, Button } from '@/components/ui';
import { SshApi, type HostRecord } from '@/lib/bridge';
import { formatHostPort } from '@/lib/host-format';
import { translate } from '@/lib/i18n';
import {
  attachHostTerminal,
  disconnectHostTerminal,
  getSelectionOrTail,
  sendRawInput,
  type PtyConnectionState,
} from './sshSessionPool';

export interface SshTerminalTabProps {
  host: HostRecord;
  locale: string;
  mode: 'light' | 'dark';
  fontSize: number;
  scrollback: number;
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
  const lastReconnectRef = useRef<{ hostId: string; tick: number }>({
    hostId: host.id,
    tick: 0,
  });
  const [ptyState, setPtyState] = useState<PtyConnectionState>('connecting');
  const [ptyError, setPtyError] = useState<string | undefined>();
  const [reconnectTick, setReconnectTick] = useState(0);

  // Decoupled from mode/fontSize so theme/font updates happen in-place via updateAllTerminalsTheme without DOM re-append
  useEffect(() => {
    const el = mountRef.current;
    if (!el) return;
    let cleanup: (() => void) | undefined;
    let cancelled = false;
    const isExplicitReconnect =
      lastReconnectRef.current.hostId === host.id && reconnectTick > lastReconnectRef.current.tick;
    lastReconnectRef.current = { hostId: host.id, tick: reconnectTick };

    void attachHostTerminal(host.id, el, {
      fontSize: fontSizeRef.current,
      scrollback,
      mode: modeRef.current,
      forceReconnect: isExplicitReconnect,
      onState: (st, err) => {
        if (cancelled) return;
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
  }, [host.id, scrollback, reconnectTick]);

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
          {ptyState === 'connected' ? (
            <Button
              size="xs"
              variant="outline"
              aria-label={t('host.ssh.disconnect')}
              data-testid="ssh-disconnect-btn"
              onClick={() => {
                void disconnectHostTerminal(host.id)
                  .then(() => onSessionStateChanged())
                  .catch(() => {});
              }}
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
              onClick={() => setReconnectTick((v) => v + 1)}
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
              onClick={() => setReconnectTick((v) => v + 1)}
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
