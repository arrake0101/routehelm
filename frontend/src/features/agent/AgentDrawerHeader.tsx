import {
  AlertTriangleIcon,
  ArrowLeftIcon,
  CheckIcon,
  HistoryIcon,
  Maximize2Icon,
  Minimize2Icon,
  PencilIcon,
  PlusIcon,
  Settings2Icon,
  WorkflowIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { Alert, Badge, Button, Input } from '@/components/ui';
import { translate } from '@/lib/i18n';
import { toStrictAsciiMono } from '@/lib/runbook-utils';
import { isImeComposingKeyEvent } from './agentSessionStore';

export interface AgentDrawerHeaderProps {
  isWorkspace: boolean;
  view: 'chat' | 'history';
  locale: string;
  activeSessionId: string;
  headerTitle: string;
  editingTitle: boolean;
  titleDraft: string;
  renamingTitle: boolean;
  compacting?: boolean;
  titleInputRef: React.RefObject<HTMLInputElement | null>;
  hideDesktopNewChat: boolean;
  hideDesktopHistoryToggle?: boolean;
  mobileHeaderLeft?: React.ReactNode;
  desktopHeaderLeft?: React.ReactNode;
  unreadCron: number;
  resolvedActiveFlow: { id: string; name: string } | null;
  rescueContext: { flowSlug: string; flowRunId?: string; flowStepId?: string } | null;
  exportBanner: string;
  showOfflineModelBanner: boolean;
  onSetView: (next: 'chat' | 'history' | ((prev: 'chat' | 'history') => 'chat' | 'history')) => void;
  onTitleDraftChange: (value: string) => void;
  onStartInlineRename: () => void;
  onCancelInlineRename: () => void;
  onCommitInlineRename: () => void;
  onStartNewChat: () => void;
  onCompactActive?: () => void;
  onDismissExportBanner?: () => void;
  onExpandToWorkspace?: () => void;
  onClose: () => void;
  onDismissRescueContext: () => void;
  onOpenAgentSettings: () => void;
}

export function AgentDrawerHeader({
  isWorkspace,
  view,
  locale,
  activeSessionId,
  headerTitle,
  editingTitle,
  titleDraft,
  renamingTitle,
  compacting = false,
  titleInputRef,
  hideDesktopNewChat,
  hideDesktopHistoryToggle = false,
  mobileHeaderLeft,
  desktopHeaderLeft,
  unreadCron,
  resolvedActiveFlow,
  rescueContext,
  exportBanner,
  showOfflineModelBanner,
  onSetView,
  onTitleDraftChange,
  onStartInlineRename,
  onCancelInlineRename,
  onCommitInlineRename,
  onStartNewChat,
  onCompactActive,
  onDismissExportBanner,
  onExpandToWorkspace,
  onClose,
  onDismissRescueContext,
  onOpenAgentSettings,
}: AgentDrawerHeaderProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const handleTitleBlur = () => {
    const trimmed = titleDraft.trim();
    if (!trimmed || trimmed === headerTitle.trim()) {
      onCancelInlineRename();
      return;
    }
    onCommitInlineRename();
  };

  return (
    <>
      <div
        className={
          isWorkspace
            ? 'flex h-[48px] shrink-0 items-center justify-between gap-3 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-5'
            : 'flex h-[40px] shrink-0 items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3'
        }
        data-testid="agent-drawer-header"
      >
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          {view === 'history' ? (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t('core.agent.drawer.back')}
              data-testid="agent-history-back-btn"
              onClick={() => onSetView('chat')}
              className="h-6 w-6 shrink-0"
            >
              <ArrowLeftIcon className="h-3.5 w-3.5" />
            </Button>
          ) : isWorkspace ? (
            <>
              {mobileHeaderLeft ?? null}
              {desktopHeaderLeft ?? null}
            </>
          ) : (
            <span className="inline-block h-2 w-2 shrink-0 rounded-full bg-[var(--rh-agent)]" />
          )}
          {view === 'chat' && editingTitle ? (
            <Input
              ref={titleInputRef}
              value={titleDraft}
              disabled={renamingTitle}
              aria-label={t('core.agent.history.renameInputLabel')}
              data-testid="agent-session-title-input"
              onChange={(e) => onTitleDraftChange(e.target.value)}
              onBlur={handleTitleBlur}
              onKeyDown={(e) => {
                if (isImeComposingKeyEvent(e)) return;
                if (e.key === 'Enter') {
                  e.preventDefault();
                  onCommitInlineRename();
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  e.stopPropagation();
                  onCancelInlineRename();
                }
              }}
              className="h-6 min-w-0 flex-1 px-2 text-[12px]"
            />
          ) : (
            <span
              data-testid="agent-drawer-title"
              title={view === 'chat' && activeSessionId ? headerTitle : undefined}
              onDoubleClick={() => {
                if (view === 'chat' && activeSessionId) {
                  onStartInlineRename();
                }
              }}
              className={`truncate ${
                isWorkspace
                  ? 'text-[14px] font-medium text-[var(--rh-text-primary)]'
                  : 'text-[13px] font-medium text-[var(--rh-text-primary)]'
              } ${view === 'chat' && activeSessionId ? 'cursor-text' : ''}`}
            >
              {headerTitle}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          {view === 'chat' && editingTitle ? (
            <>
              <Button
                size="icon"
                variant="ghost"
                disabled={renamingTitle}
                aria-label={t('core.agent.history.saveRename')}
                data-testid="agent-rename-save-btn"
                onMouseDown={(e) => e.preventDefault()}
                onClick={onCommitInlineRename}
                className="h-6 w-6 text-[var(--rh-success)]"
              >
                <CheckIcon className="h-3.5 w-3.5" />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                disabled={renamingTitle}
                aria-label={t('core.agent.drawer.cancelRename')}
                data-testid="agent-rename-cancel-btn"
                onMouseDown={(e) => e.preventDefault()}
                onClick={onCancelInlineRename}
                className="h-6 w-6"
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </>
          ) : isWorkspace ? (
            <div className="flex shrink-0 items-center gap-1.5">
              {view === 'chat' && activeSessionId && (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t('core.agent.drawer.renameTitle')}
                  title={t('core.agent.drawer.renameTitle')}
                  data-testid="agent-rename-session-btn"
                  onClick={onStartInlineRename}
                  className="h-7 w-7 text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                >
                  <PencilIcon className="h-3.5 w-3.5" />
                </Button>
              )}
              {view === 'chat' && activeSessionId && onCompactActive && (
                <Button
                  size="xs"
                  variant="ghost"
                  disabled={compacting}
                  aria-label={t('core.agent.drawer.compact')}
                  title={t('core.agent.drawer.compact')}
                  data-testid="agent-compact-context-btn"
                  onClick={onCompactActive}
                  className="h-7 gap-1 px-2 text-[11.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                >
                  <Minimize2Icon className="h-3.5 w-3.5" aria-hidden="true" />
                  <span className="hidden lg:inline">{t('core.agent.drawer.compact')}</span>
                </Button>
              )}
              <button
                type="button"
                aria-label={t('core.agent.drawer.newChat')}
                data-testid="agent-new-chat-btn"
                onClick={onStartNewChat}
                className={`${
                  hideDesktopNewChat ? 'md:hidden ' : ''
                }inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-normal text-[var(--rh-text-primary)] transition-colors hover:bg-[var(--rh-bg-subtle)]`}
              >
                <PlusIcon className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{t('core.agent.drawer.newChat')}</span>
              </button>
              <button
                type="button"
                aria-label={t('core.agent.drawer.history')}
                data-testid="agent-history-toggle-btn"
                onClick={() => onSetView((v) => (v === 'history' ? 'chat' : 'history'))}
                className={`${
                  hideDesktopHistoryToggle && view !== 'history' ? 'md:hidden ' : ''
                }relative inline-flex h-7 cursor-pointer items-center gap-1 rounded-md border px-2.5 text-[12px] font-normal transition-colors ${
                  view === 'history'
                    ? 'border-[var(--rh-border-strong)] bg-[var(--rh-bg-muted)] text-[var(--rh-text-primary)]'
                    : 'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                <HistoryIcon className="h-3.5 w-3.5" aria-hidden="true" />
                <span>{t('core.agent.drawer.history')}</span>
                {unreadCron > 0 && (
                  <span
                    aria-label={translate(locale, 'core.agent.drawer.unreadCronAria', { count: unreadCron })}
                    data-testid="agent-cron-unread-dot"
                    className="h-2 w-2 rounded-full bg-[var(--rh-warning)]"
                  />
                )}
              </button>
            </div>
          ) : (
            <>
              {view === 'chat' && (
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={!activeSessionId}
                  aria-label={t('core.agent.drawer.renameTitle')}
                  title={t('core.agent.drawer.renameTitle')}
                  data-testid="agent-rename-session-btn"
                  onClick={onStartInlineRename}
                >
                  <PencilIcon className="h-3.5 w-3.5" />
                </Button>
              )}
              {view === 'chat' && activeSessionId && onCompactActive && (
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={compacting}
                  aria-label={t('core.agent.drawer.compact')}
                  title={t('core.agent.drawer.compact')}
                  data-testid="agent-compact-context-btn"
                  onClick={onCompactActive}
                >
                  <Minimize2Icon className="h-3.5 w-3.5" />
                </Button>
              )}
              <Button
                size="icon"
                variant="ghost"
                aria-label={t('core.agent.drawer.newChat')}
                title={t('core.agent.drawer.newChat')}
                data-testid="agent-new-chat-btn"
                onClick={onStartNewChat}
              >
                <PlusIcon className="h-3.5 w-3.5" />
              </Button>
              <Button
                size="icon"
                variant={view === 'history' ? 'agent' : 'ghost'}
                aria-label={t('core.agent.drawer.history')}
                title={t('core.agent.drawer.history')}
                data-testid="agent-history-toggle-btn"
                onClick={() => onSetView((v) => (v === 'history' ? 'chat' : 'history'))}
                className="relative"
              >
                <HistoryIcon className="h-3.5 w-3.5" />
                {unreadCron > 0 && (
                  <span
                    aria-label={translate(locale, 'core.agent.drawer.unreadCronAria', { count: unreadCron })}
                    data-testid="agent-cron-unread-dot"
                    className="absolute right-1 top-1 h-2 w-2 rounded-full bg-[var(--rh-warning)]"
                  />
                )}
              </Button>
              {onExpandToWorkspace && (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t('core.agent.drawer.expandWorkspace')}
                  title={t('core.agent.drawer.expandWorkspace')}
                  data-testid="agent-expand-workspace-btn"
                  onClick={onExpandToWorkspace}
                >
                  <Maximize2Icon className="h-3.5 w-3.5" />
                </Button>
              )}
              <Button
                size="icon"
                variant="ghost"
                aria-label={t('core.agent.drawer.close')}
                title={t('core.agent.drawer.close')}
                data-testid="agent-close-btn"
                onClick={onClose}
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </>
          )}
        </div>
      </div>

      {!isWorkspace && view === 'chat' && resolvedActiveFlow && (
        <div
          className="flex shrink-0 items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-1 text-[11px] text-[var(--rh-text-secondary)]"
          data-testid="agent-active-workflow-pill"
        >
          <span className="flex min-w-0 flex-1 items-center gap-1.5">
            <WorkflowIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
            <span className="shrink-0 text-[11px] text-[var(--rh-text-muted)]">
              {t('agent.flow.contextBadge')}:
            </span>
            <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
              {resolvedActiveFlow.name}
            </span>
          </span>
          <Badge variant="neutral" className="mono shrink-0 px-1.5 py-0 text-[10px]">
            @{toStrictAsciiMono(`flow:${resolvedActiveFlow.id}`)}
          </Badge>
        </div>
      )}

      {view === 'chat' && rescueContext && (
        <div
          className="flex shrink-0 items-center justify-between gap-1.5 border-b border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/50 px-3 py-1.5 text-[11px] text-[var(--rh-text-primary)]"
          data-testid="agent-flow-rescue-banner"
        >
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
            <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
            <span className="font-medium">{t('agent.flow.rescueSeedTitle')}</span>
            <Badge variant="warning" className="mono shrink-0 px-1.5 py-0 text-[10px]">
              @{toStrictAsciiMono(`flow:${rescueContext.flowSlug}`)}
            </Badge>
            {rescueContext.flowStepId && (
              <Badge variant="neutral" className="mono shrink-0 px-1.5 py-0 text-[10px]">
                {toStrictAsciiMono(rescueContext.flowStepId)}
              </Badge>
            )}
          </div>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={onDismissRescueContext}
            className="h-5 w-5 shrink-0"
          >
            <XIcon className="h-3 w-3" />
          </Button>
        </div>
      )}

      {exportBanner && (
        <div
          className={
            isWorkspace
              ? 'mx-auto w-full max-w-[780px] shrink-0 px-5 pt-2'
              : 'shrink-0 px-2.5 pt-2'
          }
        >
          <Alert
            variant="success"
            className="flex items-center justify-between gap-2 py-1 pr-1.5 pl-2.5 text-[11px]"
            data-testid="agent-export-alert"
          >
            <span className="min-w-0 truncate">{exportBanner}</span>
            {onDismissExportBanner && (
              <button
                type="button"
                aria-label={t('agent.drawer.dismiss')}
                data-testid="agent-export-dismiss-btn"
                onClick={onDismissExportBanner}
                className="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded hover:bg-black/10"
              >
                <XIcon className="h-3 w-3" aria-hidden="true" />
              </button>
            )}
          </Alert>
        </div>
      )}

      {view === 'chat' && showOfflineModelBanner && (
        <div
          className={
            isWorkspace
              ? 'mx-auto w-full max-w-[780px] shrink-0 px-5 pt-2'
              : 'shrink-0 px-2.5 pt-2'
          }
          data-testid="agent-offline-model-banner"
        >
          <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-2.5 py-1.5 text-[11px] text-[var(--rh-warning)]">
            <span className="min-w-0 leading-snug">{t('core.agent.model.offlineBanner')}</span>
            <Button
              size="xs"
              variant="default"
              aria-label={t('core.agent.model.configureInSettings')}
              data-testid="agent-offline-configure-btn"
              onClick={onOpenAgentSettings}
              className="shrink-0"
            >
              <Settings2Icon className="h-3 w-3" />
              <span>{t('core.agent.model.setupAction')}</span>
            </Button>
          </div>
        </div>
      )}
    </>
  );
}
