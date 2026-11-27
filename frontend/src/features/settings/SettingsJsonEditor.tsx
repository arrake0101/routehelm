import type * as React from 'react';
import { Alert, AlertDescription, AlertTitle, Badge, Button, Card, CardContent, CardHeader, CardTitle, Textarea } from '@/components/ui';
import { translate } from '@/lib/i18n';

export interface SettingsJsonEditorProps {
  rawJson: string;
  schemaValid: boolean;
  schemaErrors: string[];
  locale: string;
  onChangeRaw: (nextRaw: string) => void;
  onSaveRaw: () => void;
  onFormat: () => void;
}

export function SettingsJsonEditor({
  rawJson,
  schemaValid,
  schemaErrors,
  locale,
  onChangeRaw,
  onSaveRaw,
  onFormat,
}: SettingsJsonEditorProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="settings-json-editor">
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="mono">~/.routehelm/settings.json</CardTitle>
            <Badge variant={schemaValid ? 'success' : 'danger'}>
              {schemaValid ? t('core.settings.schema.valid') : t('core.settings.schema.invalid')}
            </Badge>
            <Badge variant="warning">[LOCKED: HITL REQUIRED] agent / workflow / updater</Badge>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button size="sm" variant="outline" aria-label="Format settings JSON" onClick={onFormat}>
              Format
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={!schemaValid}
              aria-label={t('core.settings.preview.save')}
              onClick={onSaveRaw}
              data-testid="save-raw-json-btn"
            >
              {t('core.settings.preview.save')}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-2.5">
          {!schemaValid && schemaErrors.length > 0 && (
            <Alert variant="danger">
              <div>
                <AlertTitle>{t('core.settings.schema.invalid')}</AlertTitle>
                <AlertDescription>{schemaErrors.join(' | ')}</AlertDescription>
              </div>
            </Alert>
          )}
          <Textarea
            aria-label="Raw settings.json editor"
            rows={20}
            value={rawJson}
            onChange={(e) => onChangeRaw(e.target.value)}
            className="mono min-h-[380px] bg-[var(--rh-bg-terminal)] text-[var(--rh-term-fg)] text-[12px] leading-[1.55]"
            data-testid="raw-json-textarea"
          />
        </CardContent>
      </Card>
    </div>
  );
}
