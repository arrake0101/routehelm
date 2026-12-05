import { describe, expect, it } from 'vitest';
import { AgentApi, FlowApi, LogsApi, SettingsApi, ShellApi } from '@/lib/bridge';
import { getActiveAutoTags, getHostDisplayTags, getHostMergedTagTokens, parseHostAutoTags } from '@/lib/host-tags';
import {
  ensureLocaleLoaded,
  hasCjk,
  isLocaleLoaded,
  persistLocaleHint,
  readCachedLocaleHint,
  translate,
} from '@/lib/i18n';

describe('Wave 29 Flow v2 Bridge, Host Tags & DataDir Contracts', () => {
  it('parseHostAutoTags caches parsed JSON while returning isolated shallow clones', () => {
    const raw = JSON.stringify({
      dims: {
        net_env: { value: 'dual_stack', labelZh: '公网双栈', labelEn: 'Dual Stack', tone: 'primary' },
      },
      muted: ['speed'],
    });
    const first = parseHostAutoTags(raw);
    expect(first.dims.net_env?.value).toBe('dual_stack');
    expect(first.muted).toEqual(['speed']);
    first.muted.push('ip_type');
    delete first.dims.net_env;
    const second = parseHostAutoTags(raw);
    expect(second.dims.net_env?.value).toBe('dual_stack');
    expect(second.muted).toEqual(['speed']);

    expect(getActiveAutoTags(raw, 'en-US').map((t) => t.label)).toEqual(['Dual Stack']);
    expect(getHostMergedTagTokens('["Tokyo"]', raw)).toContain('dual_stack');
    expect(getHostDisplayTags('["Tokyo"]', raw, 'en-US').map((t) => t.label)).toEqual([
      'Dual Stack',
      'Tokyo',
    ]);
  });

  it('FlowApi standalone runtime supports templates, CRUD, file edit, trust diff, binding, schedule, and run', async () => {
    const templates = await FlowApi.listTemplates();
    expect(templates.map((t) => t.id)).toEqual([
      'vps-onboarding',
      'vps-5step-onboarding',
      'read-only-inspect',
      'blank',
    ]);

    const seededFlows = await FlowApi.listFlows();
    expect(seededFlows[0]?.slug).toBe('vps-onboarding');

    const preflight = await FlowApi.checkLocalPreflight();
    expect(preflight.available).toBe(true);

    const created = await FlowApi.createFlow({
      templateId: 'read-only-inspect',
      slug: 'w29-test-inspect',
      name: 'Wave 29 Inspect',
    });
    expect(created.detail.summary.slug).toBe('w29-test-inspect');
    expect(created.detail.spec.steps).toHaveLength(2);

    const updated = await FlowApi.writeFlowFile({
      slug: 'w29-test-inspect',
      relPath: 'scripts/01-inspect/run.sh',
      content: '#!/usr/bin/env sh\necho ok\n',
      recordUndo: true,
    });
    expect(updated.detail.summary.hasUndo).toBe(true);
    expect(await FlowApi.readFlowFile('w29-test-inspect', 'scripts/01-inspect/run.sh')).toContain('echo ok');

    const binding = await FlowApi.updateBinding({
      slug: 'w29-test-inspect',
      mode: 'static',
      hostIds: ['jp-tokyo-01'],
      canaryFirst: false,
    });
    expect(binding.hostIds).toEqual(['jp-tokyo-01']);

    const sched = await FlowApi.updateSchedule({
      id: '',
      slug: 'w29-test-inspect',
      name: 'Daily Inspect',
      cronExpr: '0 3 * * *',
      enabled: true,
    });
    expect(sched.id).toBeTruthy();

    const managedTrust = await FlowApi.setFlowTrustMode('w29-test-inspect', 'agent_managed');
    expect(managedTrust.trustMode).toBe('agent_managed');
    const digestTrust = await FlowApi.setFlowTrustMode('w29-test-inspect', 'digest');
    expect(digestTrust.trustMode).toBe('digest');

    const runRes = await FlowApi.runFlow({ slug: 'w29-test-inspect', onlyStepId: '01-inspect' });
    expect(runRes.result?.run.status).toBe('succeeded');
    expect(runRes.result?.reusedPrior).toBe(true);
    expect(runRes.result?.hosts['jp-tokyo-01']?.status).toBe('succeeded');

    // Canonical Go priorSteps record objects on multi-step onboarding run
    const onboardRes = await FlowApi.runFlow({
      slug: 'vps-onboarding',
      onlyStepId: '03-reconcile-singbox',
      hostIdsOverride: ['jp-tokyo-01'],
    });
    expect(onboardRes.result?.run.status).toBe('succeeded');
    const prior = onboardRes.result?.hosts['jp-tokyo-01']?.priorSteps ?? [];
    expect(prior).toHaveLength(2);
    expect(typeof prior[0]).toBe('object');
    expect((prior[0] as { stepId?: string; status?: string }).stepId).toBe('01-inspect');
    expect((prior[0] as { stepId?: string; status?: string }).status).toBe('succeeded');

    const hostRuns = await FlowApi.listHostRuns('jp-tokyo-01', 10);
    expect(hostRuns.some((r) => r.slug === 'w29-test-inspect')).toBe(true);

    await FlowApi.deleteSchedule(sched.id);
    await FlowApi.deleteFlow('w29-test-inspect');
  });

  it('ShellApi.getBootstrapState and SettingsApi DataDir + Managed sing-box contracts work cleanly', async () => {
    const boot = await ShellApi.getBootstrapState();
    expect(boot.dataDir).toBeTruthy();
    expect(boot.cacheDir).toBeTruthy();
    expect(typeof boot.needsConfirm).toBe('boolean');

    const info = await SettingsApi.getDataDirInfo();
    expect(info.flowsDir).toContain('flows');
    const sb = await SettingsApi.getManagedSingBoxStatus();
    expect(sb.expectedPath).toContain('sing-box');
  });

  it('LogsApi.subscribe enforces per-topic filtering and AgentApi standalone interrupt works cleanly', async () => {
    const filtered: string[] = [];
    const unsub = LogsApi.subscribe((ev) => filtered.push(ev), { events: ['logs:entry'] });
    LogsApi.publishLocal('system', 'info', 'test', 'hello');
    await FlowApi.updateBinding({
      slug: 'vps-5step-onboarding',
      mode: 'static',
      hostIds: ['jp-tokyo-01'],
      canaryFirst: false,
    });
    unsub();
    expect(filtered).toEqual(['logs:entry']);

    const events: Array<{ runId: string; eventType: string; stopReason?: string }> = [];
    const unsubAgent = LogsApi.subscribe(
      (ev, data) => {
        if (ev === 'agent:stream' && data && typeof data === 'object') {
          const d = data as { runId: string; eventType: string; stopReason?: string };
          events.push({ runId: d.runId, eventType: d.eventType, stopReason: d.stopReason });
        }
      },
      { events: ['agent:stream'] },
    );
    const sess = await AgentApi.createSession({ title: 'Wave 29 Interrupt Check' });
    const ack1 = await AgentApi.sendMessage({ sessionId: sess.id, prompt: 'First check' });
    expect((await AgentApi.getSession(sess.id)).activeRunId).toBe(ack1.runId);
    const ack2 = await AgentApi.sendMessage({
      sessionId: sess.id,
      prompt: 'Steer now',
      interrupt: true,
    });
    await new Promise((r) => setTimeout(r, 40));
    unsubAgent();
    expect(events.some((e) => e.runId === ack1.runId && e.eventType === 'aborted')).toBe(true);
    expect(events.some((e) => e.runId === ack2.runId && e.eventType === 'finish')).toBe(true);
  });

  it('ensureLocaleLoaded and Wave 29 flow/storage/agent.flow i18n keys resolve with 0 CJK in en-US', async () => {
    const pack = await ensureLocaleLoaded('en-US');
    expect(isLocaleLoaded('en-US')).toBe(true);
    expect(Object.keys(pack).length).toBeGreaterThan(1200);
    persistLocaleHint('en-US');
    expect(readCachedLocaleHint()).toBe('en-US');

    const keys = [
      'flow.sidebar.title',
      'flow.trust.trusted',
      'flow.hosts.firstHostAccept',
      'flow.inspector.runOnlyStep',
      'storage.firstLaunchTitle',
      'storage.singBoxDownloadBtn',
      'core.agent.trace.tool.flow_upsert',
      'core.agent.hitl.grantSessionHostPrimary',
      'agent.flow.hitlTitle',
    ];
    for (const k of keys) {
      const zh = translate('zh-CN', k, { count: 2, version: '1.11.4', files: 5, hosts: 2, creds: 1 });
      const en = translate('en-US', k, { count: 2, version: '1.11.4', files: 5, hosts: 2, creds: 1 });
      expect(zh, `missing zh-CN ${k}`).not.toBe(k);
      expect(en, `missing en-US ${k}`).not.toBe(k);
      expect(hasCjk(en), `CJK in en-US ${k}: ${en}`).toBe(false);
    }
  });
});
