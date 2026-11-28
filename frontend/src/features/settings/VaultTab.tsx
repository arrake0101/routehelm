import { KeyRoundIcon, RefreshCwIcon, ShieldAlertIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui';
import { VaultApi, type CredentialMeta, type CredentialRefUsage } from '@/lib/bridge';
import { translate } from '@/lib/i18n';

export interface VaultTabProps {
  credentials: CredentialMeta[];
  locale: string;
  onRefresh: () => void;
}

export function VaultTab({
  credentials,
  locale,
  onRefresh,
}: VaultTabProps): React.ReactElement {
  const [scope, setScope] = useState('ssh');
  const [kind, setKind] = useState('ssh_password');
  const [label, setLabel] = useState('');
  const [secret, setSecret] = useState('');
  const [statusMsg, setStatusMsg] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [refsByHandle, setRefsByHandle] = useState<Record<string, CredentialRefUsage[]>>({});

  const t = (k: string) => translate(locale, k);

  const handleCreate = async () => {
    setErrorMsg('');
    setStatusMsg('');
    try {
      const created = await VaultApi.create({ scope, kind, label: label || kind, secret });
      setSecret('');
      setLabel('');
      setStatusMsg(`Stored ${created.ref} (${created.hint})`);
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleRotate = async (ref: string, credKind: string) => {
    setErrorMsg('');
    setStatusMsg('');
    try {
      const updated = await VaultApi.rotate(ref, {
        scope: 'ssh',
        label: '',
        kind: credKind,
        secret: `Rotated_${Date.now().toString(36)}_Secret!`,
      });
      setStatusMsg(`Rotated ${updated.ref} -> ${updated.hint}`);
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDelete = async (ref: string) => {
    setErrorMsg('');
    setStatusMsg('');
    try {
      await VaultApi.delete(ref);
      setStatusMsg(`Deleted ${ref}`);
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : t('core.vault.inUseError'));
    }
  };

  const handleCleanup = async () => {
    setErrorMsg('');
    try {
      const removed = await VaultApi.cleanupOrphans();
      setStatusMsg(`Cleaned ${removed.length} orphan credentials`);
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleLoadRefs = async (ref: string) => {
    setErrorMsg('');
    try {
      const list = await VaultApi.refs(ref);
      setRefsByHandle((prev) => ({ ...prev, [ref]: list }));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="vault-tab">
      {errorMsg && (
        <Alert variant="danger" data-testid="vault-error-alert">
          <div>
            <AlertTitle>{t('core.vault.policyGuard')}</AlertTitle>
            <AlertDescription>{errorMsg}</AlertDescription>
          </div>
        </Alert>
      )}
      {statusMsg && (
        <Alert variant="success" data-testid="vault-status-alert">
          <div>
            <AlertTitle>Vault</AlertTitle>
            <AlertDescription>{statusMsg}</AlertDescription>
          </div>
        </Alert>
      )}

      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <KeyRoundIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <CardTitle>{t('core.vault.create')}</CardTitle>
          </div>
          <div className="flex flex-wrap gap-1.5">
            <Button size="xs" variant="outline" aria-label={t('core.vault.cleanupOrphans')} onClick={() => void handleCleanup()}>
              {t('core.vault.cleanupOrphans')}
            </Button>
            <Button
              size="xs"
              variant="outline"
              aria-label={t('core.vault.importLegacy')}
              onClick={async () => {
                setErrorMsg('');
                try {
                  const rep = await VaultApi.importLegacy('data');
                  setStatusMsg(`Imported ${rep.hostsImported} hosts (locked=${rep.credentialsLocked}, sanitizedHints=${rep.sanitizedHints})`);
                  onRefresh();
                } catch (e) {
                  setErrorMsg(e instanceof Error ? e.message : String(e));
                }
              }}
            >
              {t('core.vault.importLegacy')}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-2.5">
          <div className="rh-grid-3">
            <Select value={scope} onValueChange={(v) => v && setScope(v)}>
              <SelectTrigger aria-label="Credential scope">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="ssh">ssh</SelectItem>
                <SelectItem value="providers">providers</SelectItem>
                <SelectItem value="scripts">scripts</SelectItem>
                <SelectItem value="generic">generic</SelectItem>
              </SelectPopup>
            </Select>

            <Select value={kind} onValueChange={(v) => v && setKind(v)}>
              <SelectTrigger aria-label="Credential kind">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="ssh_password">ssh_password</SelectItem>
                <SelectItem value="ssh_private_key">ssh_private_key</SelectItem>
                <SelectItem value="llm_api_key">llm_api_key</SelectItem>
                <SelectItem value="generic_secret">generic_secret</SelectItem>
              </SelectPopup>
            </Select>

            <Input
              aria-label="Credential label"
              placeholder={t('core.vault.labelPlaceholder')}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              data-testid="vault-label-input"
            />
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Input
              type="password"
              aria-label="Credential secret value"
              placeholder={t('core.vault.secretPlaceholder')}
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
              className="min-w-[220px] flex-1"
              data-testid="vault-secret-input"
            />
            <Button
              size="sm"
              variant="primary"
              disabled={!secret.trim()}
              aria-label={t('core.vault.create')}
              onClick={() => void handleCreate()}
              data-testid="vault-store-btn"
            >
              {t('core.vault.create')}
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.vault.title')}</CardTitle>
          <Badge variant="primary">
            {credentials.length} {t('core.vault.handlesUnit')}
          </Badge>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('core.vault.colHandle')}</TableHead>
                <TableHead>{t('core.vault.colLabel')}</TableHead>
                <TableHead>{t('core.vault.colKind')}</TableHead>
                <TableHead>{t('core.vault.colHint')}</TableHead>
                <TableHead>{t('core.vault.colRefs')}</TableHead>
                <TableHead>{t('core.vault.colActions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {credentials.map((c) => (
                <TableRow key={c.ref}>
                  <TableCell className="mono">{c.ref}</TableCell>
                  <TableCell>{c.label}</TableCell>
                  <TableCell className="mono">{c.kind}</TableCell>
                  <TableCell>{c.hint}</TableCell>
                  <TableCell>
                    <Popover>
                      <PopoverTrigger
                        render={
                          <Button
                            size="xs"
                            variant={c.refCount > 0 ? 'primary' : 'outline'}
                            aria-label={`Inspect references for ${c.ref}`}
                            onClick={() => void handleLoadRefs(c.ref)}
                          >
                            {c.refCount} {t('core.vault.refsCount')}
                          </Button>
                        }
                      />
                      <PopoverPopup>
                        <div className="flex flex-col gap-1.5">
                          <div className="font-semibold">{c.ref}</div>
                          {(refsByHandle[c.ref] ?? []).length === 0 ? (
                            <div className="text-[var(--rh-text-muted)]">{t('core.vault.noRefs')}</div>
                          ) : (
                            (refsByHandle[c.ref] ?? []).map((u, idx) => (
                              <div key={idx} className="mono text-[11px]">
                                {u.ownerType}:{u.ownerId} ({u.field})
                              </div>
                            ))
                          )}
                        </div>
                      </PopoverPopup>
                    </Popover>
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-1.5">
                      <Button
                        size="xs"
                        variant="outline"
                        aria-label={`Rotate ${c.ref}`}
                        onClick={() => void handleRotate(c.ref, c.kind)}
                      >
                        <RefreshCwIcon className="h-3 w-3" />
                        <span>{t('core.vault.rotate')}</span>
                      </Button>
                      <Button
                        size="xs"
                        variant="danger"
                        aria-label={`Delete ${c.ref}`}
                        onClick={() => void handleDelete(c.ref)}
                        data-testid={`vault-delete-${c.ref}`}
                      >
                        {c.refCount > 0 ? (
                          <ShieldAlertIcon className="h-3 w-3" />
                        ) : (
                          <Trash2Icon className="h-3 w-3" />
                        )}
                        <span>{t('core.vault.delete')}</span>
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  );
}
