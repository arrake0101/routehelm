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
import { callBackend, detectRuntimeMode, subscribeEvent } from './shared';

type SpeedtestStandaloneModule = typeof import('../speedtest-standalone');

let speedtestStandaloneMod: SpeedtestStandaloneModule | null = null;
let speedtestStandalonePromise: Promise<SpeedtestStandaloneModule> | null = null;

function loadSpeedtestStandalone(): Promise<SpeedtestStandaloneModule> {
  if (speedtestStandaloneMod) return Promise.resolve(speedtestStandaloneMod);
  if (!speedtestStandalonePromise) {
    speedtestStandalonePromise = import('../speedtest-standalone').then((mod) => {
      speedtestStandaloneMod = mod;
      return mod;
    });
  }
  return speedtestStandalonePromise;
}

function subscribeStandaloneSpeedtest<T>(
  pick: (mod: SpeedtestStandaloneModule) => (cb: (payload: T) => void) => () => void,
  cb: (payload: T) => void,
): () => void {
  if (speedtestStandaloneMod) {
    return pick(speedtestStandaloneMod)(cb);
  }
  let cancelled = false;
  let unsub = () => {};
  void loadSpeedtestStandalone().then((mod) => {
    if (cancelled) return;
    unsub = pick(mod)(cb);
  });
  return () => {
    cancelled = true;
    unsub();
  };
}

export const SpeedtestApi = {
  async getQueueState(): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<SpeedtestQueueStateDTO>('SpeedtestService.GetQueueState', {}, []);
      return res ?? { running: false, active: null, queued: [] };
    }
    return (await loadSpeedtestStandalone()).getQueueStateStandalone();
  },

  async enqueueSpeedtests(req: EnqueueSpeedtestsRequest): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestQueueStateDTO>('SpeedtestService.EnqueueSpeedtests', req, [req]);
    }
    return (await loadSpeedtestStandalone()).enqueueSpeedtestsStandalone(req);
  },

  async runSpeedtest(req: RunSpeedtestRequest): Promise<SpeedtestRunDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestRunDTO>('SpeedtestService.RunSpeedtest', req, [req]);
    }
    return (await loadSpeedtestStandalone()).runSpeedtestStandalone(req);
  },

  async cancelSpeedtest(jobOrNodeId = ''): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestQueueStateDTO>(
        'SpeedtestService.CancelSpeedtest',
        { jobOrNodeId },
        [jobOrNodeId],
      );
    }
    return (await loadSpeedtestStandalone()).cancelSpeedtestStandalone(jobOrNodeId);
  },

  async listSpeedtestRuns(filter: SpeedtestRunFilter = {}): Promise<SpeedtestRunDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<SpeedtestRunDTO[]>('SpeedtestService.ListSpeedtestRuns', filter, [filter]);
      return res ?? [];
    }
    return (await loadSpeedtestStandalone()).listSpeedtestRunsStandalone(filter);
  },

  async getSpeedtestAnalytics(nodeId = '', hostId = ''): Promise<SpeedtestAnalyticsDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestAnalyticsDTO>(
        'SpeedtestService.GetSpeedtestAnalytics',
        { nodeId, hostId },
        [nodeId, hostId],
      );
    }
    return (await loadSpeedtestStandalone()).getSpeedtestAnalyticsStandalone(nodeId, hostId);
  },

  async listSchedules(): Promise<SpeedtestScheduleDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<SpeedtestScheduleDTO[]>('SpeedtestService.ListSpeedtestSchedules', {}, []);
      return res ?? [];
    }
    return (await loadSpeedtestStandalone()).listSpeedtestSchedulesStandalone();
  },

  async saveSchedule(inReq: SaveSpeedtestScheduleInput): Promise<SpeedtestScheduleDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestScheduleDTO>('SpeedtestService.SaveSpeedtestSchedule', inReq, [inReq]);
    }
    return (await loadSpeedtestStandalone()).saveSpeedtestScheduleStandalone(inReq);
  },

  async toggleSchedule(id: string, enabled: boolean): Promise<SpeedtestScheduleDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestScheduleDTO>(
        'SpeedtestService.ToggleSpeedtestSchedule',
        { id, enabled },
        [id, enabled],
      );
    }
    return (await loadSpeedtestStandalone()).toggleSpeedtestScheduleStandalone(id, enabled);
  },

  async deleteSchedule(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<{ ok: boolean }>('SpeedtestService.DeleteSpeedtestSchedule', { id }, [id]);
      return;
    }
    return (await loadSpeedtestStandalone()).deleteSpeedtestScheduleStandalone(id);
  },

  async triggerScheduleNow(id: string): Promise<SpeedtestQueueStateDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SpeedtestQueueStateDTO>('SpeedtestService.TriggerSpeedtestScheduleNow', { id }, [id]);
    }
    return (await loadSpeedtestStandalone()).enqueueSpeedtestsStandalone({
      nodeIds: ['pnode_self_1'],
      triggerSource: 'cron',
    });
  },

  async listRouteTargets(): Promise<RouteTargetDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<RouteTargetDTO[]>('SpeedtestService.ListRouteTargets', {}, []);
      return res ?? [];
    }
    return (await loadSpeedtestStandalone()).listRouteTargetsStandalone();
  },

  async runRouteTrace(inReq: RunRouteTraceInput): Promise<RouteTraceRunDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RouteTraceRunDTO>('SpeedtestService.RunRouteTrace', inReq, [inReq]);
    }
    return (await loadSpeedtestStandalone()).runRouteTraceStandalone(inReq);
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
    return (await loadSpeedtestStandalone()).listRouteTraceRunsStandalone(targetId, hostId, limit);
  },

  subscribeSpeedtestProgress(onProgress: (ev: SpeedtestV2Progress) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneSpeedtest((m) => m.subscribeStandaloneSpeedtestProgress, onProgress);
    }
    return subscribeEvent<SpeedtestV2Progress>('speedtest:progress', (data) => {
      if (data && typeof data === 'object') {
        onProgress(data);
      }
    });
  },

  subscribeSpeedtestQueue(onQueue: (st: SpeedtestQueueStateDTO) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneSpeedtest((m) => m.subscribeStandaloneSpeedtestQueue, onQueue);
    }
    return subscribeEvent<SpeedtestQueueStateDTO>('speedtest:queue', (data) => {
      if (data && typeof data === 'object') {
        onQueue(data);
      }
    });
  },

  subscribeRouteTraceProgress(onProgress: (ev: RouteTraceProgress) => void): () => void {
    if (detectRuntimeMode() === 'standalone') {
      return subscribeStandaloneSpeedtest((m) => m.subscribeStandaloneRouteTraceProgress, onProgress);
    }
    return subscribeEvent<RouteTraceProgress>('routetrace:progress', (data) => {
      if (data && typeof data === 'object') {
        onProgress(data);
      }
    });
  },
};
