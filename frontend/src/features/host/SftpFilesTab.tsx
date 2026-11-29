import {
  ArrowUpIcon,
  BotIcon,
  DownloadIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  Loader2,
  MoreVerticalIcon,
  RefreshCwIcon,
  SaveIcon,
  UploadIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Menu,
  MenuItem,
  MenuPopup,
  MenuTrigger,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Textarea,
  Tree,
  TreeItem,
} from '@/components/ui';
import { SftpApi, type HostRecord, type RemoteFileEntry } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface SftpFilesTabProps {
  host: HostRecord;
  locale: string;
  onHostMutated: () => void;
  onAttachToAgent: (payload: { hostIds: string[]; prompt: string }) => void;
}

export function SftpFilesTab({
  host,
  locale,
  onHostMutated,
  onAttachToAgent,
}: SftpFilesTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [cwd, setCwd] = useState('/');
  const [pathInput, setPathInput] = useState('/');
  const [entries, setEntries] = useState<RemoteFileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [creatingDir, setCreatingDir] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [statusMsg, setStatusMsg] = useState('');

  const [selectedFile, setSelectedFile] = useState<string>('');
  const [editorText, setEditorText] = useState<string>('');
  const [savedText, setSavedText] = useState<string>('');
  const [binaryNotice, setBinaryNotice] = useState(false);
  const [confirmBakOpen, setConfirmBakOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<RemoteFileEntry | null>(null);
  const [pendingSwitchFile, setPendingSwitchFile] = useState<string | null>(null);
  const [mkdirModalOpen, setMkdirModalOpen] = useState(false);
  const [newDirName, setNewDirName] = useState('');
  const [mkdirError, setMkdirError] = useState('');

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const activeHostIdRef = useRef(host.id);
  activeHostIdRef.current = host.id;
  const mountedRef = useRef(true);
  const loadSeqRef = useRef(0);
  const openSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadSeqRef.current += 1;
      openSeqRef.current += 1;
    };
  }, []);

  const loadDir = useCallback(
    async (dirPath: string) => {
      const reqHostId = host.id;
      const seq = ++loadSeqRef.current;
      setLoading(true);
      setErrorMsg('');
      try {
        const list = await SftpApi.listDir(reqHostId, dirPath);
        if (!mountedRef.current || seq !== loadSeqRef.current || activeHostIdRef.current !== reqHostId) {
          return;
        }
        setEntries(list);
        setCwd(dirPath);
        setPathInput(dirPath);
      } catch (err) {
        if (!mountedRef.current || seq !== loadSeqRef.current || activeHostIdRef.current !== reqHostId) {
          return;
        }
        const msg = err instanceof Error ? err.message : String(err);
        setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
      } finally {
        if (mountedRef.current && seq === loadSeqRef.current && activeHostIdRef.current === reqHostId) {
          setLoading(false);
        }
      }
    },
    [host.id],
  );

  useEffect(() => {
    openSeqRef.current += 1;
    setSelectedFile('');
    setEditorText('');
    setSavedText('');
    setBinaryNotice(false);
    setPendingSwitchFile(null);
    setDeleteTarget(null);
    void loadDir('/');
  }, [host.id, loadDir]);

  const openFileNow = async (remotePath: string) => {
    const reqHostId = host.id;
    const seq = ++openSeqRef.current;
    setErrorMsg('');
    setStatusMsg('');
    setBinaryNotice(false);
    try {
      const prev = await SftpApi.readTextPreview(reqHostId, remotePath);
      if (!mountedRef.current || seq !== openSeqRef.current || activeHostIdRef.current !== reqHostId) {
        return;
      }
      setSelectedFile(remotePath);
      if (prev.isBinary || prev.tooLarge) {
        setBinaryNotice(true);
        setEditorText('');
        setSavedText('');
      } else {
        setEditorText(prev.content);
        setSavedText(prev.content);
      }
    } catch (err) {
      if (!mountedRef.current || seq !== openSeqRef.current || activeHostIdRef.current !== reqHostId) {
        return;
      }
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const dirty = selectedFile !== '' && !binaryNotice && editorText !== savedText;

  const requestOpenFile = (remotePath: string) => {
    if (dirty && remotePath !== selectedFile) {
      setPendingSwitchFile(remotePath);
      return;
    }
    void openFileNow(remotePath);
  };

  const handleSaveConfirmed = async () => {
    if (!selectedFile || saving) return;
    setErrorMsg('');
    setStatusMsg('');
    setSaving(true);
    setConfirmBakOpen(false);
    try {
      const res = await SftpApi.saveTextFile(host.id, selectedFile, editorText, true);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setSavedText(editorText);
      setStatusMsg(t('host.sftp.savedOk', { bak: res.backupPath || `${selectedFile}.bak` }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      const msg = err instanceof Error ? err.message : String(err);
      setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
    } finally {
      if (mountedRef.current) setSaving(false);
    }
  };

  const handleUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file || uploading) return;
    setErrorMsg('');
    setStatusMsg('');
    setUploading(true);
    const target = cwd === '/' ? `/${file.name}` : `${cwd}/${file.name}`;
    try {
      await SftpApi.uploadFile(host.id, target, file);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setStatusMsg(t('host.sftp.uploadedOk', { path: target }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      const msg = err instanceof Error ? err.message : String(err);
      setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
    } finally {
      if (mountedRef.current) setUploading(false);
    }
  };

  const handleCreateFolderSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (creatingDir) return;
    const clean = newDirName.trim();
    if (!clean || clean.includes('/') || clean.includes('\\') || clean === '.' || clean === '..') {
      setMkdirError(t('host.sftp.mkdirInvalidName'));
      return;
    }
    setMkdirError('');
    setErrorMsg('');
    setCreatingDir(true);
    const dir = cwd === '/' ? `/${clean}` : `${cwd}/${clean}`;
    try {
      await SftpApi.mkdir(host.id, dir);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setMkdirModalOpen(false);
      setNewDirName('');
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current) return;
      setMkdirError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current) setCreatingDir(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    const targetPath = deleteTarget.path;
    setErrorMsg('');
    setStatusMsg('');
    setDeleting(true);
    try {
      await SftpApi.remove(host.id, targetPath);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      if (selectedFile === targetPath) {
        setSelectedFile('');
        setEditorText('');
        setSavedText('');
        setBinaryNotice(false);
      }
      setDeleteTarget(null);
      setStatusMsg(t('host.sftp.deletedOk', { path: targetPath }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current) return;
      setErrorMsg(err instanceof Error ? err.message : String(err));
      setDeleteTarget(null);
    } finally {
      if (mountedRef.current) setDeleting(false);
    }
  };

  const handleDownload = async (remotePath: string) => {
    setErrorMsg('');
    try {
      const blob = await SftpApi.downloadFileBytes(host.id, remotePath);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = remotePath.split('/').pop() || 'download';
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      if (mountedRef.current) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    }
  };

  const handleUp = () => {
    if (cwd === '/') return;
    const parts = cwd.split('/').filter(Boolean);
    parts.pop();
    void loadDir(parts.length === 0 ? '/' : `/${parts.join('/')}`);
  };

  const handleAttach = () => {
    const targetPath = selectedFile || cwd;
    const snippet = editorText && !binaryNotice ? `\n\n${editorText.slice(0, 1200)}` : '';
    onAttachToAgent({
      hostIds: [host.id],
      prompt: `@${host.name}:${targetPath}${snippet}`,
    });
  };

  const dirEntries = entries.filter((e) => e.isDir);
  const isActionBusy = loading || saving || uploading || deleting || creatingDir;

  return (
    <div className="flex flex-1 flex-col gap-2.5 p-3.5" data-testid="host-sftp-tab">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          <Button size="xs" variant="outline" disabled={loading || cwd === '/'} aria-label={t('host.sftp.up')} onClick={handleUp}>
            <ArrowUpIcon className="h-3 w-3" />
            <span>{t('host.sftp.up')}</span>
          </Button>
          <Input
            aria-label={t('host.sftp.pathAria')}
            value={pathInput}
            onChange={(e) => setPathInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void loadDir(pathInput);
            }}
            className="mono h-7 min-w-[160px] flex-1 text-[12px]"
            data-testid="sftp-path-input"
          />
          <Button
            size="xs"
            variant="outline"
            disabled={loading}
            aria-label={t('host.sftp.refresh')}
            onClick={() => void loadDir(pathInput)}
          >
            <RefreshCwIcon className={`h-3 w-3 ${loading ? 'animate-spin' : ''}`} />
          </Button>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <input
            ref={fileInputRef}
            type="file"
            className="hidden"
            aria-label={t('host.sftp.upload')}
            data-testid="sftp-upload-input"
            onChange={(e) => void handleUpload(e)}
          />
          <Button
            size="xs"
            variant="outline"
            disabled={uploading}
            aria-label={t('host.sftp.upload')}
            onClick={() => fileInputRef.current?.click()}
          >
            {uploading ? <Loader2 className="h-3 w-3 animate-spin" /> : <UploadIcon className="h-3 w-3" />}
            <span>{t('host.sftp.upload')}</span>
          </Button>
          <Button
            size="xs"
            variant="outline"
            disabled={creatingDir}
            aria-label={t('host.sftp.newFolder')}
            data-testid="sftp-mkdir-btn"
            onClick={() => {
              setNewDirName('');
              setMkdirError('');
              setMkdirModalOpen(true);
            }}
          >
            <FolderPlusIcon className="h-3 w-3" />
            <span>{t('host.sftp.newFolder')}</span>
          </Button>
          <Button
            size="xs"
            variant="agent"
            aria-label={t('host.sftp.attachAgent')}
            data-testid="sftp-attach-agent-btn"
            onClick={handleAttach}
          >
            <BotIcon className="h-3 w-3" />
            <span>{t('host.sftp.attachAgent')}</span>
          </Button>
        </div>
      </div>

      {errorMsg && (
        <Alert variant="danger" data-testid="sftp-error-alert">
          <span className="min-w-0 flex-1">{errorMsg}</span>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setErrorMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}
      {statusMsg && (
        <Alert variant="success" data-testid="sftp-status-alert">
          <span className="min-w-0 flex-1">{statusMsg}</span>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setStatusMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}

      <div className="rh-sftp-split">
        <div className="flex flex-col rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2">
          <div className="mb-1.5 px-1 text-[11px] font-semibold text-[var(--rh-text-muted)]">
            {t('host.sftp.dirTree')}
          </div>
          <Tree aria-label={t('host.sftp.dirTree')}>
            <TreeItem
              selected={cwd === '/'}
              data-testid="sftp-bookmark-root"
              onClick={() => void loadDir('/')}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  void loadDir('/');
                }
              }}
            >
              <FolderIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span className="mono">/</span>
            </TreeItem>
            <TreeItem
              selected={cwd === '/etc/sing-box'}
              data-testid="sftp-bookmark-singbox"
              onClick={() => void loadDir('/etc/sing-box')}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  void loadDir('/etc/sing-box');
                }
              }}
            >
              <FolderIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span className="mono truncate">/etc/sing-box</span>
            </TreeItem>
            {dirEntries.map((d) => (
              <TreeItem
                key={d.path}
                selected={cwd === d.path}
                onClick={() => void loadDir(d.path)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    void loadDir(d.path);
                  }
                }}
              >
                <FolderIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span className="mono truncate">{stripCjkInMono(d.name)}</span>
              </TreeItem>
            ))}
          </Tree>
        </div>

        <div className="flex min-w-0 flex-col rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]">
          {!loading && entries.length === 0 ? (
            <div
              className="flex flex-1 flex-col items-center justify-center gap-1.5 px-4 py-10 text-center text-[12px] text-[var(--rh-text-muted)]"
              data-testid="sftp-empty-dir"
            >
              <FolderIcon className="h-5 w-5 opacity-60" />
              <span>{t('host.sftp.emptyDir')}</span>
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('host.sftp.colName')}</TableHead>
                  <TableHead>{t('host.sftp.colSize')}</TableHead>
                  <TableHead>{t('host.sftp.colPerms')}</TableHead>
                  <TableHead>{t('host.sftp.colActions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map((item) => (
                  <TableRow
                    key={item.path}
                    className={selectedFile === item.path ? 'bg-[var(--rh-primary-soft)]' : undefined}
                  >
                    <TableCell>
                      <button
                        type="button"
                        aria-label={item.name}
                        onClick={() => {
                          if (item.isDir) void loadDir(item.path);
                          else requestOpenFile(item.path);
                        }}
                        className="mono flex cursor-pointer items-center gap-1.5 border-0 bg-transparent p-0 text-left text-[12px] text-[var(--rh-text-primary)] hover:underline"
                      >
                        {item.isDir ? (
                          <FolderIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                        ) : (
                          <FileTextIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                        )}
                        <span className="truncate">{stripCjkInMono(item.name)}</span>
                      </button>
                    </TableCell>
                    <TableCell className="mono text-[11.5px] text-[var(--rh-text-muted)]">
                      {item.isDir ? '--' : `${item.size} B`}
                    </TableCell>
                    <TableCell className="mono text-[11.5px] text-[var(--rh-text-muted)]">
                      {stripCjkInMono(item.mode)}
                    </TableCell>
                    <TableCell>
                      {!item.isDir && (
                        <Menu>
                          <MenuTrigger
                            render={
                              <Button
                                size="icon"
                                variant="ghost"
                                disabled={isActionBusy}
                                className="h-6 w-6"
                                aria-label={t('host.sftp.fileActionsAria', { name: item.name })}
                              >
                                <MoreVerticalIcon className="h-3.5 w-3.5" />
                              </Button>
                            }
                          />
                          <MenuPopup>
                            <MenuItem onClick={() => requestOpenFile(item.path)}>
                              <span>{t('host.sftp.edit')}</span>
                            </MenuItem>
                            <MenuItem onClick={() => void handleDownload(item.path)}>
                              <DownloadIcon className="h-3.5 w-3.5" />
                              <span>{t('host.sftp.download')}</span>
                            </MenuItem>
                            <MenuItem
                              onClick={() =>
                                onAttachToAgent({
                                  hostIds: [host.id],
                                  prompt: `@${host.name}:${item.path}`,
                                })
                              }
                            >
                              <BotIcon className="h-3.5 w-3.5" />
                              <span>{t('host.sftp.attachAgent')}</span>
                            </MenuItem>
                            <MenuItem
                              variant="danger"
                              onClick={() => setDeleteTarget(item)}
                            >
                              <span>{t('host.sftp.delete')}</span>
                            </MenuItem>
                          </MenuPopup>
                        </Menu>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </div>

        <div className="flex min-w-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-2">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {t('host.sftp.editorTitle')}
              </span>
              {selectedFile && (
                <span className="mono truncate text-[11px] text-[var(--rh-text-muted)]">
                  {stripCjkInMono(selectedFile)}
                </span>
              )}
              {dirty && (
                <Badge variant="warning" data-testid="sftp-dirty-badge">
                  {t('host.sftp.unsaved')}
                </Badge>
              )}
            </div>
            <Button
              size="xs"
              variant="primary"
              disabled={!selectedFile || binaryNotice || saving}
              aria-label={t('host.sftp.saveWithBak')}
              data-testid="sftp-save-btn"
              onClick={() => setConfirmBakOpen(true)}
            >
              {saving ? <Loader2 className="h-3 w-3 animate-spin" /> : <SaveIcon className="h-3 w-3" />}
              <span>{t('host.sftp.saveWithBak')}</span>
            </Button>
          </div>

          {!selectedFile ? (
            <div className="py-10 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('host.sftp.selectPrompt')}
            </div>
          ) : binaryNotice ? (
            <Alert variant="warning" data-testid="sftp-binary-notice">
              {t('host.sftp.binaryNotice')}
            </Alert>
          ) : (
            <Textarea
              rows={14}
              aria-label={selectedFile}
              value={editorText}
              onChange={(e) => setEditorText(e.target.value)}
              className="mono flex-1 text-[12px]"
              data-testid="sftp-editor-textarea"
            />
          )}
        </div>
      </div>

      {/* Save with .bak Dialog */}
      <Dialog open={confirmBakOpen} onOpenChange={(o) => !saving && setConfirmBakOpen(o)}>
        <DialogPopup
          showCloseButton={!saving}
          closeLabel={t('host.add.cancel')}
          className="max-w-[460px]"
          data-testid="sftp-bak-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('host.sftp.confirmBakTitle')}</DialogTitle>
            <DialogDescription>{t('host.sftp.confirmBakDesc')}</DialogDescription>
          </DialogHeader>
          <div className="p-4">
            <div className="rh-term">
              <pre>
                {stripCjkInMono(selectedFile)} -&gt; {stripCjkInMono(selectedFile)}.bak
              </pre>
            </div>
          </div>
          <DialogFooter>
            <Button
              size="sm"
              variant="outline"
              disabled={saving}
              aria-label={t('host.add.cancel')}
              data-testid="sftp-bak-cancel-btn"
              onClick={() => setConfirmBakOpen(false)}
            >
              {t('host.add.cancel')}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={saving}
              aria-label={t('host.sftp.confirmSave')}
              data-testid="sftp-bak-confirm-btn"
              onClick={() => void handleSaveConfirmed()}
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t('host.sftp.confirmSave')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>

      {/* New Folder Dialog */}
      <Dialog
        open={mkdirModalOpen}
        onOpenChange={(o) => {
          if (!creatingDir) {
            setMkdirModalOpen(o);
            if (!o) {
              setNewDirName('');
              setMkdirError('');
            }
          }
        }}
      >
        <DialogPopup
          showCloseButton={!creatingDir}
          closeLabel={t('host.add.cancel')}
          className="max-w-[420px]"
          data-testid="sftp-mkdir-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('host.sftp.mkdirTitle')}</DialogTitle>
            <DialogDescription>
              {t('host.sftp.mkdirDesc', { dir: cwd })}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleCreateFolderSubmit(e)}>
            <div className="flex flex-col gap-2.5 p-4">
              {mkdirError && (
                <Alert variant="danger" data-testid="sftp-mkdir-error">
                  {mkdirError}
                </Alert>
              )}
              <Input
                autoFocus
                aria-label={t('host.sftp.mkdirInputLabel')}
                placeholder="new-folder"
                value={newDirName}
                onChange={(e) => setNewDirName(e.target.value)}
                className="mono"
                data-testid="sftp-mkdir-input"
              />
            </div>
            <DialogFooter>
              <Button
                size="sm"
                variant="outline"
                disabled={creatingDir}
                onClick={() => setMkdirModalOpen(false)}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                size="sm"
                type="submit"
                variant="primary"
                disabled={creatingDir || !newDirName.trim()}
                data-testid="sftp-mkdir-confirm-btn"
              >
                {creatingDir && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('host.sftp.newFolder')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Delete Remote File Confirmation */}
      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) setDeleteTarget(null);
        }}
        title={t('host.sftp.deleteConfirmTitle')}
        description={t('host.sftp.deleteConfirmDesc')}
        detail={
          deleteTarget ? (
            <div className="mono rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
              {stripCjkInMono(deleteTarget.path)}
            </div>
          ) : null
        }
        confirmLabel={t('host.sftp.delete')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        busy={deleting}
        onConfirm={handleConfirmDelete}
        testId="sftp-delete-confirm"
      />

      {/* Discard Unsaved Changes Confirmation */}
      <ConfirmDialog
        open={Boolean(pendingSwitchFile)}
        onOpenChange={(open) => {
          if (!open) setPendingSwitchFile(null);
        }}
        title={t('host.sftp.discardTitle')}
        description={t('host.sftp.discardDesc')}
        confirmLabel={t('host.sftp.discardConfirm')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        onConfirm={() => {
          const next = pendingSwitchFile;
          setPendingSwitchFile(null);
          if (next) void openFileNow(next);
        }}
        testId="sftp-discard-confirm"
      />
    </div>
  );
}
