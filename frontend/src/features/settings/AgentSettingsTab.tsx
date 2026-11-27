import type * as React from 'react';
import {
  Badge,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui';
import { translate } from '@/lib/i18n';
import type { AgentCapabilities, Settings } from '@/lib/settings-schema';

export interface AgentSettingsTabProps {
  settings: Settings;
  locale: string;
  onProposeHighRiskPatch: (ops: Array<{ path: string; value: unknown }>) => void;
}

const CAPABILITY_ITEMS: Array<{ key: keyof AgentCapabilities; labelKey: string; risk: string }> = [
  { key: 'uiNav', labelKey: 'core.agent.cap.uiNav', risk: 'low-impact' },
  { key: 'settingsPatch', labelKey: 'core.agent.cap.settingsPatch', risk: 'hitl-gated' },
  { key: 'vpsRead', labelKey: 'core.agent.cap.vpsRead', risk: 'read-only' },
  { key: 'logSearch', labelKey: 'core.agent.cap.logSearch', risk: 'read-only' },
  { key: 'workflowEdit', labelKey: 'core.agent.cap.workflowEdit', risk: 'preview' },
  { key: 'workflowDispatch', labelKey: 'core.agent.cap.workflowDispatch', risk: 'hitl-gated' },
  { key: 'sshExec', labelKey: 'core.agent.cap.sshExec', risk: 'hitl-gated' },
  { key: 'sftpTransfer', labelKey: 'core.agent.cap.sftpTransfer', risk: 'high-risk' },
];

export function AgentSettingsTab({
  settings,
  locale,
  onProposeHighRiskPatch,
}: AgentSettingsTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="agent-settings-tab">
      <Card>
        <CardHeader>
          <CardTitle>{t('core.agent.autonomy')}</CardTitle>
          <Badge variant="warning">{t('core.agent.hitlGated')}</Badge>
        </CardHeader>
        <CardContent className="flex flex-wrap items-center justify-between gap-3">
          <div className="text-[12px] text-[var(--rh-text-secondary)]">
            {t('core.agent.autonomyDesc')}
          </div>
          <div className="w-[220px]">
            <Select
              value={settings.agent.autonomy}
              onValueChange={(val) =>
                val && onProposeHighRiskPatch([{ path: 'agent.autonomy', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.agent.autonomy')} data-testid="agent-autonomy-select">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="controlled">controlled</SelectItem>
                <SelectItem value="hot-preview">hot-preview</SelectItem>
              </SelectPopup>
            </Select>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.agent.capabilities')}</CardTitle>
          <Badge variant="primary">{t('core.agent.manualGuard')}</Badge>
        </CardHeader>
        <CardContent className="rh-grid-2">
          {CAPABILITY_ITEMS.map((item) => {
            const checked = settings.agent.capabilities[item.key];
            return (
              <div
                key={item.key}
                className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] px-3 py-2"
              >
                <div className="min-w-0">
                  <div className="truncate text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                    {t(item.labelKey)}
                  </div>
                  <div className="mono text-[11px] text-[var(--rh-text-muted)]">
                    agent.capabilities.{item.key} ({item.risk})
                  </div>
                </div>
                <Switch
                  checked={checked}
                  data-risk-tier="high"
                  aria-label={`Toggle capability ${item.key}`}
                  onCheckedChange={(next) =>
                    onProposeHighRiskPatch([{ path: `agent.capabilities.${item.key}`, value: next }])
                  }
                  data-testid={`cap-switch-${item.key}`}
                />
              </div>
            );
          })}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.agent.providers')}</CardTitle>
          <Badge variant="neutral">{t('core.agent.vaultHandlesOnly')}</Badge>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('core.agent.colProvider')}</TableHead>
                <TableHead>{t('core.agent.colKind')}</TableHead>
                <TableHead>{t('core.agent.colEndpoint')}</TableHead>
                <TableHead>{t('core.agent.colSecretRef')}</TableHead>
                <TableHead>{t('core.agent.colStatus')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {Object.entries(settings.agent.providers).map(([id, p]) => (
                <TableRow key={id}>
                  <TableCell className="mono">{id}</TableCell>
                  <TableCell className="mono">{p.kind}</TableCell>
                  <TableCell className="mono">{p.endpoint}</TableCell>
                  <TableCell className="mono">{p.secretRef || '(none)'}</TableCell>
                  <TableCell>
                    <Badge variant={p.enabled ? 'success' : 'neutral'}>
                      {p.enabled ? t('core.agent.enabled') : t('core.agent.disabled')}
                    </Badge>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  );
}
