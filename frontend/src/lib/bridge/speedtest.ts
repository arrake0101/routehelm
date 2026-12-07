import type {
  EnqueueSpeedtestsRequest,
  RouteTargetDTO,
  RouteTraceProgress,
  RouteTraceRunDTO,
  RunRouteTraceInput,
  RunSpeedtestRequest,
  SaveSpeedtestScheduleInput,
  SpeedtestAnalyticsDTO,
  SpeedtestQueueStateDTO,
  SpeedtestRunDTO,
  SpeedtestRunFilter,
  SpeedtestScheduleDTO,
  SpeedtestV2Progress,
} from '../speedtest-types';
import {
  cancelSpeedtestStandalone,
  deleteSpeedtestScheduleStandalone,
  enqueueSpeedtestsStandalone,
  getQueueStateStandalone,
  getSpeedtestAnalyticsStandalone,
  listRouteTargetsStandalone,
  listRouteTraceRunsStandalone,
  listSpeedtestRunsStandalone,
  listSpeedtestSchedulesStandalone,
  runRouteTraceStandalone,
  runSpeedtestStandalone,
  saveSpeedtestScheduleStandalone,
  subscribeStandaloneRouteTraceProgress,
  subscribeStandaloneSpeedtestProgress,
  subscribeStandaloneSpeedtestQueue,
  toggleSpeedtestScheduleStandalone,
} from '../speedtest-standalone';
import { callBackend, detectRuntimeMode, subscribeEvent } from './shared';

export const SpeedtestApi = {
  async getQueueState(): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<SpeedtestQueueStateDTO>('SpeedtestService.GetQueueState', {}, []);
      return res ?? { running: false, active: null, queued: [] };
    }
    return getQueueStateStandalone();
  },

  async enqueueSpeedtests(req: EnqueueSpeedtestsRequest): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestQueueStateDTO>('SpeedtestService.EnqueueSpeedtests', req, [req]);
    }
    return enqueueSpeedtestsStandalone(req);
  },

  async runSpeedtest(req: RunSpeedtestRequest): Promise<SpeedtestRunDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestRunDTO>('SpeedtestService.RunSpeedtest', req, [req]);
    }
    return runSpeedtestStandalone(req);
  },

  async cancelSpeedtest(jobOrNodeId = ''): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestQueueStateDTO>(
        'SpeedtestService.CancelSpeedtest',
        { jobOrNodeId },
        [jobOrNodeId],
      );
    }
    return cancelSpeedtestStandalone(jobOrNodeId);
  },

  async listSpeedtestRuns(filter: SpeedtestRunFilter = {}): Promise<SpeedtestRunDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<SpeedtestRunDTO[]>('SpeedtestService.ListSpeedtestRuns', filter, [filter]);
      return res ?? [];
    }
    return listSpeedtestRunsStandalone(filter);
  },

  async getSpeedtestAnalytics(nodeId = '', hostId = ''): Promise<SpeedtestAnalyticsDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestAnalyticsDTO>(
        'SpeedtestService.GetSpeedtestAnalytics',
        { nodeId, hostId },
        [nodeId, hostId],
      );
    }
    return getSpeedtestAnalyticsStandalone(nodeId, hostId);
  },

  async listSchedules(): Promise<SpeedtestScheduleDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<SpeedtestScheduleDTO[]>('SpeedtestService.ListSpeedtestSchedules', {}, []);
      return res ?? [];
    }
    return listSpeedtestSchedulesStandalone();
  },

  async saveSchedule(inReq: SaveSpeedtestScheduleInput): Promise<SpeedtestScheduleDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestScheduleDTO>('SpeedtestService.SaveSpeedtestSchedule', inReq, [inReq]);
    }
    return saveSpeedtestScheduleStandalone(inReq);
  },

  async toggleSchedule(id: string, enabled: boolean): Promise<SpeedtestScheduleDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestScheduleDTO>(
        'SpeedtestService.ToggleSpeedtestSchedule',
        { id, enabled },
        [id, enabled],
      );
    }
    return toggleSpeedtestScheduleStandalone(id, enabled);
  },

  async deleteSchedule(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<{ ok: boolean }>('SpeedtestService.DeleteSpeedtestSchedule', { id }, [id]);
      return;
    }
    return deleteSpeedtestScheduleStandalone(id);
  },

  async triggerScheduleNow(id: string): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestQueueStateDTO>('SpeedtestService.TriggerSpeedtestScheduleNow', { id }, [id]);
    }
    return enqueueSpeedtestsStandalone({ nodeIds: ['pnode_self_1'], triggerSource: 'cron' });
  },

  async listRouteTargets(): Promise<RouteTargetDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<RouteTargetDTO[]>('SpeedtestService.ListRouteTargets', {}, []);
      return res ?? [];
    }
    return listRouteTargetsStandalone();
  },

  async runRouteTrace(inReq: RunRouteTraceInput): Promise<RouteTraceRunDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RouteTraceRunDTO>('SpeedtestService.RunRouteTrace', inReq, [inReq]);
    }
    return runRouteTraceStandalone(inReq);
  },

  async listRouteTraceRuns(targetId = '', hostId = '', limit = 20): Promise<RouteTraceRunDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<RouteTraceRunDTO[]>(
        'SpeedtestService.ListRouteTraceRuns',
        { targetId, hostId, limit },
        [targetId, hostId, limit],
      );
      return res ?? [];
    }
    return listRouteTraceRunsStandalone(targetId, hostId, limit);
  },

  subscribeSpeedtestProgress(onProgress: (ev: SpeedtestV2Progress) => void): () => void {
    const unsubStandalone = subscribeStandaloneSpeedtestProgress(onProgress);
    const unsubBackend = subscribeEvent<SpeedtestV2Progress>('speedtest:progress', (data) => {
      if (data && typeof data === 'object') {
        onProgress(data);
      }
    });
    return () => {
      unsubStandalone();
      unsubBackend();
    };
  },

  subscribeSpeedtestQueue(onQueue: (st: SpeedtestQueueStateDTO) => void): () => void {
    const unsubStandalone = subscribeStandaloneSpeedtestQueue(onQueue);
    const unsubBackend = subscribeEvent<SpeedtestQueueStateDTO>('speedtest:queue', (data) => {
      if (data && typeof data === 'object') {
        onQueue(data);
      }
    });
    return () => {
      unsubStandalone();
      unsubBackend();
    };
  },

  subscribeRouteTraceProgress(onProgress: (ev: RouteTraceProgress) => void): () => void {
    const unsubStandalone = subscribeStandaloneRouteTraceProgress(onProgress);
    const unsubBackend = subscribeEvent<RouteTraceProgress>('routetrace:progress', (data) => {
      if (data && typeof data === 'object') {
        onProgress(data);
      }
    });
    return () => {
      unsubStandalone();
      unsubBackend();
    };
  },
};
