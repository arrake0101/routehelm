import type {
  RemoteFileEntry,
  SaveFileResult,
  SftpProgressEvent,
  TextPreview,
} from './types';
import {
  callBackend,
  defaultSftpFs,
  detectRuntimeMode,
  emitStandalone,
  getHttpApiBase,
  getHttpAuthHeaders,
  standalone,
} from './shared';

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
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const prefix = remoteDir === '/' ? '/' : `${remoteDir.replace(/\/$/, '')}/`;
    const entries: RemoteFileEntry[] = [];
    for (const [p, meta] of fsMap.entries()) {
      if (p === remoteDir) continue;
      if (p.startsWith(prefix)) {
        const rest = p.slice(prefix.length);
        if (!rest.includes('/')) {
          entries.push({
            name: rest,
            path: p,
            isDir: meta.isDir,
            size: meta.isDir ? 0 : meta.binary ? 128 : meta.content.length,
            mode: meta.mode,
            modTime: '2026-11-27T21:00:00Z',
          });
        }
      }
    }
    return entries.sort((a, b) => (a.isDir === b.isDir ? a.name.localeCompare(b.name) : a.isDir ? -1 : 1));
  },

  async readTextPreview(hostId: string, remotePath: string): Promise<TextPreview> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<TextPreview>(
        'SFTPService.ReadTextPreview',
        { hostId, remotePath },
        [hostId, remotePath],
      );
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const item = fsMap.get(remotePath);
    if (!item) throw new Error(`File not found: ${remotePath}`);
    if (item.binary) {
      return { path: remotePath, size: 128, content: '', isBinary: true, tooLarge: false };
    }
    return { path: remotePath, size: item.content.length, content: item.content, isBinary: false, tooLarge: false };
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
    if (remotePath.startsWith('/readonly')) {
      throw new Error('permission denied');
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const existing = fsMap.get(remotePath);
    let backupPath = '';
    if (createBackup && existing && !existing.isDir) {
      backupPath = `${remotePath}.bak`;
      fsMap.set(backupPath, { ...existing });
    }
    fsMap.set(remotePath, { content, isDir: false, mode: existing?.mode ?? '0644' });
    const host = standalone.hosts.find((h) => h.id === hostId);
    if (host) {
      host.zeroWrite = false;
      host.mutatingOps += 1;
    }
    return { path: remotePath, backupPath, bytes: content.length };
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
    let bin = '';
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    const b64 = btoa(bin);
    if (detectRuntimeMode() === 'wails') {
      await callBackend('SFTPService.UploadBase64', { hostId, remotePath, base64Data: b64 }, [
        hostId,
        remotePath,
        b64,
      ]);
      return;
    }
    if (remotePath.startsWith('/readonly')) throw new Error('permission denied');
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const transferId = `sftp-up-${Date.now().toString(36)}`;
    const fileName = remotePath.split('/').filter(Boolean).pop() || file.name || 'file';
    emitStandalone('sftp:progress', {
      transferId,
      hostId,
      direction: 'upload',
      remotePath,
      fileName,
      bytesSent: Math.floor(bytes.length / 2),
      totalBytes: bytes.length,
      percent: 50,
      done: false,
    } satisfies SftpProgressEvent);
    fsMap.set(remotePath, { content: new TextDecoder().decode(bytes), isDir: false, mode: '0644' });
    emitStandalone('sftp:progress', {
      transferId,
      hostId,
      direction: 'upload',
      remotePath,
      fileName,
      bytesSent: bytes.length,
      totalBytes: bytes.length,
      percent: 100,
      done: true,
    } satisfies SftpProgressEvent);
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
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const item = fsMap.get(remotePath);
    if (!item) throw new Error(`File not found: ${remotePath}`);
    const blob = new Blob([item.content], { type: 'application/octet-stream' });
    const fileName = remotePath.split('/').filter(Boolean).pop() || 'file';
    emitStandalone('sftp:progress', {
      transferId: `sftp-dl-${Date.now().toString(36)}`,
      hostId,
      direction: 'download',
      remotePath,
      fileName,
      bytesSent: blob.size,
      totalBytes: blob.size,
      percent: 100,
      done: true,
    } satisfies SftpProgressEvent);
    return blob;
  },

  async mkdir(hostId: string, remoteDir: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Mkdir', { hostId, remoteDir }, [hostId, remoteDir]);
      return;
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    fsMap.set(remoteDir, { content: '', isDir: true, mode: '0755' });
  },

  async remove(hostId: string, remotePath: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SFTPService.Remove', { hostId, remotePath }, [hostId, remotePath]);
      return;
    }
    if (remotePath.startsWith('/readonly')) throw new Error('permission denied');
    standalone.sftpFiles.get(hostId)?.delete(remotePath);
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
    if (oldPath.startsWith('/readonly') || newPath.startsWith('/readonly')) {
      throw new Error('permission denied');
    }
    const fsMap = standalone.sftpFiles.get(hostId);
    const cur = fsMap?.get(oldPath);
    if (fsMap && cur) {
      fsMap.delete(oldPath);
      fsMap.set(newPath, cur);
    }
  },

  async chmod(hostId: string, remotePath: string, modeOctal: string): Promise<RemoteFileEntry> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<RemoteFileEntry>(
        'SFTPService.Chmod',
        { hostId, remotePath, modeOctal },
        [hostId, remotePath, modeOctal],
      );
    }
    const cleanMode = modeOctal.trim();
    if (!/^0?[0-7]{3}$/.test(cleanMode)) {
      throw new Error('modeOctal must match ^0?[0-7]{3}$ (SUID/SGID forbidden)');
    }
    const cleanPath = remotePath.trim();
    if (!cleanPath || cleanPath === '/' || cleanPath.includes('..')) {
      throw new Error('invalid remotePath for chmod');
    }
    if (cleanPath.startsWith('/readonly')) {
      throw new Error('permission denied');
    }
    const fsMap = standalone.sftpFiles.get(hostId) ?? defaultSftpFs();
    const cur = fsMap.get(cleanPath);
    if (!cur) throw new Error(`File not found: ${cleanPath}`);
    const normalizedMode = cleanMode.length === 3 ? `0${cleanMode}` : cleanMode;
    cur.mode = normalizedMode;
    fsMap.set(cleanPath, cur);
    return {
      name: cleanPath.split('/').filter(Boolean).pop() || cleanPath,
      path: cleanPath,
      isDir: cur.isDir,
      size: cur.content.length,
      mode: normalizedMode,
      modTime: new Date().toISOString(),
    };
  },
};
