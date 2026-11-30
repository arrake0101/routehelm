import { NetworkIcon } from 'lucide-react';
import type * as React from 'react';
import {
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import type { HostRecord, PhysicalNICInfo, SshRouteMode } from '@/lib/bridge';
import { translate } from '@/lib/i18n';

const AUTO_NIC_SENTINEL = '__routehelm_auto_nic__';
const NONE_JUMP_SENTINEL = '__routehelm_none_jump__';

export interface SshRoutePolicySectionProps {
  prefix: 'add-host' | 'edit-host';
  locale: string;
  sshRouteMode: SshRouteMode;
  sshProxyUrl: string;
  sshJumpHostId: string;
  sshBindNic: string;
  consoleUrl: string;
  consoleNote: string;
  hosts: HostRecord[];
  currentHostId?: string;
  physicalNics: PhysicalNICInfo[];
  onChangeRouteMode: (mode: SshRouteMode) => void;
  onChangeProxyUrl: (val: string) => void;
  onChangeJumpHostId: (val: string) => void;
  onChangeBindNic: (val: string) => void;
  onChangeConsoleUrl: (val: string) => void;
  onChangeConsoleNote: (val: string) => void;
}

export function normalizeSshRouteMode(raw?: string): SshRouteMode {
  if (raw === 'proxy' || raw === 'jump' || raw === 'direct_nic') return raw;
  return 'system';
}

export function validateSshRouteFields(
  locale: string,
  mode: SshRouteMode,
  proxyUrl: string,
  jumpHostId: string,
): string | null {
  const t = (k: string) => translate(locale, k);
  if (mode === 'proxy') {
    const trimmed = proxyUrl.trim();
    if (!trimmed || !/^(socks5h?|http|https):\/\/\S+$/i.test(trimmed)) {
      return t('host.route.errInvalidProxy');
    }
  }
  if (mode === 'jump' && !jumpHostId.trim()) {
    return t('host.route.errMissingJumpHost');
  }
  return null;
}

export function SshRoutePolicySection({
  prefix,
  locale,
  sshRouteMode,
  sshProxyUrl,
  sshJumpHostId,
  sshBindNic,
  consoleUrl,
  consoleNote,
  hosts,
  currentHostId,
  physicalNics,
  onChangeRouteMode,
  onChangeProxyUrl,
  onChangeJumpHostId,
  onChangeBindNic,
  onChangeConsoleUrl,
  onChangeConsoleNote,
}: SshRoutePolicySectionProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const jumpCandidates = hosts.filter((h) => h.id !== currentHostId);
  const selectedJumpHost = jumpCandidates.find((h) => h.id === sshJumpHostId);
  const selectedNic = physicalNics.find((n) => n.name === sshBindNic);

  const nicLabel = (nic: PhysicalNICInfo): string => {
    const ip = nic.ipv4?.[0] || nic.ipv6?.[0] || '';
    return ip ? `${nic.name} (${ip})` : nic.name;
  };

  return (
    <div
      className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3"
      data-testid={`${prefix}-ssh-route-section`}
    >
      <div className="flex items-center justify-between gap-2 text-[11.5px]">
        <span className="flex items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
          <NetworkIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
          <span>{t('host.route.sectionTitle')}</span>
        </span>
        <span className="text-[10.5px] text-[var(--rh-text-muted)]">{t('host.route.sectionHint')}</span>
      </div>

      <div className="flex flex-col gap-1 text-[11.5px]">
        <span className="text-[var(--rh-text-secondary)]">{t('host.route.modeLabel')}</span>
        <Select
          value={sshRouteMode}
          onValueChange={(v) => {
            if (v) onChangeRouteMode(normalizeSshRouteMode(v));
          }}
        >
          <SelectTrigger
            aria-label={t('host.route.modeLabel')}
            data-testid={`${prefix}-ssh-route-select`}
          >
            <SelectValue>{t(`host.route.mode.${sshRouteMode}`)}</SelectValue>
          </SelectTrigger>
          <SelectPopup>
            <SelectItem value="system">{t('host.route.mode.system')}</SelectItem>
            <SelectItem value="proxy">{t('host.route.mode.proxy')}</SelectItem>
            <SelectItem value="jump">{t('host.route.mode.jump')}</SelectItem>
            <SelectItem value="direct_nic">{t('host.route.mode.direct_nic')}</SelectItem>
          </SelectPopup>
        </Select>
      </div>

      {sshRouteMode === 'proxy' && (
        <label className="flex flex-col gap-1 text-[11.5px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.route.proxyUrlLabel')} *</span>
          <Input
            aria-label={t('host.route.proxyUrlLabel')}
            data-testid={`${prefix}-ssh-proxy-input`}
            className="mono"
            placeholder="socks5://127.0.0.1:1080"
            value={sshProxyUrl}
            onChange={(e) => onChangeProxyUrl(e.target.value)}
          />
        </label>
      )}

      {sshRouteMode === 'jump' && (
        <div className="flex flex-col gap-1 text-[11.5px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.route.jumpHostLabel')} *</span>
          {jumpCandidates.length === 0 ? (
            <div
              className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-[11px] text-[var(--rh-text-muted)]"
              data-testid={`${prefix}-no-jump-hosts`}
            >
              {t('host.route.noJumpHosts')}
            </div>
          ) : (
            <Select
              value={sshJumpHostId || NONE_JUMP_SENTINEL}
              onValueChange={(v) => {
                if (v !== null) onChangeJumpHostId(v === NONE_JUMP_SENTINEL ? '' : v);
              }}
            >
              <SelectTrigger
                aria-label={t('host.route.jumpHostLabel')}
                data-testid={`${prefix}-ssh-jump-select`}
              >
                <SelectValue>
                  {selectedJumpHost
                    ? `${selectedJumpHost.name} (${selectedJumpHost.host})`
                    : t('host.route.selectJumpHost')}
                </SelectValue>
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value={NONE_JUMP_SENTINEL}>{t('host.route.selectJumpHost')}</SelectItem>
                {jumpCandidates.map((h) => (
                  <SelectItem key={h.id} value={h.id}>
                    {h.name} ({h.host})
                  </SelectItem>
                ))}
              </SelectPopup>
            </Select>
          )}
        </div>
      )}

      {sshRouteMode === 'direct_nic' && (
        <div className="flex flex-col gap-1 text-[11.5px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.route.bindNicLabel')}</span>
          {physicalNics.length > 0 ? (
            <Select
              value={sshBindNic || AUTO_NIC_SENTINEL}
              onValueChange={(v) => {
                if (v !== null) onChangeBindNic(v === AUTO_NIC_SENTINEL ? '' : v);
              }}
            >
              <SelectTrigger
                aria-label={t('host.route.bindNicLabel')}
                data-testid={`${prefix}-ssh-nic-select`}
              >
                <SelectValue>
                  {selectedNic ? nicLabel(selectedNic) : sshBindNic || t('host.route.autoNic')}
                </SelectValue>
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value={AUTO_NIC_SENTINEL}>{t('host.route.autoNic')}</SelectItem>
                {physicalNics.map((nic) => (
                  <SelectItem key={nic.name} value={nic.name}>
                    {nicLabel(nic)}
                  </SelectItem>
                ))}
              </SelectPopup>
            </Select>
          ) : (
            <Input
              aria-label={t('host.route.bindNicLabel')}
              data-testid={`${prefix}-ssh-nic-input`}
              className="mono"
              placeholder={t('host.route.nicPlaceholder')}
              value={sshBindNic}
              onChange={(e) => onChangeBindNic(e.target.value)}
            />
          )}
        </div>
      )}

      <div className="rh-grid-2 pt-0.5">
        <label className="flex flex-col gap-1 text-[11.5px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.route.consoleUrlLabel')}</span>
          <Input
            aria-label={t('host.route.consoleUrlLabel')}
            data-testid={`${prefix}-console-url-input`}
            className="mono"
            placeholder="https://panel.example.com"
            value={consoleUrl}
            onChange={(e) => onChangeConsoleUrl(e.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1 text-[11.5px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.route.consoleNoteLabel')}</span>
          <Input
            aria-label={t('host.route.consoleNoteLabel')}
            data-testid={`${prefix}-console-note-input`}
            placeholder={t('host.route.consoleNotePlaceholder')}
            value={consoleNote}
            onChange={(e) => onChangeConsoleNote(e.target.value)}
          />
        </label>
      </div>
    </div>
  );
}
