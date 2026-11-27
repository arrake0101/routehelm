import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { App } from '@/App';

describe('Desktop Shell Frame, Palette & Live Log Bar', () => {
  it('toggles 52px/172px rail, opens Command Palette, expands Live Log Bar, and sets aria-labels', async () => {
    render(<App />);

    const rail = await screen.findByTestId('nav-rail');
    expect(rail.className).toBe('rh-rail');

    // Expand rail
    const toggleRailBtn = screen.getByRole('button', { name: /navigation rail/i });
    fireEvent.click(toggleRailBtn);
    await waitFor(() => {
      expect(screen.getByTestId('nav-rail').className).toContain('is-expanded');
    });

    // Open Command Palette via rail button and navigate to Workflows
    fireEvent.click(screen.getByTestId('rail-palette'));
    const paletteInput = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput, { target: { value: 'Workflow' } });
    fireEvent.keyDown(paletteInput, { key: 'Enter' });

    await waitFor(() => {
      expect(screen.queryByTestId('palette-input')).not.toBeInTheDocument();
    });

    // Expand bottom Live Log Bar and verify REDACTED marker & pure ASCII log stream
    fireEvent.click(screen.getByTestId('logbar-toggle'));
    const logStream = await screen.findByRole('log');
    expect(logStream.textContent).toContain('[REDACTED_SECRET]');
    expect(/[\u4e00-\u9fff]/.test(logStream.textContent ?? '')).toBe(false);

    // Every button on page has accessible name
    for (const btn of screen.getAllByRole('button')) {
      const name = btn.getAttribute('aria-label') || btn.textContent?.trim();
      expect(name, 'Interactive button missing accessible name').toBeTruthy();
    }
  });
});
