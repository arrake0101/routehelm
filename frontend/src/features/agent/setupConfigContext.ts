import { createContext, useContext } from 'react';
import type { SetupInboxStatus } from '@/lib/bridge';
import type { ConfigDrawerOpenRequest } from './SetupInboxBar';

export interface SetupConfigActionsContextValue {
  openConfigDrawer: (req: ConfigDrawerOpenRequest) => void;
  openSettingsAi: () => void;
  openProbeHubSettings?: () => void;
  inbox?: SetupInboxStatus | null;
  onInboxUpdated?: (next: SetupInboxStatus) => void;
}

export const SetupConfigActionsContext = createContext<SetupConfigActionsContextValue | null>(null);

export function useSetupConfigActions(): SetupConfigActionsContextValue | null {
  return useContext(SetupConfigActionsContext);
}
