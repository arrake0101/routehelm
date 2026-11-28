import {
  GlobeIcon,
  Maximize2Icon,
  MinusIcon,
  MoonIcon,
  PanelLeftIcon,
  SunIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { Button } from '@/components/ui';
import { detectRuntimeMode } from '@/lib/bridge';

export interface TitlebarProps {
  breadcrumb: string;
  effectiveMode: 'light' | 'dark';
  locale: string;
  railExpanded: boolean;
  onToggleRail: () => void;
  onToggleTheme: () => void;
  onToggleLocale: () => void;
  onRequestClose?: () => void;
}

export function Titlebar({
  breadcrumb,
  effectiveMode,
  locale,
  railExpanded,
  onToggleRail,
  onToggleTheme,
  onToggleLocale,
  onRequestClose,
}: TitlebarProps): React.ReactElement {
  const handleWinAction = async (action: 'min' | 'max' | 'close') => {
    if (action === 'close' && onRequestClose) {
      onRequestClose();
      return;
    }
    if (detectRuntimeMode() !== 'wails') return;
    try {
      const rt = await import('@wailsio/runtime');
      if (action === 'min') await rt.Window.Minimise();
      if (action === 'max') await rt.Window.ToggleMaximise();
      if (action === 'close') await rt.Window.Close();
    } catch {
      // ignore outside Wails
    }
  };

  return (
    <header className="rh-titlebar" data-testid="titlebar">
      <div className="rh-titlebar-left">
        <Button
          variant="ghost"
          size="icon"
          className="rh-titlebar-toggle"
          aria-label={railExpanded ? 'Collapse navigation rail' : 'Expand navigation rail'}
          aria-expanded={railExpanded}
          onClick={onToggleRail}
        >
          <PanelLeftIcon className="h-3.5 w-3.5" />
        </Button>
        <span className="rh-titlebar-crumb">{breadcrumb}</span>
      </div>

      {/* Wails drag region strictly restricted to empty center spacer */}
      <div className="rh-titlebar-drag" data-wails-drag="" />

      <div className="rh-titlebar-actions">
        <Button
          variant="ghost"
          size="xs"
          aria-label="Quick switch interface language"
          onClick={onToggleLocale}
          className="h-[22px] px-1.5 text-[11px]"
        >
          <GlobeIcon className="h-3 w-3" />
          <span className="rh-btn-text-hide mono">{locale}</span>
        </Button>
        <Button
          variant="ghost"
          size="icon"
          aria-label={effectiveMode === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
          onClick={onToggleTheme}
          className="h-[22px] w-[24px]"
        >
          {effectiveMode === 'dark' ? (
            <SunIcon className="h-3.5 w-3.5" />
          ) : (
            <MoonIcon className="h-3.5 w-3.5" />
          )}
        </Button>
        <div className="rh-win-controls">
          <button
            type="button"
            className="rh-win-btn"
            aria-label="Minimize window"
            onClick={() => void handleWinAction('min')}
          >
            <MinusIcon className="h-3 w-3" />
          </button>
          <button
            type="button"
            className="rh-win-btn"
            aria-label="Maximize window"
            onClick={() => void handleWinAction('max')}
          >
            <Maximize2Icon className="h-3 w-3" />
          </button>
          <button
            type="button"
            className="rh-win-btn"
            aria-label="Close window"
            onClick={() => void handleWinAction('close')}
          >
            <XIcon className="h-3 w-3" />
          </button>
        </div>
      </div>
    </header>
  );
}
