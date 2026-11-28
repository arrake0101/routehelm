import {
  ArrowUpIcon,
  BotIcon,
  DownloadIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  MoreVerticalIcon,
  RefreshCwIcon,
  SaveIcon,
  UploadIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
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
  const [cwd, setCwd] = useState('/etc/sing-box');
  const [pathInput, setPathInput] = useState('/etc/sing-box');
  const [entries, setEntries] = useState<RemoteFileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [statusMsg, setStatusMsg] = useState('');

  const [selectedFile, setSelectedFile] = useState<string>('');
  const [editorText, setEditorText] = useState<string>('');
  const [savedText, setSavedText] = useState<string>('');
  const [binaryNotice, setBinaryNotice] = useState(false);
  const [confirmBakOpen, setConfirmBakOpen] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const activeHostIdRef = useRef(host.id);
  activeHostIdRef.current = host.id;
  const loadSeqRef = useRef(0);
  const openSeqRef = useRef(0);

  const loadDir = useCallback(
    async (dirPath: string) => {
      const reqHostId = host.id;
      const seq = ++loadSeqRef.current;
      setLoading(true);
      setErrorMsg('');
      try {
        const list = await SftpApi.listDir(reqHostId, dirPath);
        if (seq !== loadSeqRef.current || activeHostIdRef.current !== reqHostId) {
          return;
        }
        setEntries(list);
        setCwd(dirPath);
        setPathInput(dirPath);
      } catch (err) {
        if (seq !== loadSeqRef.current || activeHostIdRef.current !== reqHostId) {
          return;
        }
        const msg = err instanceof Error ? err.message : String(err);
        setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
      } finally {
        if (seq === loadSeqRef.current && activeHostIdRef.current === reqHostId) {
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
    void loadDir('/etc/sing-box');
  }, [host.id, loadDir]);

  const openFile = async (remotePath: string) => {
    const reqHostId = host.id;
    const seq = ++openSeqRef.current;
    setErrorMsg('');
    setStatusMsg('');
    setBinaryNotice(false);
    try {
      const prev = await SftpApi.readTextPreview(reqHostId, remotePath);
      if (seq !== openSeqRef.current || activeHostIdRef.current !== reqHostId) {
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
      if (seq !== openSeqRef.current || activeHostIdRef.current !== reqHostId) {
        return;
      }
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleSaveConfirmed = async () => {
    if (!selectedFile) return;
    setErrorMsg('');
    setStatusMsg('');
    setConfirmBakOpen(false);
    try {
      const res = await SftpApi.saveTextFile(host.id, selectedFile, editorText, true);
      setSavedText(editorText);
      setStatusMsg(t('host.sftp.savedOk', { bak: res.backupPath || `${selectedFile}.bak` }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
    }
  };

  const handleUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    setErrorMsg('');
    setStatusMsg('');
    const target = cwd === '/' ? `/${file.name}` : `${cwd}/${file.name}`;
    try {
      await SftpApi.uploadFile(host.id, target, file);
      setStatusMsg(`Uploaded ${target}`);
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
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
      setErrorMsg(err instanceof Error ? err.message : String(err));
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

  const dirty = selectedFile !== '' && !binaryNotice && editorText !== savedText;
  const dirEntries = entries.filter((e) => e.isDir);

  return (
    <div className="flex flex-1 flex-col gap-2.5 p-3.5" data-testid="host-sftp-tab">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          <Button size="xs" variant="outline" aria-label={t('host.sftp.up')} onClick={handleUp}>
            <ArrowUpIcon className="h-3 w-3" />
            <span>{t('host.sftp.up')}</span>
          </Button>
          <Input
            aria-label="Remote directory path"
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
            aria-label={t('host.sftp.upload')}
            onClick={() => fileInputRef.current?.click()}
          >
            <UploadIcon className="h-3 w-3" />
            <span>{t('host.sftp.upload')}</span>
          </Button>
          <Button
            size="xs"
            variant="outline"
            aria-label={t('host.sftp.newFolder')}
            onClick={() => {
              const name = `new-dir-${Date.now().toString().slice(-4)}`;
              const dir = cwd === '/' ? `/${name}` : `${cwd}/${name}`;
              void SftpApi.mkdir(host.id, dir)
                .then(() => loadDir(cwd))
                .catch((err) => setErrorMsg(err instanceof Error ? err.message : String(err)));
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
          {errorMsg}
        </Alert>
      )}
      {statusMsg && (
        <Alert variant="success" data-testid="sftp-status-alert">
          {statusMsg}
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
                        else void openFile(item.path);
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
                    {item.mode}
                  </TableCell>
                  <TableCell>
                    {!item.isDir && (
                      <Menu>
                        <MenuTrigger
                          render={
                            <Button
                              size="icon"
                              variant="ghost"
                              className="h-6 w-6"
                              aria-label={`Actions for ${item.name}`}
                            >
                              <MoreVerticalIcon className="h-3.5 w-3.5" />
                            </Button>
                          }
                        />
                        <MenuPopup>
                          <MenuItem onClick={() => void openFile(item.path)}>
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
                            onClick={() => {
                              void SftpApi.remove(host.id, item.path)
                                .then(() => loadDir(cwd))
                                .catch((err) =>
                                  setErrorMsg(err instanceof Error ? err.message : String(err)),
                                );
                            }}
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
              disabled={!selectedFile || binaryNotice}
              aria-label={t('host.sftp.saveWithBak')}
              data-testid="sftp-save-btn"
              onClick={() => setConfirmBakOpen(true)}
            >
              <SaveIcon className="h-3 w-3" />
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

      <Dialog open={confirmBakOpen} onOpenChange={setConfirmBakOpen}>
        <DialogPopup closeLabel={t('host.add.cancel')} className="max-w-[460px]" data-testid="sftp-bak-dialog">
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
              aria-label={t('host.add.cancel')}
              data-testid="sftp-bak-cancel-btn"
              onClick={() => setConfirmBakOpen(false)}
            >
              {t('host.add.cancel')}
            </Button>
            <Button
              size="sm"
              variant="primary"
              aria-label={t('host.sftp.confirmSave')}
              data-testid="sftp-bak-confirm-btn"
              onClick={() => void handleSaveConfirmed()}
            >
              {t('host.sftp.confirmSave')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>
    </div>
  );
}
