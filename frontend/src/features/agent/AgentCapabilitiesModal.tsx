import { ExternalLinkIcon, ShieldAlertIcon, ShieldCheckIcon } from 'lucide-react';
import type * as React from 'react';
import {
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  ScrollArea,
  Switch,
} from '@/components/ui';
import { translate } from '@/lib/i18n';
import type { AgentCapabilities, Settings } from '@/lib/settings-schema';

export interface AgentCapabilitiesModalProps {
  open: boolean;
  settings: Settings;
  locale: string;
  onOpenChange: (open: boolean) => void;
  onToggleCapability: (key: keyof AgentCapabilities, nextValue: boolean) => void;
  onOpenFullSettings: () => void;
}

interface CapDescriptor {
  key: keyof AgentCapabilities;
  labelKey: string;
  descKey: string;
  riskKey: string;
  riskTone: 'success' | 'primary' | 'warning' | 'danger';
  manualOptIn?: boolean;
}

const READONLY_CAPS: CapDescriptor[] = [
  {
    key: 'uiNav',
    labelKey: 'core.agent.cap.uiNav',
    descKey: 'core.agent.cap.desc.uiNav',
    riskKey: 'core.agent.cap.risk.lowImpact',
    riskTone: 'success',
  },
  {
    key: 'vpsRead',
    labelKey: 'core.agent.cap.vpsRead',
    descKey: 'core.agent.cap.desc.vpsRead',
    riskKey: 'core.agent.cap.risk.readOnly',
    riskTone: 'success',
  },
  {
    key: 'logSearch',
    labelKey: 'core.agent.cap.logSearch',
    descKey: 'core.agent.cap.desc.logSearch',
    riskKey: 'core.agent.cap.risk.readOnly',
    riskTone: 'success',
  },
  {
    key: 'workflowEdit',
    labelKey: 'core.agent.cap.workflowEdit',
    descKey: 'core.agent.cap.desc.workflowEdit',
    riskKey: 'core.agent.cap.risk.preview',
    riskTone: 'primary',
  },
  {
    key: 'subscriptionRead',
    labelKey: 'core.agent.cap.subscriptionRead',
    descKey: 'core.agent.cap.desc.subscriptionRead',
    riskKey: 'core.agent.cap.risk.readOnly',
    riskTone: 'success',
  },
];

const MUTATING_CAPS: CapDescriptor[] = [
  {
    key: 'vpsManage',
    labelKey: 'core.agent.cap.vpsManage',
    descKey: 'core.agent.cap.desc.vpsManage',
    riskKey: 'core.agent.cap.risk.vaultGated',
    riskTone: 'warning',
  },
  {
    key: 'vaultInput',
    labelKey: 'core.agent.cap.vaultInput',
    descKey: 'core.agent.cap.desc.vaultInput',
    riskKey: 'core.agent.cap.risk.zeroTrust',
    riskTone: 'primary',
  },
  {
    key: 'settingsPatch',
    labelKey: 'core.agent.cap.settingsPatch',
    descKey: 'core.agent.cap.desc.settingsPatch',
    riskKey: 'core.agent.cap.risk.hitlGated',
    riskTone: 'warning',
  },
  {
    key: 'workflowDispatch',
    labelKey: 'core.agent.cap.workflowDispatch',
    descKey: 'core.agent.cap.desc.workflowDispatch',
    riskKey: 'core.agent.cap.risk.hitlGated',
    riskTone: 'warning',
  },
  {
    key: 'subscriptionManage',
    labelKey: 'core.agent.cap.subscriptionManage',
    descKey: 'core.agent.cap.desc.subscriptionManage',
    riskKey: 'core.agent.cap.risk.hitlGated',
    riskTone: 'warning',
  },
  {
    key: 'sshExec',
    labelKey: 'core.agent.cap.sshExec',
    descKey: 'core.agent.cap.desc.sshExec',
    riskKey: 'core.agent.cap.risk.hitlGated',
    riskTone: 'warning',
  },
  {
    key: 'sftpTransfer',
    labelKey: 'core.agent.cap.sftpTransfer',
    descKey: 'core.agent.cap.desc.sftpTransfer',
    riskKey: 'core.agent.cap.risk.highRisk',
    riskTone: 'danger',
  },
  {
    key: 'apiConnectors',
    labelKey: 'core.agent.cap.apiConnectors',
    descKey: 'core.agent.cap.desc.apiConnectors',
    riskKey: 'core.agent.cap.manualOptInBadge',
    riskTone: 'danger',
    manualOptIn: true,
  },
];

export function AgentCapabilitiesModal({
  open,
  settings,
  locale,
  onOpenChange,
  onToggleCapability,
  onOpenFullSettings,
}: AgentCapabilitiesModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const allCaps = [...READONLY_CAPS, ...MUTATING_CAPS];
  const totalCount = allCaps.length;
  const activeCount = allCaps.filter((item) => Boolean(settings.agent.capabilities[item.key])).length;

  const renderGroup = (
    title: string,
    icon: React.ReactNode,
    items: CapDescriptor[],
  ) => (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-1.5 px-0.5 text-[11.5px] font-semibold text-[var(--rh-text-secondary)]">
        {icon}
        <span>{title}</span>
      </div>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
        {items.map((item) => {
          const enabled = settings.agent.capabilities[item.key];
          return (
            <div
              key={item.key}
              className="flex items-start justify-between gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2"
              data-testid={`agent-caps-modal-row-${item.key}`}
            >
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[12px] font-medium text-[var(--rh-text-primary)]">
                    {t(item.labelKey)}
                  </span>
                  <Badge
                    variant={item.riskTone}
                    className="px-1.5 py-0 text-[10px]"
                    data-testid={
                      item.manualOptIn ? `agent-caps-manual-optin-${item.key}` : undefined
                    }
                  >
                    {t(item.riskKey)}
                  </Badge>
                </div>
                <p className="m-0 mt-1 text-[11px] leading-snug text-[var(--rh-text-muted)]">
                  {t(item.descKey)}
                </p>
              </div>
              <div className="pt-0.5">
                <Switch
                  checked={enabled}
                  data-risk-tier="high"
                  aria-label={`${t('core.agent.settings.toggleCapability')} ${t(item.labelKey)}`}
                  data-testid={`agent-caps-modal-switch-${item.key}`}
                  onCheckedChange={(next) => onToggleCapability(item.key, next)}
                />
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        data-testid="agent-capabilities-modal"
        closeLabel={t('core.agent.capsModal.close')}
        className="max-w-[680px]"
      >
        <DialogHeader>
          <div className="flex items-center gap-2">
            <ShieldCheckIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
            <DialogTitle>{t('core.agent.capsModal.title')}</DialogTitle>
            <Badge variant="agent" className="mono" data-testid="agent-caps-modal-count">
              {activeCount}/{totalCount}
            </Badge>
          </div>
          <DialogDescription>{t('core.agent.capsModal.desc')}</DialogDescription>
        </DialogHeader>

        <ScrollArea className="max-h-[calc(100vh-180px)]">
          <div className="flex flex-col gap-3.5 px-4 py-3">
            {renderGroup(
              t('core.agent.capsModal.groupReadOnly'),
              <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-success)]" />,
              READONLY_CAPS,
            )}
            {renderGroup(
              t('core.agent.capsModal.groupMutating'),
              <ShieldAlertIcon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />,
              MUTATING_CAPS,
            )}
          </div>
        </ScrollArea>

        <DialogFooter className="justify-between">
          <Button
            size="sm"
            variant="ghost"
            aria-label={t('core.agent.capsModal.openSettings')}
            data-testid="agent-caps-open-settings-link"
            onClick={() => {
              onOpenChange(false);
              onOpenFullSettings();
            }}
            className="text-[var(--rh-brand-text)]"
          >
            <ExternalLinkIcon className="h-3.5 w-3.5" />
            <span>{t('core.agent.capsModal.openSettings')}</span>
          </Button>
          <Button
            size="sm"
            variant="default"
            aria-label={t('core.agent.capsModal.close')}
            data-testid="agent-caps-modal-close-btn"
            onClick={() => onOpenChange(false)}
          >
            {t('core.agent.capsModal.close')}
          </Button>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
