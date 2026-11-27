import { BotIcon, ServerIcon, WorkflowIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Input,
} from '@/components/ui';
import type { Settings } from '@/lib/settings-schema';
import { translate } from '@/lib/i18n';

export function HostsWorkbenchPlaceholder({
  locale,
  onOpenSettings,
}: {
  locale: string;
  onOpenSettings: () => void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  return (
    <div className="rh-center p-4">
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <ServerIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <CardTitle>{t('host.placeholder.title')}</CardTitle>
          </div>
          <Badge variant="primary">Wave 2</Badge>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <p className="m-0 text-[12.5px] text-[var(--rh-text-secondary)]">
            {t('host.placeholder.subtitle')}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="primary" aria-label={t('core.shell.nav.settings')} onClick={onOpenSettings}>
              {t('core.shell.nav.settings')}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

export function WorkflowHubPlaceholder({
  locale,
  onOpenSettings,
}: {
  locale: string;
  onOpenSettings: () => void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  return (
    <div className="rh-center p-4">
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <WorkflowIcon className="h-4 w-4 text-[var(--rh-node-scope)]" />
            <CardTitle>{t('workflow.placeholder.title')}</CardTitle>
          </div>
          <Badge variant="neutral">Wave 4</Badge>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <p className="m-0 text-[12.5px] text-[var(--rh-text-secondary)]">
            {t('workflow.placeholder.subtitle')}
          </p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="primary" aria-label={t('core.shell.nav.settings')} onClick={onOpenSettings}>
              {t('core.shell.nav.settings')}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

export function AgentDrawerShell({
  open,
  settings,
  promptSeed,
  onClose,
}: {
  open: boolean;
  settings: Settings;
  promptSeed: string;
  onClose: () => void;
}): React.ReactElement {
  const [draft, setDraft] = useState(promptSeed);
  useEffect(() => {
    setDraft(promptSeed);
  }, [promptSeed]);
  if (!open) return <></>;

  const activeCaps = Object.values(settings.agent.capabilities).filter(Boolean).length;

  return (
    <aside className="rh-drawer" aria-label="Agent drawer" data-testid="agent-drawer">
      <div className="flex h-[40px] items-center justify-between border-b border-[var(--rh-border-subtle)] px-3">
        <div className="flex items-center gap-2">
          <BotIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
          <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            RouteHelm Agent
          </span>
          <Badge variant="agent">{settings.agent.autonomy}</Badge>
        </div>
        <Button
          size="icon"
          variant="ghost"
          aria-label="Close Agent drawer"
          onClick={onClose}
        >
          <XIcon className="h-3.5 w-3.5" />
        </Button>
      </div>

      <div className="flex flex-1 flex-col gap-3 overflow-y-auto p-3">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="neutral">@settings.json</Badge>
          <Badge variant="primary">{activeCaps}/8 capabilities</Badge>
          <Badge variant="neutral" className="mono">{settings.agent.routing.primary}</Badge>
        </div>

        <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] text-[var(--rh-text-secondary)]">
          Wave 3 introduces live Magpie / models.dev routing, structured part streaming, and HITL tool execution.
        </div>

        {promptSeed && (
          <div
            className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] whitespace-pre-wrap break-words text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
            data-testid="agent-prompt-seed-card"
          >
            {promptSeed}
          </div>
        )}
      </div>

      <div className="border-t border-[var(--rh-border-subtle)] p-2.5">
        <div className="flex items-center gap-1.5">
          <Input
            aria-label="Agent prompt input"
            placeholder="Ask Agent about logs or settings..."
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
          <Button size="sm" variant="agent" aria-label="Send prompt to Agent">
            Send
          </Button>
        </div>
      </div>
    </aside>
  );
}
