import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  AgentSessionStore,
  MODEL_SELECTION_STORAGE_KEY,
  readStoredModelSelection,
  writeStoredModelSelection,
} from '@/features/agent/agentSessionStore';

/**
 * The composer's model choice must survive an app restart.
 *
 * The distinction that matters: only an explicit pick by the user is a
 * preference. Derived routing defaults and per-session restores also flow
 * through the same state, and none of them may rewrite what the next launch
 * comes back to — otherwise merely reading old conversations would drag the
 * "last choice" around.
 */
describe('Agent model selection persistence', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  afterEach(() => {
    window.localStorage.clear();
    vi.restoreAllMocks();
  });

  it('starts with no selection when nothing was ever stored', () => {
    const store = new AgentSessionStore();
    const snap = store.getSnapshot();
    expect(snap.selectedProviderId).toBe('');
    expect(snap.selectedModelId).toBe('');
    expect(snap.hasManualModelOverride).toBe(false);
  });

  it('restores a stored pick on construction and marks it as a manual override', () => {
    writeStoredModelSelection({ providerId: 'wb', modelId: 'deepseek-v4.1-flash-1017' });

    const store = new AgentSessionStore();
    const snap = store.getSnapshot();
    expect(snap.selectedProviderId).toBe('wb');
    expect(snap.selectedModelId).toBe('deepseek-v4.1-flash-1017');
    // Must be true, or the routing-default effect would immediately overwrite it.
    expect(snap.hasManualModelOverride).toBe(true);
  });

  it('rememberModelSelection persists, so the next store instance sees it', () => {
    const first = new AgentSessionStore();
    first.rememberModelSelection('wb', 'glm-5.3');

    expect(readStoredModelSelection()).toEqual({ providerId: 'wb', modelId: 'glm-5.3' });

    const second = new AgentSessionStore();
    expect(second.getSnapshot().selectedProviderId).toBe('wb');
    expect(second.getSnapshot().selectedModelId).toBe('glm-5.3');
  });

  it('setModelSelection alone never writes storage', () => {
    const store = new AgentSessionStore();
    // This is how routing defaults and per-session restores arrive.
    store.setModelSelection('routing-default-pid', 'routing-default-model', false);
    expect(readStoredModelSelection()).toBeNull();

    store.setModelSelection('session-pid', 'session-model', true);
    expect(readStoredModelSelection()).toBeNull();
  });

  it('ignores a stored entry that is malformed instead of wedging the composer', () => {
    const bad = [
      'not json',
      '{}',
      '[]',
      '{"providerId":"","modelId":"m"}',
      '{"providerId":"p","modelId":""}',
      '{"providerId":123,"modelId":"m"}',
    ];
    for (const raw of bad) {
      window.localStorage.setItem(MODEL_SELECTION_STORAGE_KEY, raw);
      expect(readStoredModelSelection()).toBeNull();
      const store = new AgentSessionStore();
      expect(store.getSnapshot().selectedProviderId).toBe('');
      expect(store.getSnapshot().hasManualModelOverride).toBe(false);
    }
  });

  it('clears the stored pick when the remembered model no longer resolves', () => {
    writeStoredModelSelection({ providerId: 'gone', modelId: 'model-x' });
    expect(readStoredModelSelection()).not.toBeNull();

    // AgentDrawer clears via the same writer when its validation effect proves
    // the provider is disabled / missing.
    writeStoredModelSelection(null);
    expect(readStoredModelSelection()).toBeNull();
    expect(window.localStorage.getItem(MODEL_SELECTION_STORAGE_KEY)).toBeNull();
  });

  it('does not record an empty pick', () => {
    const store = new AgentSessionStore();
    store.rememberModelSelection('', 'model');
    store.rememberModelSelection('provider', '   ');
    expect(readStoredModelSelection()).toBeNull();
    expect(store.getSnapshot().selectedProviderId).toBe('');
  });
});
