import { ServerIcon, WorkflowIcon } from 'lucide-react';
import type * as React from 'react';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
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
  locale = settings.ui.locale || 'zh-CN',
  onClose,
  onOpenAgentSettings,
}: {
  open: boolean;
  settings: Settings;
  promptSeed: string;
  locale?: string;
  onClose: () => void;
  onOpenAgentSettings?: () => void;
}): React.ReactElement {
  return (
    <AgentDrawer
      open={open}
      settings={settings}
      locale={locale}
      legacyPromptSeed={promptSeed}
      onClose={onClose}
      onOpenAgentSettings={onOpenAgentSettings ?? (() => {})}
    />
  );
}
