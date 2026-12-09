import '@xterm/xterm/css/xterm.css';
import {
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  Columns2Icon,
  KeyRoundIcon,
  Loader2Icon,
  PencilIcon,
  PlusIcon,
  PowerOffIcon,
  RadioIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  TerminalIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { HostsApi, SettingsApi, SshApi, type HostRecord } from '@/lib/bridge';
import { formatHostPort, formatUserHostPort, isHostKeyMismatchError } from '@/lib/host-format';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { DEFAULT_TERMINAL_SNIPPETS, type TerminalSnippet } from '@/lib/settings-schema';
import {
  attachHostTerminal,
  disconnectHostTerminal,
  fitHostTerminal,
  getHostTerminalSnapshot,
  getSelectionOrTail,
  hasHostTerminalEntry,
  sendRawInput,
  sendRawInputToHosts,
  setBroadcastHostGroup,
  type PtyConnectionState,
} from './sshSessionPool';

export interface SshTerminalTabProps {
  host: HostRecord;
  hosts?: HostRecord[];
  snippets?: TerminalSnippet[];
  activeSshHostIds?: string[];
  locale: string;
  mode: 'light' | 'dark';
  fontSize: number;
  scrollback: number;
  hasBackendActiveSession?: boolean;
  onSessionStateChanged: () => void;
  onOpenVaultSettings: () => void;
  onAskAgent: (payload: { hostIds: string[]; prompt: string }) => void;
  onSaveSnippets?: (snippets: TerminalSnippet[]) => Promise<void> | void;
}

const SNIPPET_SECRET_RE = /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|sk-[A-Za-z0-9_-]{20,}/;
const MAX_SNIPPETS = 64;

function validateSnippetDraft(
  label: string,
  command: string,
  t: (k: string, vars?: Record<string, string | number>) => string,
): string | null {
  const trimmedLabel = label.trim();
  const trimmedCmd = command.trim();
  if (!trimmedLabel || !trimmedCmd || trimmedCmd.length > 1024 || trimmedCmd.includes('\0')) {
    return t('host.ssh.snippetErrRequired');
  }
  if (SNIPPET_SECRET_RE.test(trimmedCmd)) {
    return t('host.ssh.snippetErrSecret');
  }
  return null;
}

interface SshSecondaryPaneProps {
  host: HostRecord;
  otherHosts: HostRecord[];
  locale: string;
  mode: 'light' | 'dark';
  fontSize: number;
  scrollback: number;
  hasBackendActiveSession: boolean;
  onSelectHost: (hostId: string) => void;
  onCloseSplit: () => void;
  onOpenVaultSettings: () => void;
  onSessionStateChanged: () => void;
  onPtyStateChange: (state: PtyConnectionState) => void;
}

function SshSecondaryPane({
  host,
  otherHosts,
  locale,
  mode,
  fontSize,
  scrollback,
  hasBackendActiveSession,
  onSelectHost,
  onCloseSplit,
  onOpenVaultSettings,
  onSessionStateChanged,
  onPtyStateChange,
}: SshSecondaryPaneProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const mountRef = useRef<HTMLDivElement | null>(null);
  const onSessionStateChangedRef = useRef(onSessionStateChanged);
  onSessionStateChangedRef.current = onSessionStateChanged;
  const onPtyStateChangeRef = useRef(onPtyStateChange);
  onPtyStateChangeRef.current = onPtyStateChange;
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
  const [engineLoading, setEngineLoading] = useState(false);
  const [resettingHostKey, setResettingHostKey] = useState(false);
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

  useEffect(() => {
    onPtyStateChangeRef.current(ptyState);
  }, [ptyState]);

  useEffect(() => {
    if (!shouldShowTerminal) {
      setPtyState('idle');
      setPtyError(undefined);
      setEngineLoading(false);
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
      onEngineLoading: (loading) => {
        if (!cancelled) setEngineLoading(loading);
      },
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

  const handleTrustNewHostKey = async () => {
    if (resettingHostKey) return;
    setResettingHostKey(true);
    try {
      await HostsApi.resetHostKey(host.id);
      handleConnectClick();
    } catch (e) {
      setPtyError(e instanceof Error ? e.message : String(e));
    } finally {
      setResettingHostKey(false);
    }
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

  const targetAddr = stripCjkInMono(formatUserHostPort(host.username, host.host, host.port));

  return (
    <div
      className="flex min-h-[280px] min-w-0 flex-1 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2"
      data-testid="ssh-split-pane"
      data-split-host-id={host.id}
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          <Select value={host.id} onValueChange={(v) => v && onSelectHost(v)}>
            <SelectTrigger
              aria-label={t('host.ssh.splitSelectHost')}
              data-testid="ssh-split-host-select"
              className="h-7 min-w-[140px] max-w-[220px] text-[11.5px]"
            >
              <SelectValue>{host.name}</SelectValue>
            </SelectTrigger>
            <SelectPopup>
              {otherHosts.map((h) => (
                <SelectItem key={h.id} value={h.id}>
                  {h.name}
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>
          <Badge
            variant={
              ptyState === 'connected'
                ? 'success'
                : ptyState === 'auth_failed'
                  ? 'danger'
                  : ptyState === 'idle'
                    ? 'neutral'
                    : 'warning'
            }
            data-testid="ssh-split-pty-state-badge"
            data-pty-state={ptyState}
          >
            <TerminalIcon className="h-3 w-3" />
            <span>{stateLabel(ptyState)}</span>
          </Badge>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {shouldShowTerminal &&
            (ptyState === 'connected' || ptyState === 'connecting' ? (
              <Button
                size="xs"
                variant="outline"
                aria-label={t('host.ssh.disconnect')}
                data-testid="ssh-split-disconnect-btn"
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
                data-testid="ssh-split-reconnect-btn"
                onClick={handleConnectClick}
              >
                <RefreshCwIcon className="h-3 w-3" />
                <span>{t('host.header.reconnect')}</span>
              </Button>
            ))}
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('host.ssh.closeSplit')}
            data-testid="ssh-split-close-btn"
            onClick={onCloseSplit}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      {!shouldShowTerminal ? (
        <div
          className="flex flex-1 flex-col items-center justify-center rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] p-4 text-center"
          data-testid="ssh-split-idle-connect-panel"
        >
          <div className="mb-2 flex h-9 w-9 items-center justify-center rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-primary)]">
            <TerminalIcon className="h-4 w-4" aria-hidden="true" />
          </div>
          <div className="text-[13px] font-semibold text-[var(--rh-text-primary)]">{host.name}</div>
          {targetAddr && (
            <Badge variant="neutral" className="mono mt-1.5 text-[10.5px]">
              {targetAddr}
            </Badge>
          )}
          <p className="mt-2 max-w-[300px] text-[11.5px] leading-relaxed text-[var(--rh-text-secondary)]">
            {t('host.ssh.idleDesc')}
          </p>
          <Button
            size="xs"
            variant="primary"
            className="mt-3"
            aria-label={`${t('host.ssh.connectBtn')} ${host.name}`}
            data-testid="ssh-split-connect-btn"
            onClick={handleConnectClick}
          >
            <TerminalIcon className="h-3 w-3" />
            <span>{t('host.ssh.connectBtn')}</span>
          </Button>
        </div>
      ) : (
        <>
          {engineLoading && (
            <div className="flex items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]">
              <Loader2Icon className="h-3 w-3 animate-spin motion-reduce:animate-none" />
              <span>{t('host.ssh.loadingEngine')}</span>
            </div>
          )}
          {ptyState === 'auth_failed' && (
            <Alert variant="danger" data-testid="ssh-split-auth-failed-alert">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span>
                  {t('host.ssh.authFailed')} {ptyError ? `(${ptyError})` : ''}
                </span>
                <div className="flex flex-wrap items-center gap-1.5">
                  {isHostKeyMismatchError(ptyError) && (
                    <Button
                      size="xs"
                      variant="primary"
                      disabled={resettingHostKey}
                      aria-label={t('host.hostKey.trustAndRetry')}
                      data-testid="ssh-split-trust-new-key-btn"
                      onClick={() => void handleTrustNewHostKey()}
                    >
                      {resettingHostKey ? (
                        <Loader2Icon className="h-3 w-3 animate-spin" />
                      ) : (
                        <ShieldCheckIcon className="h-3 w-3" />
                      )}
                      <span>{t('host.hostKey.trustAndRetry')}</span>
                    </Button>
                  )}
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
              </div>
            </Alert>
          )}
          {ptyState === 'disconnected' && (
            <Alert variant="warning" data-testid="ssh-split-disconnected-alert">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span>
                  {t('host.ssh.disconnectedBanner')} {ptyError ? `(${ptyError})` : ''}
                </span>
                <div className="flex flex-wrap items-center gap-1.5">
                  {isHostKeyMismatchError(ptyError) && (
                    <Button
                      size="xs"
                      variant="primary"
                      disabled={resettingHostKey}
                      aria-label={t('host.hostKey.trustAndRetry')}
                      data-testid="ssh-split-trust-new-key-btn"
                      onClick={() => void handleTrustNewHostKey()}
                    >
                      {resettingHostKey ? (
                        <Loader2Icon className="h-3 w-3 animate-spin" />
                      ) : (
                        <ShieldCheckIcon className="h-3 w-3" />
                      )}
                      <span>{t('host.hostKey.trustAndRetry')}</span>
                    </Button>
                  )}
                  <Button
                    size="xs"
                    variant={isHostKeyMismatchError(ptyError) ? 'outline' : 'primary'}
                    aria-label={t('host.header.reconnect')}
                    onClick={handleConnectClick}
                  >
                    {t('host.header.reconnect')}
                  </Button>
                </div>
              </div>
            </Alert>
          )}
          <div
            ref={mountRef}
            className="rh-term-xterm min-w-0 flex-1"
            aria-label={t('host.ssh.terminalAria', { name: host.name })}
            data-testid={`ssh-xterm-${host.id}`}
          />
        </>
      )}
    </div>
  );
}

export function SshTerminalTab({
  host,
  hosts,
  snippets,
  activeSshHostIds,
  locale,
  mode,
  fontSize,
  scrollback,
  hasBackendActiveSession = false,
  onSessionStateChanged,
  onOpenVaultSettings,
  onAskAgent,
  onSaveSnippets,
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
  const [engineLoading, setEngineLoading] = useState(false);
  const [resettingHostKey, setResettingHostKey] = useState(false);
  const [connectRequest, setConnectRequest] = useState<{
    hostId: string;
    nonce: number;
    force: boolean;
  }>({ hostId: '', nonce: 0, force: false });

  // Wave 22: Dynamic Snippets + Manage Snippets dialog state
  const [localSnippets, setLocalSnippets] = useState<TerminalSnippet[] | null>(null);
  const [snippetsOpen, setSnippetsOpen] = useState(false);
  const [draftSnippets, setDraftSnippets] = useState<TerminalSnippet[]>([]);
  const [editingSnippetId, setEditingSnippetId] = useState<string | null>(null);
  const [formLabel, setFormLabel] = useState('');
  const [formCommand, setFormCommand] = useState('');
  const [formCategory, setFormCategory] = useState('');
  const [formAutoRun, setFormAutoRun] = useState(true);
  const [snippetError, setSnippetError] = useState('');
  const [savingSnippets, setSavingSnippets] = useState(false);

  // Wave 22: Split View (dual-host) + Broadcast Input state (default OFF)
  const otherHosts = useMemo(
    () => (hosts ?? []).filter((h) => h.id !== host.id),
    [hosts, host.id],
  );
  const [splitOpen, setSplitOpen] = useState(false);
  const [secondaryHostId, setSecondaryHostId] = useState('');
  const [secondaryPtyState, setSecondaryPtyState] = useState<PtyConnectionState>('idle');
  const [broadcastEnabled, setBroadcastEnabled] = useState(false);

  useEffect(() => {
    setLocalSnippets(null);
  }, [snippets]);

  const effectiveSnippets: TerminalSnippet[] = useMemo(() => {
    if (localSnippets !== null) {
      return localSnippets;
    }
    if (Array.isArray(snippets)) {
      return snippets;
    }
    return DEFAULT_TERMINAL_SNIPPETS;
  }, [localSnippets, snippets]);

  const secondaryHost = useMemo(
    () => otherHosts.find((h) => h.id === secondaryHostId) ?? null,
    [otherHosts, secondaryHostId],
  );
  const splitActive = splitOpen && secondaryHost !== null;

  // Auto-reset broadcast whenever either pane disconnects after being connected/connecting
  const prevPrimaryStateRef = useRef<PtyConnectionState>(ptyState);
  const prevSecondaryStateRef = useRef<PtyConnectionState>(secondaryPtyState);
  useEffect(() => {
    const prevP = prevPrimaryStateRef.current;
    const prevS = prevSecondaryStateRef.current;
    prevPrimaryStateRef.current = ptyState;
    prevSecondaryStateRef.current = secondaryPtyState;
    const primaryDropped =
      (prevP === 'connected' || prevP === 'connecting') &&
      (ptyState === 'disconnected' || ptyState === 'idle' || ptyState === 'auth_failed');
    const secondaryDropped =
      (prevS === 'connected' || prevS === 'connecting') &&
      (secondaryPtyState === 'disconnected' ||
        secondaryPtyState === 'idle' ||
        secondaryPtyState === 'auth_failed');
    if (primaryDropped || secondaryDropped) {
      setBroadcastEnabled(false);
    }
  }, [ptyState, secondaryPtyState]);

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

  // Safety guard: never mount same host.id on both split panes; reset broadcast when host changes
  useEffect(() => {
    setBroadcastEnabled(false);
    if (secondaryHostId && (secondaryHostId === host.id || !otherHosts.some((h) => h.id === secondaryHostId))) {
      if (otherHosts.length > 0) {
        setSecondaryHostId(otherHosts[0].id);
      } else {
        setSecondaryHostId('');
        setSplitOpen(false);
      }
    }
  }, [host.id, otherHosts, secondaryHostId]);

  // Sync pool-level broadcast group; auto-reset when split closes, hosts change, or component unmounts
  useEffect(() => {
    if (shouldShowTerminal && broadcastEnabled && splitActive && secondaryHost) {
      setBroadcastHostGroup([host.id, secondaryHost.id]);
    } else {
      setBroadcastHostGroup([]);
    }
    return () => {
      setBroadcastHostGroup([]);
    };
  }, [shouldShowTerminal, broadcastEnabled, splitActive, host.id, secondaryHost]);

  // Decoupled from mode/fontSize so theme/font updates happen in-place via updateAllTerminalsTheme without DOM re-append
  useEffect(() => {
    if (!shouldShowTerminal) {
      setPtyState('idle');
      setPtyError(undefined);
      setEngineLoading(false);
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
      onEngineLoading: (loading) => {
        if (!cancelled) setEngineLoading(loading);
      },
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

  const handleTrustNewHostKey = async () => {
    if (resettingHostKey) return;
    setResettingHostKey(true);
    try {
      await HostsApi.resetHostKey(host.id);
      handleConnectClick();
    } catch (e) {
      setPtyError(e instanceof Error ? e.message : String(e));
    } finally {
      setResettingHostKey(false);
    }
  };

  const handleDisconnectClick = () => {
    manualDisconnectRef.current = true;
    const pending = disconnectHostTerminal(host.id);
    manualDisconnectRef.current = false;
    setActiveHostId('');
    setPtyState('idle');
    setPtyError(undefined);
    setBroadcastEnabled(false);
    void pending
      .catch(() => {})
      .finally(() => {
        onSessionStateChangedRef.current();
      });
  };

  const handleToggleSplit = () => {
    if (splitOpen) {
      setSplitOpen(false);
      setBroadcastEnabled(false);
      setSecondaryPtyState('idle');
      if (typeof requestAnimationFrame !== 'undefined') {
        requestAnimationFrame(() => fitHostTerminal(host.id));
      }
      return;
    }
    if (otherHosts.length === 0) return;
    if (!secondaryHostId || !otherHosts.some((h) => h.id === secondaryHostId)) {
      const preferred =
        otherHosts.find((h) => activeSshHostIds?.includes(h.id)) ?? otherHosts[0];
      setSecondaryHostId(preferred.id);
    }
    setSplitOpen(true);
    setBroadcastEnabled(false);
    if (typeof requestAnimationFrame !== 'undefined') {
      requestAnimationFrame(() => fitHostTerminal(host.id));
    }
  };

  const handleSelectSecondaryHost = (nextId: string) => {
    if (!nextId || nextId === host.id) return;
    setBroadcastEnabled(false);
    setSecondaryPtyState('idle');
    setSecondaryHostId(nextId);
  };

  const handleCloseSplit = () => {
    setSplitOpen(false);
    setBroadcastEnabled(false);
    setSecondaryPtyState('idle');
    if (typeof requestAnimationFrame !== 'undefined') {
      requestAnimationFrame(() => fitHostTerminal(host.id));
    }
  };

  const dispatchTerminalInput = (data: string) => {
    if (!data) return;
    if (broadcastEnabled && splitActive && secondaryHost) {
      sendRawInputToHosts([host.id, secondaryHost.id], data);
    } else {
      sendRawInput(host.id, data);
    }
  };

  const canSendToTerminal =
    broadcastEnabled && splitActive
      ? ptyState === 'connected' || secondaryPtyState === 'connected'
      : ptyState === 'connected';

  const openSnippetsDialog = () => {
    setDraftSnippets(effectiveSnippets.map((s) => ({ ...s })));
    setEditingSnippetId(null);
    setFormLabel('');
    setFormCommand('');
    setFormCategory('');
    setFormAutoRun(true);
    setSnippetError('');
    setSnippetsOpen(true);
  };

  const resetSnippetForm = () => {
    setEditingSnippetId(null);
    setFormLabel('');
    setFormCommand('');
    setFormCategory('');
    setFormAutoRun(true);
    setSnippetError('');
  };

  const handleAddOrUpdateSnippet = () => {
    const err = validateSnippetDraft(formLabel, formCommand, t);
    if (err) {
      setSnippetError(err);
      return;
    }
    if (!editingSnippetId && draftSnippets.length >= MAX_SNIPPETS) {
      setSnippetError(t('host.ssh.snippetErrRequired'));
      return;
    }
    const cleaned: TerminalSnippet = {
      id: editingSnippetId || `snip-${Date.now()}-${draftSnippets.length}`,
      label: formLabel.trim(),
      command: formCommand.trim(),
      category: formCategory.trim() || undefined,
      autoRun: formAutoRun,
    };
    if (editingSnippetId) {
      setDraftSnippets((prev) => prev.map((s) => (s.id === editingSnippetId ? cleaned : s)));
    } else {
      setDraftSnippets((prev) => [...prev, cleaned]);
    }
    resetSnippetForm();
  };

  const handleEditSnippetRow = (snip: TerminalSnippet) => {
    setEditingSnippetId(snip.id);
    setFormLabel(snip.label);
    setFormCommand(snip.command);
    setFormCategory(snip.category ?? '');
    setFormAutoRun(Boolean(snip.autoRun));
    setSnippetError('');
  };

  const handleDeleteSnippetRow = (id: string) => {
    setDraftSnippets((prev) => prev.filter((s) => s.id !== id));
    if (editingSnippetId === id) {
      resetSnippetForm();
    }
  };

  const handleMoveSnippet = (idx: number, delta: -1 | 1) => {
    const target = idx + delta;
    if (target < 0 || target >= draftSnippets.length) return;
    setDraftSnippets((prev) => {
      const next = [...prev];
      const [item] = next.splice(idx, 1);
      next.splice(target, 0, item);
      return next;
    });
  };

  const handleSaveAllSnippets = async () => {
    let nextList = draftSnippets.map((s) => ({ ...s }));
    // If user currently has an active snippet edit open in the form, commit it before saving
    if (editingSnippetId && (formLabel.trim() || formCommand.trim())) {
      const err = validateSnippetDraft(formLabel, formCommand, t);
      if (err) {
        setSnippetError(err);
        return;
      }
      const updated: TerminalSnippet = {
        id: editingSnippetId,
        label: formLabel.trim(),
        command: formCommand.trim(),
        category: formCategory.trim() || undefined,
        autoRun: formAutoRun,
      };
      nextList = nextList.map((s) => (s.id === editingSnippetId ? updated : s));
    }

    for (const snip of nextList) {
      const err = validateSnippetDraft(snip.label, snip.command, t);
      if (err) {
        setSnippetError(err);
        return;
      }
    }

    setSavingSnippets(true);
    setSnippetError('');
    try {
      if (onSaveSnippets) {
        await onSaveSnippets(nextList);
      } else {
        await SettingsApi.patch({
          caller: 'user',
          ops: [{ path: 'terminal.snippets', value: nextList }],
        });
        setLocalSnippets(nextList);
      }
      setSnippetsOpen(false);
    } catch (e) {
      setSnippetError(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingSnippets(false);
    }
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

  const snippetsDialog = (
    <Dialog open={snippetsOpen} onOpenChange={setSnippetsOpen}>
      <DialogPopup
        className="max-w-[600px]"
        closeLabel={t('core.agent.capsModal.close')}
        data-testid="ssh-snippets-dialog"
      >
        <DialogHeader>
          <DialogTitle>{t('host.ssh.snippetsTitle')}</DialogTitle>
          <DialogDescription>{t('host.ssh.snippetsDesc')}</DialogDescription>
        </DialogHeader>

        <div className="flex max-h-[60vh] flex-col gap-3 overflow-y-auto px-4 py-3">
          {snippetError && (
            <Alert variant="danger" data-testid="ssh-snippets-error">
              {snippetError}
            </Alert>
          )}

          {/* Add / Edit Snippet Form */}
          <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-3">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                <span>{t('host.ssh.snippetLabel')}</span>
                <Input
                  value={formLabel}
                  onChange={(e) => setFormLabel(e.target.value)}
                  placeholder="Listening Ports"
                  data-testid="ssh-snippet-form-label"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                <span>{t('host.ssh.snippetCategory')}</span>
                <Input
                  value={formCategory}
                  onChange={(e) => setFormCategory(e.target.value)}
                  placeholder="network"
                  data-testid="ssh-snippet-form-category"
                />
              </label>
            </div>
            <label className="flex flex-col gap-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
              <span>{t('host.ssh.snippetCommand')}</span>
              <Input
                value={formCommand}
                onChange={(e) => setFormCommand(e.target.value)}
                placeholder="ss -tulnp"
                className="mono"
                data-testid="ssh-snippet-form-command"
              />
            </label>
            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              <label className="flex cursor-pointer items-center gap-2 text-[12px] text-[var(--rh-text-secondary)]">
                <Switch
                  checked={formAutoRun}
                  onCheckedChange={(checked) => setFormAutoRun(Boolean(checked))}
                  aria-label={t('host.ssh.snippetAutoRun')}
                  data-testid="ssh-snippet-form-autorun"
                />
                <span>{t('host.ssh.snippetAutoRun')}</span>
              </label>
              <div className="flex items-center gap-1.5">
                {editingSnippetId && (
                  <Button size="xs" variant="ghost" onClick={resetSnippetForm}>
                    {t('core.agent.hitl.cancelEdit')}
                  </Button>
                )}
                <Button
                  size="xs"
                  variant="outline"
                  data-testid="ssh-snippet-form-submit"
                  onClick={handleAddOrUpdateSnippet}
                >
                  <PlusIcon className="h-3 w-3" />
                  <span>
                    {editingSnippetId ? t('host.ssh.snippetUpdateBtn') : t('host.ssh.snippetAddBtn')}
                  </span>
                </Button>
              </div>
            </div>
          </div>

          {/* Existing Snippets List */}
          <div className="flex flex-col gap-1.5" data-testid="ssh-snippets-list">
            {draftSnippets.map((snip, idx) => (
              <div
                key={snip.id}
                className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2"
                data-testid={`ssh-snippet-row-${snip.id}`}
              >
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[12px] font-medium text-[var(--rh-text-primary)]">
                      {snip.label}
                    </span>
                    <Badge variant={snip.autoRun ? 'success' : 'neutral'} className="text-[10px]">
                      {snip.autoRun
                        ? t('host.ssh.snippetAutoBadge')
                        : t('host.ssh.snippetInsertBadge')}
                    </Badge>
                    {snip.category && (
                      <Badge variant="neutral" className="text-[10px]">
                        {snip.category}
                      </Badge>
                    )}
                  </div>
                  <code className="mono truncate text-[11px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(snip.command)}
                  </code>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={idx === 0}
                    aria-label={t('host.ssh.snippetMoveUp')}
                    data-testid={`ssh-snippet-up-${idx}`}
                    onClick={() => handleMoveSnippet(idx, -1)}
                  >
                    <ArrowUpIcon className="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    disabled={idx === draftSnippets.length - 1}
                    aria-label={t('host.ssh.snippetMoveDown')}
                    data-testid={`ssh-snippet-down-${idx}`}
                    onClick={() => handleMoveSnippet(idx, 1)}
                  >
                    <ArrowDownIcon className="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-label={t('host.sftp.edit')}
                    data-testid={`ssh-snippet-edit-${idx}`}
                    onClick={() => handleEditSnippetRow(snip)}
                  >
                    <PencilIcon className="h-3 w-3" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-label={t('host.sftp.delete')}
                    data-testid={`ssh-snippet-delete-${idx}`}
                    onClick={() => handleDeleteSnippetRow(snip.id)}
                  >
                    <Trash2Icon className="h-3 w-3 text-[var(--rh-danger)]" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </div>

        <DialogFooter>
          <Button
            size="sm"
            variant="outline"
            disabled={savingSnippets}
            onClick={() => setSnippetsOpen(false)}
          >
            {t('host.add.cancel')}
          </Button>
          <Button
            size="sm"
            variant="primary"
            disabled={savingSnippets}
            data-testid="ssh-snippets-save-btn"
            onClick={() => void handleSaveAllSnippets()}
          >
            <span>{t('host.ssh.snippetSaveAllBtn')}</span>
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );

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
            <Button
              size="sm"
              variant="outline"
              aria-label={t('host.ssh.manageSnippets')}
              data-testid="ssh-manage-snippets-btn"
              onClick={openSnippetsDialog}
            >
              <SlidersHorizontalIcon className="h-3.5 w-3.5" />
              <span>{t('host.ssh.manageSnippets')}</span>
            </Button>
          </div>
        </div>
        {snippetsDialog}
      </div>
    );
  }

  const primaryAddr = stripCjkInMono(formatHostPort(host.host, host.port));

  return (
    <div className="flex flex-1 flex-col gap-2.5 p-3.5" data-testid="host-ssh-tab">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[11.5px] font-medium text-[var(--rh-text-muted)]">
            {t('host.ssh.quickCmds')}:
          </span>
          {effectiveSnippets.map((snip) => (
            <Button
              key={snip.id}
              size="xs"
              variant="outline"
              title={snip.command}
              aria-label={`${snip.label} (${snip.command})`}
              data-testid={`ssh-snippet-btn-${snip.id}`}
              data-auto-run={snip.autoRun ? 'true' : 'false'}
              disabled={!canSendToTerminal}
              onClick={() =>
                dispatchTerminalInput(snip.autoRun ? `${snip.command}\n` : snip.command)
              }
            >
              <span>{snip.label}</span>
              {!snip.autoRun && (
                <span className="text-[10px] text-[var(--rh-text-muted)]">
                  [{t('host.ssh.snippetInsertBadge')}]
                </span>
              )}
            </Button>
          ))}
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('host.ssh.manageSnippets')}
            data-testid="ssh-manage-snippets-btn"
            onClick={openSnippetsDialog}
          >
            <SlidersHorizontalIcon className="h-3 w-3" />
            <span>{t('host.ssh.manageSnippets')}</span>
          </Button>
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
            variant={splitActive ? 'primary' : 'outline'}
            disabled={!splitActive && otherHosts.length === 0}
            title={otherHosts.length === 0 ? t('host.ssh.splitNoOtherHost') : t('host.ssh.splitView')}
            aria-label={splitActive ? t('host.ssh.closeSplit') : t('host.ssh.splitView')}
            data-testid="ssh-split-toggle-btn"
            onClick={handleToggleSplit}
          >
            <Columns2Icon className="h-3 w-3" />
            <span>{splitActive ? t('host.ssh.closeSplit') : t('host.ssh.splitView')}</span>
          </Button>
          {splitActive && (
            <Button
              size="xs"
              variant={broadcastEnabled ? 'danger' : 'outline'}
              aria-pressed={broadcastEnabled}
              aria-label={t('host.ssh.broadcastToggle')}
              data-testid="ssh-broadcast-toggle-btn"
              onClick={() => setBroadcastEnabled((prev) => !prev)}
            >
              <RadioIcon className="h-3 w-3" />
              <span>{t('host.ssh.broadcastToggle')}</span>
            </Button>
          )}
          <Button
            size="xs"
            variant="outline"
            aria-label={t('host.ssh.interrupt')}
            disabled={!canSendToTerminal}
            onClick={() => dispatchTerminalInput('\x03')}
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

      {broadcastEnabled && splitActive && secondaryHost && (
        <Alert variant="warning" data-testid="ssh-broadcast-banner">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              <RadioIcon className="h-3.5 w-3.5 shrink-0" />
              <span>
                {t('host.ssh.broadcastBanner', {
                  left: host.name,
                  right: secondaryHost.name,
                })}
                {(ptyState !== 'connected' || secondaryPtyState !== 'connected') &&
                  ` ${t('host.ssh.broadcastOneIdleHint')}`}
              </span>
            </div>
            <Button
              size="xs"
              variant="outline"
              data-testid="ssh-broadcast-disable-btn"
              onClick={() => setBroadcastEnabled(false)}
            >
              {t('host.ssh.broadcastDisableBtn')}
            </Button>
          </div>
        </Alert>
      )}

      {engineLoading && (
        <div
          className="flex items-center gap-1.5 text-[11.5px] text-[var(--rh-text-muted)]"
          data-testid="ssh-engine-loading"
        >
          <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
          <span>{t('host.ssh.loadingEngine')}</span>
        </div>
      )}

      {ptyState === 'auth_failed' && (
        <Alert variant="danger" data-testid="ssh-auth-failed-alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              {t('host.ssh.authFailed')} {ptyError ? `(${ptyError})` : ''}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {isHostKeyMismatchError(ptyError) && (
                <Button
                  size="xs"
                  variant="primary"
                  disabled={resettingHostKey}
                  aria-label={t('host.hostKey.trustAndRetry')}
                  data-testid="ssh-trust-new-key-btn"
                  onClick={() => void handleTrustNewHostKey()}
                >
                  {resettingHostKey ? (
                    <Loader2Icon className="h-3 w-3 animate-spin" />
                  ) : (
                    <ShieldCheckIcon className="h-3 w-3" />
                  )}
                  <span>{t('host.hostKey.trustAndRetry')}</span>
                </Button>
              )}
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
          </div>
        </Alert>
      )}

      {ptyState === 'disconnected' && (
        <Alert variant="warning" data-testid="ssh-disconnected-alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>
              {t('host.ssh.disconnectedBanner')} {ptyError ? `(${ptyError})` : ''}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {isHostKeyMismatchError(ptyError) && (
                <Button
                  size="xs"
                  variant="primary"
                  disabled={resettingHostKey}
                  aria-label={t('host.hostKey.trustAndRetry')}
                  data-testid="ssh-trust-new-key-btn"
                  onClick={() => void handleTrustNewHostKey()}
                >
                  {resettingHostKey ? (
                    <Loader2Icon className="h-3 w-3 animate-spin" />
                  ) : (
                    <ShieldCheckIcon className="h-3 w-3" />
                  )}
                  <span>{t('host.hostKey.trustAndRetry')}</span>
                </Button>
              )}
              <Button
                size="xs"
                variant={isHostKeyMismatchError(ptyError) ? 'outline' : 'primary'}
                aria-label={t('host.header.reconnect')}
                onClick={handleConnectClick}
              >
                {t('host.header.reconnect')}
              </Button>
            </div>
          </div>
        </Alert>
      )}

      <div
        className={
          splitActive && secondaryHost
            ? 'grid min-h-0 flex-1 grid-cols-1 gap-2.5 md:grid-cols-2'
            : 'flex min-h-0 flex-1 flex-col'
        }
        data-testid={splitActive && secondaryHost ? 'ssh-split-container' : undefined}
      >
        <div
          className={
            splitActive && secondaryHost
              ? 'flex min-h-[280px] min-w-0 flex-1 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2'
              : 'flex min-h-0 flex-1 flex-col'
          }
        >
          {splitActive && secondaryHost && (
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5">
                <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  {host.name}
                </span>
                {primaryAddr && (
                  <Badge variant="neutral" className="mono text-[10px]">
                    {primaryAddr}
                  </Badge>
                )}
              </div>
              <Badge
                variant={
                  ptyState === 'connected'
                    ? 'success'
                    : ptyState === 'auth_failed'
                      ? 'danger'
                      : 'warning'
                }
                className="text-[10px]"
              >
                {stateLabel(ptyState)}
              </Badge>
            </div>
          )}
          <div
            ref={mountRef}
            className="rh-term-xterm min-w-0 flex-1"
            aria-label={t('host.ssh.terminalAria', { name: host.name })}
            data-testid={`ssh-xterm-${host.id}`}
          />
        </div>

        {splitActive && secondaryHost && (
          <SshSecondaryPane
            key={secondaryHost.id}
            host={secondaryHost}
            otherHosts={otherHosts}
            locale={locale}
            mode={mode}
            fontSize={fontSize}
            scrollback={scrollback}
            hasBackendActiveSession={Boolean(activeSshHostIds?.includes(secondaryHost.id))}
            onSelectHost={handleSelectSecondaryHost}
            onCloseSplit={handleCloseSplit}
            onOpenVaultSettings={onOpenVaultSettings}
            onSessionStateChanged={onSessionStateChanged}
            onPtyStateChange={setSecondaryPtyState}
          />
        )}
      </div>

      {snippetsDialog}
    </div>
  );
}
