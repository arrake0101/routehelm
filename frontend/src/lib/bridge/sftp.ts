import type {
  RemoteFileEntry,
  SaveFileResult,
  TextPreview,
} from './types';
import {
  callBackend,
  detectRuntimeMode,
  getHttpApiBase,
  getHttpAuthHeaders,
} from './shared';

const loadStandalone = () =>
  import('../standalone/sftp-standalone').then((m) => m.standaloneSftpApi);

export const SftpApi = {
  async listDir(hostId: string, remoteDir: string): Promise<RemoteFileEntry[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<RemoteFileEntry[] | null>(
          'SFTPService.ListDir',
          { hostId, remoteDir },
          [hostId, remoteDir],
        )) ?? []
      );
    }
    return (await loadStandalone()).listDir(hostId, remoteDir);
  },

  async readTextPreview(hostId: string, remotePath: string): Promise<TextPreview> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<TextPreview>(
        'SFTPService.ReadTextPreview',
        { hostId, remotePath },
        [hostId, remotePath],
      );
    }
    return (await loadStandalone()).readTextPreview(hostId, remotePath);
  },

  async saveTextFile(
    hostId: string,
    remotePath: string,
    content: string,
    createBackup: boolean,
  ): Promise<SaveFileResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SaveFileResult>(
        'SFTPService.SaveTextFile',
        { hostId, remotePath, content, createBackup },
        [hostId, remotePath, content, createBackup],
      );
    }
    return (await loadStandalone()).saveTextFile(hostId, remotePath, content, createBackup);
  },

  async uploadFile(hostId: string, remotePath: string, file: File): Promise<void> {
    if (detectRuntimeMode() === 'http') {
      const base = getHttpApiBase();
      const fd = new FormData();
      fd.append('file', file);
      const res = await fetch(
        `${base}/api/sftp/upload?hostId=${encodeURIComponent(hostId)}&path=${encodeURIComponent(remotePath)}`,
        { method: 'POST', headers: getHttpAuthHeaders(), body: fd },
      );
      if (!res.ok) {
        const err = (await res.json().catch(() => ({}))) as { error?: { message?: string } };
        throw new Error(err.error?.message || `Upload HTTP ${res.status}`);
      }
      return;
    }
    const buf = await file.arrayBuffer();
    const bytes = new Uint8Array(buf);
    if (detectRuntimeMode() === 'wails') {
      let bin = '';
      for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
      const b64 = btoa(bin);
      await callBackend('SFTPService.UploadBase64', { hostId, remotePath, base64Data: b64 }, [
        hostId,
        remotePath,
        b64,
      ]);
      return;
    }
    return (await loadStandalone()).uploadBytes(hostId, remotePath, file.name, bytes);
  },

  async downloadFileBytes(hostId: string, remotePath: string): Promise<Blob> {
    if (detectRuntimeMode() === 'http') {
      const base = getHttpApiBase();
      const res = await fetch(
        `${base}/api/sftp/download?hostId=${encodeURIComponent(hostId)}&path=${encodeURIComponent(remotePath)}`,
        { headers: getHttpAuthHeaders() },
      );
      if (!res.ok) throw new Error(`Download HTTP ${res.status}`);
      return res.blob();
    }
    if (detectRuntimeMode() === 'wails') {
      const b64 = await callBackend<string>('SFTPService.DownloadBase64', { hostId, remotePath }, [
        hostId,
        remotePath,
      ]);
      const bin = atob(b64);
      const arr = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
      return new Blob([arr]);
    }
    return (await loadStandalone()).downloadFileBytes(hostId, remotePath);
  },

  async mkdir(hostId: string, remoteDir: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Mkdir', { hostId, remoteDir }, [hostId, remoteDir]);
      return;
    }
    return (await loadStandalone()).mkdir(hostId, remoteDir);
  },

  async remove(hostId: string, remotePath: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Remove', { hostId, remotePath }, [hostId, remotePath]);
      return;
    }
    return (await loadStandalone()).remove(hostId, remotePath);
  },

  async rename(hostId: string, oldPath: string, newPath: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Rename', { hostId, oldPath, newPath }, [
        hostId,
        oldPath,
        newPath,
      ]);
      return;
    }
    return (await loadStandalone()).rename(hostId, oldPath, newPath);
  },

  async chmod(hostId: string, remotePath: string, modeOctal: string): Promise<RemoteFileEntry> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RemoteFileEntry>(
        'SFTPService.Chmod',
        { hostId, remotePath, modeOctal },
        [hostId, remotePath, modeOctal],
      );
    }
    return (await loadStandalone()).chmod(hostId, remotePath, modeOctal);
  },
};
