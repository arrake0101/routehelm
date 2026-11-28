import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRouteHelmChatTransport } from '@/lib/agent-transport';
import type { AgentHITLState, SendMessageAck } from '@/lib/agent-types';
import { AgentApi } from '@/lib/bridge';

describe('createRouteHelmChatTransport', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('delegates send, abort, approveHitl, rejectHitl, and retryHost to AgentApi with defaults', async () => {
    const ack: SendMessageAck = {
      sessionId: 'sess-1',
      runId: 'run-1',
      messageId: 'msg-1',
    };
    const hitlState: AgentHITLState = {
      approvalId: 'hitl-1',
      runId: 'run-1',
      sessionId: 'sess-1',
      kind: 'workflow_multihost',
      status: 'approved',
      summary: 'Multi-host restart',
      command: 'uname -a',
      editedCommand: 'uname -sr',
      mode: 'canary',
      failPolicy: 'stop_on_error',
    };

    const sendSpy = vi.spyOn(AgentApi, 'sendMessage').mockResolvedValue(ack);
    const stopSpy = vi.spyOn(AgentApi, 'stopRun').mockResolvedValue(undefined);
    const approveSpy = vi.spyOn(AgentApi, 'approveHitl').mockResolvedValue(hitlState);
    const rejectSpy = vi
      .spyOn(AgentApi, 'rejectHitl')
      .mockResolvedValue({ ...hitlState, status: 'rejected' });
    const retrySpy = vi.spyOn(AgentApi, 'retryMultiHost').mockResolvedValue(hitlState);

    const transport = createRouteHelmChatTransport();

    await expect(
      transport.send({ sessionId: 'sess-1', prompt: 'check host health' }),
    ).resolves.toEqual(ack);
    expect(sendSpy).toHaveBeenCalledWith({ sessionId: 'sess-1', prompt: 'check host health' });

    await expect(transport.abort('run-1')).resolves.toBeUndefined();
    expect(stopSpy).toHaveBeenCalledWith('run-1');

    await expect(transport.approveHitl('hitl-1')).resolves.toEqual(hitlState);
    expect(approveSpy).toHaveBeenCalledWith('hitl-1', '', '', '');

    await expect(
      transport.approveHitl('hitl-1', 'uname -sr', 'canary', 'stop_on_error'),
    ).resolves.toEqual(hitlState);
    expect(approveSpy).toHaveBeenLastCalledWith('hitl-1', 'uname -sr', 'canary', 'stop_on_error');

    await expect(transport.rejectHitl('hitl-1')).resolves.toMatchObject({ status: 'rejected' });
    expect(rejectSpy).toHaveBeenCalledWith('hitl-1', 'rejected by operator');

    await expect(transport.retryHost('hitl-1', 'jp-tokyo-01')).resolves.toEqual(hitlState);
    expect(retrySpy).toHaveBeenCalledWith('hitl-1', 'jp-tokyo-01');
  });
});
