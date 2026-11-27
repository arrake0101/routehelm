import type * as React from 'react';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import { I18nApi } from '@/lib/bridge';
import { renderRefundTicketHeader, translate, type LocaleInfo } from '@/lib/i18n';
import type { Settings } from '@/lib/settings-schema';

export interface GeneralI18nTabProps {
  settings: Settings;
  locales: LocaleInfo[];
  effectiveLocale: string;
  onLowRiskPatch: (ops: Array<{ path: string; value: unknown }>) => void;
  onHighRiskPatch: (ops: Array<{ path: string; value: unknown }>) => void;
  onLocalesReloaded: (locales: LocaleInfo[]) => void;
}

export function GeneralI18nTab({
  settings,
  locales,
  effectiveLocale,
  onLowRiskPatch,
  onHighRiskPatch,
  onLocalesReloaded,
}: GeneralI18nTabProps): React.ReactElement {
  const t = (k: string) => translate(effectiveLocale, k);
  const refundPreview = renderRefundTicketHeader(
    settings.export.refundTicketLocale,
    'jp-tokyo-01',
    'packet loss > 35%',
  );

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="general-i18n-tab">
      <Card>
        <CardHeader>
          <CardTitle>{t('core.i18n.uiLocale')}</CardTitle>
          <Button
            size="xs"
            variant="outline"
            aria-label={t('core.i18n.reloadExternal')}
            onClick={async () => {
              const next = await I18nApi.reloadExternal();
              onLocalesReloaded(next);
            }}
          >
            {t('core.i18n.reloadExternal')}
          </Button>
        </CardHeader>
        <CardContent className="rh-grid-3">
          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.i18n.uiLocale')}</span>
            <Select
              value={settings.ui.locale}
              onValueChange={(val) => val && onLowRiskPatch([{ path: 'ui.locale', value: val }])}
            >
              <SelectTrigger aria-label={t('core.i18n.uiLocale')} data-testid="ui-locale-select">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="zh-CN">zh-CN (简体中文)</SelectItem>
                <SelectItem value="en-US">en-US (English)</SelectItem>
                <SelectItem value="auto">auto</SelectItem>
                {locales
                  .filter((l) => !l.builtIn && l.valid)
                  .map((l) => (
                    <SelectItem key={l.code} value={l.code}>
                      {l.code} ({l.coverage.toFixed(0)}%)
                    </SelectItem>
                  ))}
              </SelectPopup>
            </Select>
          </label>

          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.agent.replyLanguage')}</span>
            <Select
              value={settings.agent.replyLanguage}
              onValueChange={(val) =>
                val && onLowRiskPatch([{ path: 'agent.replyLanguage', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.agent.replyLanguage')}>
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="follow-prompt">follow-prompt</SelectItem>
                <SelectItem value="follow-ui">follow-ui</SelectItem>
                <SelectItem value="zh-CN">zh-CN</SelectItem>
                <SelectItem value="en-US">en-US</SelectItem>
              </SelectPopup>
            </Select>
          </label>

          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.i18n.refundLocale')}</span>
            <Select
              value={settings.export.refundTicketLocale}
              onValueChange={(val) =>
                val && onLowRiskPatch([{ path: 'export.refundTicketLocale', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.i18n.refundLocale')} data-testid="refund-locale-select">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="en-US">en-US</SelectItem>
                <SelectItem value="zh-CN">zh-CN</SelectItem>
              </SelectPopup>
            </Select>
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.i18n.refundPreviewTitle')}</CardTitle>
          <Badge variant="primary" className="mono">
            export.refundTicketLocale={settings.export.refundTicketLocale}
          </Badge>
        </CardHeader>
        <CardContent>
          <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12px] text-[var(--rh-text-primary)]">
            {refundPreview}
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.updater.policyTitle')}</CardTitle>
          <Badge variant="warning">{t('core.updater.hitlBadge')}</Badge>
        </CardHeader>
        <CardContent className="rh-grid-3">
          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.updater.channel')}</span>
            <Select
              value={settings.updater.channel}
              onValueChange={(val) => val && onHighRiskPatch([{ path: 'updater.channel', value: val }])}
            >
              <SelectTrigger aria-label={t('core.updater.channel')}>
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="stable">stable</SelectItem>
                <SelectItem value="beta">beta</SelectItem>
              </SelectPopup>
            </Select>
          </label>

          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.updater.downloadPolicy')}</span>
            <Select
              value={settings.updater.downloadPolicy}
              onValueChange={(val) =>
                val && onHighRiskPatch([{ path: 'updater.downloadPolicy', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.updater.downloadPolicy')}>
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="notify-only">notify-only</SelectItem>
                <SelectItem value="auto-download">auto-download</SelectItem>
              </SelectPopup>
            </Select>
          </label>

          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.updater.checkInterval')}</span>
            <Select
              value={settings.updater.checkInterval}
              onValueChange={(val) =>
                val && onHighRiskPatch([{ path: 'updater.checkInterval', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.updater.checkInterval')}>
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="daily">daily</SelectItem>
                <SelectItem value="weekly">weekly</SelectItem>
                <SelectItem value="startup">startup</SelectItem>
                <SelectItem value="manual">manual</SelectItem>
              </SelectPopup>
            </Select>
          </label>
        </CardContent>
      </Card>
    </div>
  );
}
