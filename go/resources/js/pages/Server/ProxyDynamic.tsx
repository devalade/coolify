import { router } from '@inertiajs/react';
import { FileText, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14ServerShell from '@/components/server/U14ServerShell';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface DynamicFile {
    name: string;
    displayName: string;
    content: string | null;
    managed: boolean;
}

interface DynamicProps {
    shell: Shell;
    server: ServerSummary;
    canManage: boolean;
    isFunctional: boolean;
}

const textareaClass =
    'border-input dark:bg-input/30 flex min-h-64 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]';

export default function ServerProxyDynamic({ shell, server, canManage, isFunctional }: DynamicProps) {
    const [files, setFiles] = useState<DynamicFile[]>([]);
    const [warning, setWarning] = useState('');
    const [error, setError] = useState('');
    const [loading, setLoading] = useState(false);
    const [editing, setEditing] = useState<{ file: DynamicFile | null } | null>(null);
    const [fileName, setFileName] = useState('');
    const [value, setValue] = useState('');
    const [saving, setSaving] = useState(false);
    const [deleteTarget, setDeleteTarget] = useState<DynamicFile | null>(null);

    const load = () => {
        if (!isFunctional) {
            return;
        }
        setLoading(true);
        setError('');
        void fetch(`/server/${server.uuid}/proxy/dynamic/data`, { headers: { Accept: 'application/json' } })
            .then(async (response) => {
                const body = (await response.json()) as {
                    files?: DynamicFile[];
                    warning?: string;
                    message?: string;
                };
                if (!response.ok) {
                    throw new Error(body.message ?? 'The dynamic configurations could not be loaded.');
                }
                setFiles(body.files ?? []);
                setWarning(body.warning ?? '');
            })
            .catch((reason: unknown) => {
                setError(reason instanceof Error ? reason.message : 'The dynamic configurations could not be loaded.');
            })
            .finally(() => setLoading(false));
    };

    useEffect(load, [server.uuid, isFunctional]);

    const openCreate = () => {
        setFileName('');
        setValue('');
        setEditing({ file: null });
    };

    const openEdit = (file: DynamicFile) => {
        setFileName(file.displayName);
        setValue(file.content ?? '');
        setEditing({ file });
    };

    const save = () => {
        if (!editing) {
            return;
        }
        setSaving(true);
        router.post(
            `/server/${server.uuid}/proxy/dynamic`,
            { file_name: fileName, value, new_file: editing.file ? '0' : '1' },
            {
                preserveScroll: true,
                onSuccess: () => {
                    setEditing(null);
                    toast.success('Dynamic configuration saved.');
                    load();
                },
                onError: () => toast.error('The dynamic configuration was not saved.'),
                onFinish: () => setSaving(false),
            },
        );
    };

    const remove = () => {
        if (!deleteTarget) {
            return;
        }
        router.post(
            `/server/${server.uuid}/proxy/dynamic/delete`,
            { file_name: deleteTarget.name },
            {
                preserveScroll: true,
                onSuccess: () => {
                    setDeleteTarget(null);
                    toast.success('File deleted.');
                    load();
                },
                onError: () => toast.error('The file was not deleted.'),
            },
        );
    };

    return (
        <U14ServerShell
            shell={shell}
            server={server}
            active="proxy"
            activeSub="dynamic-confs"
            actions={
                isFunctional ? (
                    <div className="flex flex-wrap items-center gap-2">
                        <Button type="button" variant="outline" size="sm" onClick={load} disabled={loading}>
                            <RefreshCw aria-hidden="true" className="size-3.5" />
                            Reload
                        </Button>
                        {canManage ? (
                            <Button type="button" size="sm" onClick={openCreate}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                Add
                            </Button>
                        ) : null}
                    </div>
                ) : null
            }
        >
            {!isFunctional ? (
                <SettingsSection
                    title="Dynamic configurations"
                    description="Manage additional runtime proxy configuration."
                >
                    <EmptyState
                        title="Server validation required"
                        description="Validate this server before loading proxy configuration."
                    />
                </SettingsSection>
            ) : loading && files.length === 0 ? (
                <SettingsSection title="Dynamic configurations">
                    <p className="text-muted-foreground text-[12px]">Loading dynamic configurations…</p>
                </SettingsSection>
            ) : error ? (
                <SettingsSection title="Dynamic configurations">
                    <p className="text-destructive text-[12px]">{error}</p>
                </SettingsSection>
            ) : files.length === 0 ? (
                <SettingsSection title="Dynamic configurations">
                    <EmptyState
                        title="No dynamic configurations"
                        description="Add a configuration file to extend the proxy at runtime."
                    />
                </SettingsSection>
            ) : (
                <>
                    {warning ? (
                        <div
                            role="note"
                            className="border-warning/30 bg-warning/5 rounded-lg border px-3 py-2 text-[12px]"
                        >
                            {warning}
                        </div>
                    ) : null}
                    {files.map((file) => (
                        <SettingsSection
                            key={file.name}
                            title={file.displayName}
                            actions={
                                file.managed ? (
                                    <StatusBadge status="Managed" type="warning" />
                                ) : canManage ? (
                                    <div className="flex items-center gap-2">
                                        <Button
                                            type="button"
                                            variant="outline"
                                            size="sm"
                                            onClick={() => openEdit(file)}
                                        >
                                            Edit
                                        </Button>
                                        <Button
                                            type="button"
                                            variant="ghost"
                                            size="sm"
                                            aria-label={`Delete ${file.displayName}`}
                                            onClick={() => setDeleteTarget(file)}
                                        >
                                            <Trash2 aria-hidden="true" className="text-destructive size-3.5" />
                                        </Button>
                                    </div>
                                ) : null
                            }
                        >
                            {file.content === null ? (
                                <p className="text-muted-foreground text-[12px]">
                                    You do not have permission to view the contents of this configuration.
                                </p>
                            ) : (
                                <pre className="bg-muted/40 max-h-96 overflow-auto rounded-md border p-3 font-mono text-[11px] whitespace-pre-wrap">
                                    {file.content}
                                </pre>
                            )}
                        </SettingsSection>
                    ))}
                </>
            )}

            <Dialog open={editing !== null} onOpenChange={(open) => (open ? undefined : setEditing(null))}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{editing?.file ? 'Edit configuration' : 'New dynamic configuration'}</DialogTitle>
                        <DialogDescription>
                            Coolify writes the file to the dynamic directory of the proxy. Traefik reads YAML files;
                            Caddy reads .caddy files.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="flex flex-col gap-4">
                        <div className="flex flex-col gap-1.5">
                            <Label htmlFor="dynamic-file-name">Filename</Label>
                            <Input
                                id="dynamic-file-name"
                                value={fileName}
                                onChange={(event) => setFileName(event.target.value)}
                                disabled={editing?.file !== null && editing?.file !== undefined}
                                placeholder="my-service.yaml"
                            />
                        </div>
                        <div className="flex flex-col gap-1.5">
                            <Label htmlFor="dynamic-value">Configuration</Label>
                            <textarea
                                id="dynamic-value"
                                rows={20}
                                spellCheck={false}
                                value={value}
                                onChange={(event) => setValue(event.target.value)}
                                className={textareaClass}
                            />
                        </div>
                    </div>
                    <DialogFooter>
                        <Button
                            type="button"
                            onClick={save}
                            disabled={saving || fileName.trim() === '' || value.trim() === ''}
                        >
                            Save
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={deleteTarget !== null} onOpenChange={(open) => (open ? undefined : setDeleteTarget(null))}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete dynamic configuration?</DialogTitle>
                        <DialogDescription>Delete the file {deleteTarget?.displayName}.</DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button type="button" variant="destructive" onClick={remove}>
                            Delete file
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </U14ServerShell>
    );
}

function EmptyState({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex min-h-28 flex-col items-center justify-center gap-1 rounded-lg border border-dashed px-6 text-center">
            <FileText aria-hidden="true" className="text-muted-foreground/60 size-5" />
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground max-w-md text-[12px]">{description}</p>
        </div>
    );
}
