import type * as React from 'react';
import { useMemo, useState } from 'react';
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
import { auditThemeWcag, BUILTIN_PRESETS } from '@/lib/theme';

export interface AppearanceTabProps {
  settings: Settings;
  dirtyPreview: boolean;
  locale: string;
  exportedSliceJson: string;
  importWarning: string;
  importError?: string;
  onPreviewPatch: (ops: Array<{ path: string; value: unknown }>) => void;
  onSavePreview: () => void;
  onUndo: () => void;
  onUndoSaved?: () => void;
  onExportSlice: () => void;
  onImportSlice: (rawJson: string) => void;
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
  const [importDraft, setImportDraft] = useState('');
  const t = (k: string) => translate(locale, k);
  const audit = useMemo(() => auditThemeWcag(settings.appearance), [settings.appearance]);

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
              aria-label={t('core.settings.preview.undo')}
              onClick={onUndo}
              data-testid="preview-undo-btn"
            >
              {t('core.settings.preview.undo')}
            </Button>
            <Button
              size="xs"
              variant="primary"
              aria-label={t('core.settings.preview.save')}
              onClick={onSavePreview}
              data-testid="preview-save-btn"
            >
              {t('core.settings.preview.save')}
            </Button>
          </div>
        </div>
      )}

      <div className="rh-grid-2">
        <Card>
          <CardHeader>
            <CardTitle>{t('core.settings.appearance.presets')}</CardTitle>
            <div className="flex items-center gap-1.5">
              {!dirtyPreview && onUndoSaved && (
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={t('core.settings.preview.undoSaved')}
                  onClick={onUndoSaved}
                  data-testid="undo-saved-btn"
                >
                  {t('core.settings.preview.undoSaved')}
                </Button>
              )}
              <Badge variant={audit.passed ? 'success' : 'danger'}>
                WCAG AA {audit.minRatio}:1
              </Badge>
            </div>
          </CardHeader>
          <CardContent className="flex flex-col gap-2.5">
            <div className="flex flex-wrap gap-2">
              {BUILTIN_PRESETS.map((preset) => {
                const active = settings.appearance.theme === preset.id;
                return (
                  <Button
                    key={preset.id}
                    size="sm"
                    variant={active ? 'primary' : 'outline'}
                    data-risk-tier="low"
                    aria-label={`Select theme preset ${preset.id}`}
                    onClick={() =>
                      onPreviewPatch([
                        { path: 'appearance.mode', value: preset.mode },
                        { path: 'appearance.theme', value: preset.id },
                      ])
                    }
                    data-testid={`preset-${preset.id}`}
                  >
                    {preset.name}
                  </Button>
                );
              })}
              <Button
                size="sm"
                variant="outline"
                data-risk-tier="low"
                aria-label="Apply Teal accent token"
                onClick={() =>
                  onPreviewPatch([
                    {
                      path: 'appearance.overrides',
                      value: {
                        ...(settings.appearance.overrides ?? {}),
                        '--rh-primary': '#0d9488',
                        '--rh-brand-text': '#0f766e',
                      },
                    },
                  ])
                }
              >
                {t('core.settings.appearance.tealAccent')}
              </Button>
            </div>

            <div className="rh-grid-3">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('core.settings.appearance.mode')}</span>
                <Select
                  value={settings.appearance.mode}
                  onValueChange={(val) =>
                    val && onPreviewPatch([{ path: 'appearance.mode', value: val as ThemeMode }])
                  }
                >
                  <SelectTrigger aria-label="Appearance mode" data-testid="appearance-mode-select">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="light">light</SelectItem>
                    <SelectItem value="dark">dark</SelectItem>
                    <SelectItem value="auto">auto</SelectItem>
                  </SelectPopup>
                </Select>
              </label>

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('core.settings.appearance.density')}</span>
                <Select
                  value={settings.appearance.density}
                  onValueChange={(val) =>
                    val && onPreviewPatch([{ path: 'appearance.density', value: val as DensityMode }])
                  }
                >
                  <SelectTrigger aria-label="Appearance density" data-testid="appearance-density-select">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="compact">compact</SelectItem>
                    <SelectItem value="balanced">balanced</SelectItem>
                    <SelectItem value="comfortable">comfortable</SelectItem>
                  </SelectPopup>
                </Select>
              </label>

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('core.settings.appearance.radius')}</span>
                <Select
                  value={String(settings.appearance.radius)}
                  onValueChange={(val) =>
                    val && onPreviewPatch([{ path: 'appearance.radius', value: Number(val) }])
                  }
                >
                  <SelectTrigger aria-label="Corner radius" data-testid="appearance-radius-select">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="6">6px</SelectItem>
                    <SelectItem value="8">8px</SelectItem>
                    <SelectItem value="12">12px</SelectItem>
                  </SelectPopup>
                </Select>
              </label>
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
                aria-label={t('core.settings.theme.exportSlice')}
                onClick={onExportSlice}
                data-testid="export-theme-slice-btn"
              >
                {t('core.settings.theme.exportSlice')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                disabled={!importDraft.trim()}
                aria-label={t('core.settings.theme.importSlice')}
                onClick={() => onImportSlice(importDraft)}
                data-testid="import-theme-slice-btn"
              >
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
              aria-label="Theme slice JSON input or output"
              rows={5}
              placeholder='{"schemaVersion":2,"name":"custom","mode":"dark",...}'
              value={importDraft || exportedSliceJson}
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
                      {p.passAA ? 'PASS' : 'FAIL'}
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
