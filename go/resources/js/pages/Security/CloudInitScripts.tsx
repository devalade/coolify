import { router, useForm } from '@inertiajs/react';
import { FileCode2, Plus, Settings, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import SecurityTabs from '@/components/security/SecurityTabs';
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

interface CloudInitScript {
    uuid: string;
    name: string;
    script: string;
    updatedAt: string | null;
    updatedHuman: string;
    canView: boolean;
    canUpdate: boolean;
    canDelete: boolean;
}

interface Props {
    shell: Shell;
    scripts: CloudInitScript[];
    canCreate: boolean;
    openUuid: string;
}

interface ScriptForm {
    name: string;
    script: string;
}

const emptyForm = (): ScriptForm => ({ name: '', script: '' });

export default function CloudInitScripts({ shell, scripts, canCreate, openUuid }: Props) {
    const [creating, setCreating] = useState(false);
    const [editing, setEditing] = useState<CloudInitScript | null>(
        () => scripts.find((script) => script.uuid === openUuid) ?? null,
    );
    const [deleting, setDeleting] = useState<CloudInitScript | null>(null);
    const [deleteConfirmation, setDeleteConfirmation] = useState('');

    const createForm = useForm<ScriptForm>(emptyForm());
    const editForm = useForm<ScriptForm>({
        name: editing?.name ?? '',
        script: editing?.script ?? '',
    });

    const openCreate = () => {
        createForm.reset();
        createForm.setData(emptyForm());
        createForm.clearErrors();
        setCreating(true);
    };

    const openEdit = (script: CloudInitScript) => {
        editForm.setData({ name: script.name, script: script.script });
        editForm.clearErrors();
        setEditing(script);
    };

    const submitCreate = (event: FormEvent) => {
        event.preventDefault();
        createForm.post('/security/cloud-init-scripts', {
            preserveScroll: true,
            onSuccess: () => {
                setCreating(false);
                createForm.reset();
            },
        });
    };

    const submitEdit = (event: FormEvent) => {
        event.preventDefault();
        if (!editing) {
            return;
        }
        editForm.patch(`/security/cloud-init-scripts/${editing.uuid}`, {
            preserveScroll: true,
            onSuccess: () => setEditing(null),
        });
    };

    const deleteScript = () => {
        if (!deleting) {
            return;
        }
        router.delete(`/security/cloud-init-scripts/${deleting.uuid}`, {
            preserveScroll: true,
            onSuccess: () => {
                setDeleting(null);
                setDeleteConfirmation('');
            },
        });
    };

    return (
        <AppShell shell={shell} title="Cloud-Init Scripts">
            <div className="flex flex-col gap-5">
                <SecurityTabs active="cloud-init-scripts" />

                <section className="bg-card rounded-xl border">
                    <header className="flex items-center justify-between gap-3 border-b px-4 py-3">
                        <div>
                            <h2 className="text-[13px] font-semibold">Cloud-init scripts</h2>
                            <p className="text-muted-foreground text-[11px]">
                                Reusable initialization scripts for cloud servers.
                            </p>
                        </div>
                        {canCreate ? (
                            <Button size="sm" onClick={openCreate}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                New script
                            </Button>
                        ) : null}
                    </header>

                    {scripts.length === 0 ? (
                        <div className="flex min-h-36 flex-col items-center justify-center p-6 text-center">
                            <FileCode2 aria-hidden="true" className="text-muted-foreground/60 size-6" />
                            <h2 className="mt-3 text-[13px] font-semibold">No cloud-init scripts</h2>
                            <p className="text-muted-foreground mt-1 text-[12px]">
                                Create a script to reuse it during server provisioning.
                            </p>
                        </div>
                    ) : (
                        <ul className="divide-y">
                            {scripts.map((script) => (
                                <li
                                    key={script.uuid}
                                    className="grid min-h-14 grid-cols-[minmax(0,1fr)_10rem_2rem] items-center gap-3 px-4 py-2.5"
                                >
                                    <h3 className="truncate text-[13px] font-semibold">{script.name}</h3>
                                    <p className="text-muted-foreground text-[11px]">
                                        {script.updatedHuman ? `Updated ${script.updatedHuman}` : '-'}
                                    </p>
                                    <div className="flex justify-end">
                                        <button
                                            type="button"
                                            aria-label={`Edit ${script.name}`}
                                            className="hover:bg-accent inline-flex size-7 items-center justify-center rounded-md"
                                            onClick={() => openEdit(script)}
                                        >
                                            <Settings aria-hidden="true" className="size-3.5" />
                                        </button>
                                    </div>
                                </li>
                            ))}
                        </ul>
                    )}
                </section>
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>New Cloud-Init Script</DialogTitle>
                        <DialogDescription>
                            Cloud-config YAML or another script accepted by your provider.
                        </DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitCreate} className="flex flex-col gap-4">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17b-script-name">Script name</Label>
                            <Input
                                id="u17b-script-name"
                                value={createForm.data.name}
                                placeholder="Install Docker"
                                onChange={(event) => createForm.setData('name', event.target.value)}
                            />
                            {createForm.errors.name ? (
                                <p className="text-destructive-foreground text-[11px]">{createForm.errors.name}</p>
                            ) : null}
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17b-script-body">Script content</Label>
                            <textarea
                                id="u17b-script-body"
                                rows={12}
                                value={createForm.data.script}
                                placeholder="#cloud-config"
                                className="border-input min-h-40 rounded-md border bg-transparent px-3 py-2 font-mono text-[12px]"
                                onChange={(event) => createForm.setData('script', event.target.value)}
                            />
                            {createForm.errors.script ? (
                                <p className="text-destructive-foreground text-[11px]">{createForm.errors.script}</p>
                            ) : null}
                        </div>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={createForm.processing}>
                                Create script
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>Edit Cloud-Init Script</DialogTitle>
                        <DialogDescription>Edit the reusable initialization script.</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitEdit} className="flex flex-col gap-4">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17b-edit-script-name">Script name</Label>
                            <Input
                                id="u17b-edit-script-name"
                                value={editForm.data.name}
                                onChange={(event) => editForm.setData('name', event.target.value)}
                            />
                            {editForm.errors.name ? (
                                <p className="text-destructive-foreground text-[11px]">{editForm.errors.name}</p>
                            ) : null}
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u17b-edit-script-body">Script content</Label>
                            <textarea
                                id="u17b-edit-script-body"
                                rows={16}
                                value={editForm.data.script}
                                className="border-input min-h-48 rounded-md border bg-transparent px-3 py-2 font-mono text-[12px]"
                                onChange={(event) => editForm.setData('script', event.target.value)}
                            />
                            {editForm.errors.script ? (
                                <p className="text-destructive-foreground text-[11px]">{editForm.errors.script}</p>
                            ) : null}
                        </div>
                        <DialogFooter className="items-center justify-between">
                            <div>
                                {editing?.canDelete ? (
                                    <Button
                                        type="button"
                                        variant="destructive"
                                        onClick={() => {
                                            setDeleting(editing);
                                            setDeleteConfirmation('');
                                            setEditing(null);
                                        }}
                                    >
                                        <Trash2 aria-hidden="true" className="size-3.5" />
                                        Delete
                                    </Button>
                                ) : null}
                            </div>
                            <div className="flex gap-2">
                                <Button type="button" variant="outline" onClick={() => setEditing(null)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={editForm.processing || !editing?.canUpdate}>
                                    Save changes
                                </Button>
                            </div>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog
                open={deleting !== null}
                onOpenChange={(open) => {
                    if (!open) {
                        setDeleting(null);
                        setDeleteConfirmation('');
                    }
                }}
            >
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Script Deletion?</DialogTitle>
                        <DialogDescription>
                            This cloud-init script will be permanently deleted. This action cannot be undone.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17b-delete-script-confirmation">Script name</Label>
                        <p className="text-muted-foreground text-[11px]">Enter {deleting?.name} to confirm deletion.</p>
                        <Input
                            id="u17b-delete-script-confirmation"
                            value={deleteConfirmation}
                            onChange={(event) => setDeleteConfirmation(event.target.value)}
                            autoComplete="off"
                        />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDeleting(null)}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            disabled={deleteConfirmation !== deleting?.name}
                            onClick={deleteScript}
                        >
                            Delete script
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}
