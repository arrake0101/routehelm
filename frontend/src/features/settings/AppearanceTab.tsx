import { Loader2 } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Textarea,
} from '@/components/ui';
import { translate } from '@/lib/i18n';
import type { DensityMode, Settings, ThemeMode } from '@/lib/settings-schema';
import { auditThemeWcag, BUILTIN_PRESETS, resolveEffectiveMode } from '@/lib/theme';

function syncTealOverridesForMode(
  overrides: Record<string, string> | undefined,
  targetMode: 'light' | 'dark',
): Record<string, string> | null {
  if (!overrides || overrides['--rh-primary'] !== '#0f766e') return null;
  const brand = overrides['--rh-brand-text'];
  if (brand !== '#0f766e' && brand !== '#2dd4bf') return null;
  return {
    ...overrides,
    '--rh-brand-text': targetMode === 'dark' ? '#2dd4bf' : '#0f766e',
    '--rh-primary-soft':
      targetMode === 'dark' ? 'rgba(20, 184, 166, 0.14)' : 'rgba(15, 118, 110, 0.10)',
    '--rh-primary-border':
      targetMode === 'dark' ? 'rgba(45, 212, 191, 0.30)' : 'rgba(15, 118, 110, 0.28)',
  };
}

export interface AppearanceTabProps {
  settings: Settings;
  dirtyPreview: boolean;
  locale: string;
  exportedSliceJson: string;
  importWarning: string;
  importError?: string;
  onPreviewPatch: (ops: Array<{ path: string; value: unknown }>) => void;
  onSavePreview: () => void | Promise<void>;
  onUndo: () => void | Promise<void>;
  onUndoSaved?: () => void | Promise<void>;
  onExportSlice: () => void | Promise<void>;
  onImportSlice: (rawJson: string) => void | Promise<void>;
}

export function AppearanceTab({
  settings,
  dirtyPreview,
  locale,
  exportedSliceJson,
  importWarning,
  importError,
  onPreviewPatch,
  onSavePreview,
  onUndo,
  onUndoSaved,
  onExportSlice,
  onImportSlice,
}: AppearanceTabProps): React.ReactElement {
  const [importDraft, setImportDraft] = useState(exportedSliceJson);
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const audit = useMemo(() => auditThemeWcag(settings.appearance), [settings.appearance]);

  useEffect(() => {
    if (exportedSliceJson) {
      setImportDraft(exportedSliceJson);
    }
  }, [exportedSliceJson]);

  const presetLabel = (presetId: string, fallbackName: string): string => {
    if (presetId === 'routehelm-daylight') return t('core.settings.appearance.presetDaylight');
    if (presetId === 'obsidian-charcoal-v2') return t('core.settings.appearance.presetObsidian');
    return fallbackName;
  };

  const runBusy = async (key: string, fn: () => void | Promise<void>) => {
    if (busyAction) return;
    setBusyAction(key);
    try {
      await fn();
    } finally {
      setBusyAction(null);
    }
  };

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="appearance-tab">
      {dirtyPreview && (
        <div className="rh-banner is-preview" data-testid="hot-preview-banner">
          <span className="text-[12px] font-medium text-[var(--rh-text-primary)]">
            {t('core.settings.preview.banner')}
          </span>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant="outline"
              disabled={busyAction !== null}
              aria-label={t('core.settings.preview.undo')}
              onClick={() => void runBusy('undo', onUndo)}
              data-testid="preview-undo-btn"
            >
              {busyAction === 'undo' && <Loader2 className="h-3 w-3 animate-spin" />}
              {t('core.settings.preview.undo')}
            </Button>
            <Button
              size="xs"
              variant="primary"
              disabled={busyAction !== null}
              aria-label={t('core.settings.preview.save')}
              onClick={() => void runBusy('save', onSavePreview)}
              data-testid="preview-save-btn"
            >
              {busyAction === 'save' && <Loader2 className="h-3 w-3 animate-spin" />}
              {t('core.settings.preview.save')}
            </Button>
          </div>
        </div>
      )}

      <div className="grid grid-cols-1 gap-3 @[760px]:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>{t('core.settings.appearance.presets')}</CardTitle>
            <div className="flex items-center gap-1.5">
              {!dirtyPreview && onUndoSaved && (
                <Button
                  size="xs"
                  variant="ghost"
                  disabled={busyAction !== null}
                  aria-label={t('core.settings.preview.undoSaved')}
                  onClick={() => void runBusy('undoSaved', onUndoSaved)}
                  data-testid="undo-saved-btn"
                >
                  {busyAction === 'undoSaved' && <Loader2 className="h-3 w-3 animate-spin" />}
                  {t('core.settings.preview.undoSaved')}
                </Button>
              )}
              <Badge variant={audit.passed ? 'success' : 'danger'}>
                WCAG AA {audit.minRatio}:1
              </Badge>
            </div>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <div className="flex flex-wrap gap-2">
              {BUILTIN_PRESETS.map((preset) => {
                const active = settings.appearance.theme === preset.id;
                const swatchBg = preset.tokens['--rh-bg-canvas'];
                const swatchAccent = preset.tokens['--rh-primary'];
                const displayName = presetLabel(preset.id, preset.name);
                return (
                  <Button
                    key={preset.id}
                    size="sm"
                    variant={active ? 'primary' : 'default'}
                    data-risk-tier="low"
                    aria-label={t('core.settings.appearance.selectPresetAria', { name: displayName })}
                    onClick={() => {
                      const ops: Array<{ path: string; value: unknown }> = [
                        { path: 'appearance.mode', value: preset.mode },
                        { path: 'appearance.theme', value: preset.id },
                      ];
                      const synced = syncTealOverridesForMode(
                        settings.appearance.overrides,
                        preset.mode,
                      );
                      if (synced) {
                        ops.push({ path: 'appearance.overrides', value: synced });
                      }
                      onPreviewPatch(ops);
                    }}
                    data-testid={`preset-${preset.id}`}
                    className="gap-2"
                  >
                    <span
                      aria-hidden="true"
                      className="inline-flex h-3.5 w-3.5 items-center justify-center rounded-full border border-black/15"
                      style={{ background: swatchBg }}
                    >
                      <span
                        className="h-1.5 w-1.5 rounded-full"
                        style={{ background: swatchAccent }}
                      />
                    </span>
                    <span>{displayName}</span>
                  </Button>
                );
              })}
              <Button
                size="sm"
                variant="default"
                data-risk-tier="low"
                aria-label={t('core.settings.appearance.tealAccent')}
                onClick={() => {
                  const effectiveMode = resolveEffectiveMode(settings.appearance.mode);
                  onPreviewPatch([
                    {
                      path: 'appearance.overrides',
                      value: {
                        ...(settings.appearance.overrides ?? {}),
                        '--rh-primary': '#0f766e',
                        '--rh-brand-text': effectiveMode === 'dark' ? '#2dd4bf' : '#0f766e',
                        '--rh-primary-soft':
                          effectiveMode === 'dark'
                            ? 'rgba(20, 184, 166, 0.14)'
                            : 'rgba(15, 118, 110, 0.10)',
                        '--rh-primary-border':
                          effectiveMode === 'dark'
                            ? 'rgba(45, 212, 191, 0.30)'
                            : 'rgba(15, 118, 110, 0.28)',
                      },
                    },
                  ]);
                }}
                className="gap-2"
              >
                <span
                  aria-hidden="true"
                  className="inline-block h-2.5 w-2.5 rounded-full"
                  style={{ background: '#0f766e' }}
                />
                <span>{t('core.settings.appearance.tealAccent')}</span>
              </Button>
            </div>

            <div className="grid grid-cols-1 gap-2.5 @[360px]:grid-cols-3">
              {(() => {
                const modeLabel = (m: ThemeMode) =>
                  m === 'dark'
                    ? t('core.settings.appearance.modeDark')
                    : m === 'auto'
                      ? t('core.settings.appearance.modeAuto')
                      : t('core.settings.appearance.modeLight');
                const densityLabel = (d: DensityMode) =>
                  d === 'compact'
                    ? t('core.settings.appearance.densityCompact')
                    : d === 'comfortable'
                      ? t('core.settings.appearance.densityComfortable')
                      : t('core.settings.appearance.densityBalanced');
                return (
                  <>
                    <label className="flex min-w-0 flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span className="truncate font-medium">{t('core.settings.appearance.mode')}</span>
                      <Select
                        value={settings.appearance.mode}
                        onValueChange={(val) => {
                          if (!val) return;
                          const mode = val as ThemeMode;
                          const ops: Array<{ path: string; value: unknown }> = [
                            { path: 'appearance.mode', value: mode },
                          ];
                          const synced = syncTealOverridesForMode(
                            settings.appearance.overrides,
                            resolveEffectiveMode(mode),
                          );
                          if (synced) {
                            ops.push({ path: 'appearance.overrides', value: synced });
                          }
                          onPreviewPatch(ops);
                        }}
                      >
                        <SelectTrigger
                          aria-label={t('core.settings.appearance.mode')}
                          data-testid="appearance-mode-select"
                          className="w-full min-w-0"
                        >
                          <SelectValue>{modeLabel(settings.appearance.mode)}</SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          <SelectItem value="light" aria-label={`${modeLabel('light')} (light)`}>
                            {modeLabel('light')}
                          </SelectItem>
                          <SelectItem value="dark" aria-label={`${modeLabel('dark')} (dark)`}>
                            {modeLabel('dark')}
                          </SelectItem>
                          <SelectItem value="auto" aria-label={`${modeLabel('auto')} (auto)`}>
                            {modeLabel('auto')}
                          </SelectItem>
                        </SelectPopup>
                      </Select>
                    </label>

                    <label className="flex min-w-0 flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span className="truncate font-medium">{t('core.settings.appearance.density')}</span>
                      <Select
                        value={settings.appearance.density}
                        onValueChange={(val) =>
                          val && onPreviewPatch([{ path: 'appearance.density', value: val as DensityMode }])
                        }
                      >
                        <SelectTrigger
                          aria-label={t('core.settings.appearance.density')}
                          data-testid="appearance-density-select"
                          className="w-full min-w-0"
                        >
                          <SelectValue>{densityLabel(settings.appearance.density)}</SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          <SelectItem value="compact" aria-label={`${densityLabel('compact')} (compact)`}>
                            {densityLabel('compact')}
                          </SelectItem>
                          <SelectItem value="balanced" aria-label={`${densityLabel('balanced')} (balanced)`}>
                            {densityLabel('balanced')}
                          </SelectItem>
                          <SelectItem value="comfortable" aria-label={`${densityLabel('comfortable')} (comfortable)`}>
                            {densityLabel('comfortable')}
                          </SelectItem>
                        </SelectPopup>
                      </Select>
                    </label>

                    <label className="flex min-w-0 flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span className="truncate font-medium">{t('core.settings.appearance.radius')}</span>
                      <Select
                        value={String(settings.appearance.radius)}
                        onValueChange={(val) =>
                          val && onPreviewPatch([{ path: 'appearance.radius', value: Number(val) }])
                        }
                      >
                        <SelectTrigger
                          aria-label={t('core.settings.appearance.radius')}
                          data-testid="appearance-radius-select"
                          className="w-full min-w-0"
                        >
                          <SelectValue>{`${settings.appearance.radius}px`}</SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          <SelectItem value="6">6px</SelectItem>
                          <SelectItem value="8">8px</SelectItem>
                          <SelectItem value="12">12px</SelectItem>
                        </SelectPopup>
                      </Select>
                    </label>
                  </>
                );
              })()}
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t('core.settings.appearance.sliceTitle')}</CardTitle>
            <Badge variant="primary">{t('core.settings.appearance.sliceBadge')}</Badge>
          </CardHeader>
          <CardContent className="flex flex-col gap-2.5">
            <div className="flex flex-wrap gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={busyAction !== null}
                aria-label={t('core.settings.theme.exportSlice')}
                onClick={() => void runBusy('export', onExportSlice)}
                data-testid="export-theme-slice-btn"
              >
                {busyAction === 'export' && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.settings.theme.exportSlice')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                disabled={busyAction !== null || !importDraft.trim()}
                aria-label={t('core.settings.theme.importSlice')}
                onClick={() => void runBusy('import', () => onImportSlice(importDraft))}
                data-testid="import-theme-slice-btn"
              >
                {busyAction === 'import' && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.settings.theme.importSlice')}
              </Button>
            </div>

            {importError && (
              <Alert variant="danger" data-testid="theme-import-error-alert">
                <div>
                  <AlertTitle>{t('core.settings.appearance.importError')}</AlertTitle>
                  <AlertDescription>{importError}</AlertDescription>
                </div>
              </Alert>
            )}

            {importWarning && (
              <Alert variant="warning">
                <div>
                  <AlertTitle>{t('core.settings.appearance.sanitizedImport')}</AlertTitle>
                  <AlertDescription>{importWarning}</AlertDescription>
                </div>
              </Alert>
            )}

            <Textarea
              aria-label={t('core.settings.appearance.sliceTextareaAria')}
              rows={5}
              placeholder='{"schemaVersion":2,"name":"custom","mode":"dark",...}'
              value={importDraft}
              onChange={(e) => setImportDraft(e.target.value)}
              className="mono text-[11.5px]"
              data-testid="theme-slice-textarea"
            />
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.settings.appearance.auditTitle')}</CardTitle>
          <Badge variant={audit.passed ? 'success' : 'danger'}>
            {audit.passed ? t('core.settings.appearance.auditPass') : t('core.settings.appearance.auditFail')}
          </Badge>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="rh-term">
            <pre>{`root@jp-tokyo-01:~# uname -a && systemctl is-active sing-box\nLinux jp-tokyo-01 6.8.0-amd64 #1 SMP PREEMPT_DYNAMIC\nactive`}</pre>
          </div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('core.settings.appearance.tokenPair')}</TableHead>
                <TableHead>{t('core.settings.appearance.foreground')}</TableHead>
                <TableHead>{t('core.settings.appearance.background')}</TableHead>
                <TableHead>{t('core.settings.appearance.ratio')}</TableHead>
                <TableHead>AA</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {audit.pairs.map((p) => (
                <TableRow key={p.name}>
                  <TableCell className="mono">{p.name}</TableCell>
                  <TableCell className="mono">{p.foreground}</TableCell>
                  <TableCell className="mono">{p.background}</TableCell>
                  <TableCell className="mono">{p.ratio.toFixed(2)}:1</TableCell>
                  <TableCell>
                    <Badge variant={p.passAA ? 'success' : 'danger'}>
                      {p.passAA ? t('core.settings.appearance.passLabel') : t('core.settings.appearance.failLabel')}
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
