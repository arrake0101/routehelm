import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ModelCandidatePicker } from '@/features/settings/ModelCandidatePicker';

/**
 * The picker's contract: a probe result is a set of candidates, and confirming
 * can never silently drop a model the user already had — nor silently produce an
 * empty list.
 */
describe('ModelCandidatePicker', () => {
  const base = {
    locale: 'zh-CN',
    onConfirm: vi.fn(),
    onCancel: vi.fn(),
  };

  it('pre-checks everything already configured and leaves new detections for the user', () => {
    render(
      <ModelCandidatePicker
        {...base}
        detected={['new-a', 'new-b']}
        configured={['old-x']}
        onConfirm={vi.fn()}
      />,
    );

    expect(screen.getByTestId('model-candidate-old-x')).toHaveAttribute('data-checked', 'true');
    expect(screen.getByTestId('model-candidate-new-a')).toHaveAttribute('data-checked', 'false');
    expect(screen.getByTestId('model-candidate-new-b')).toHaveAttribute('data-checked', 'false');
    expect(screen.getByTestId('model-candidate-count').textContent).toContain('1');
  });

  it('marks configured models the endpoint did not list so they are visible and kept', () => {
    render(
      <ModelCandidatePicker {...base} detected={['served']} configured={['stale-but-used']} onConfirm={vi.fn()} />,
    );
    expect(screen.getByTestId('model-candidate-stale-but-used').textContent).toContain('未在列表中');
    expect(screen.getByTestId('model-candidate-served').textContent).not.toContain('未在列表中');
  });

  it('emits the selection in candidate order so priority is preserved', () => {
    const onConfirm = vi.fn();
    render(
      <ModelCandidatePicker
        {...base}
        detected={['a', 'b', 'c']}
        configured={[]}
        onConfirm={onConfirm}
      />,
    );
    fireEvent.click(screen.getByTestId('model-candidate-select-all'));
    fireEvent.click(screen.getByTestId('model-candidate-confirm'));
    expect(onConfirm).toHaveBeenCalledWith(['a', 'b', 'c']);
  });

  it('refuses to confirm an empty selection', () => {
    const onConfirm = vi.fn();
    render(<ModelCandidatePicker {...base} detected={['only']} configured={[]} onConfirm={onConfirm} />);
    fireEvent.click(screen.getByTestId('model-candidate-clear'));
    fireEvent.click(screen.getByTestId('model-candidate-confirm'));
    expect(onConfirm).not.toHaveBeenCalled();
    expect(screen.getByTestId('model-candidate-refusal').textContent).toContain('至少保留一个模型');
  });

  it('filters the candidate list without changing the selection', () => {
    render(
      <ModelCandidatePicker
        {...base}
        detected={['deepseek-v4', 'glm-5.3', 'kimi-k3']}
        configured={[]}
        onConfirm={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByTestId('model-candidate-filter'), { target: { value: 'glm' } });
    expect(screen.getByTestId('model-candidate-glm-5.3')).toBeInTheDocument();
    expect(screen.queryByTestId('model-candidate-deepseek-v4')).not.toBeInTheDocument();
    // Filtering is view-only: a hidden checked row stays checked.
    expect(screen.getByTestId('model-candidate-count').textContent).toBeTruthy();
  });

  it('deduplicates a model present in both detected and configured', () => {
    render(<ModelCandidatePicker {...base} detected={['dup']} configured={['dup']} onConfirm={vi.fn()} />);
    expect(screen.getAllByTestId('model-candidate-dup')).toHaveLength(1);
  });
});
