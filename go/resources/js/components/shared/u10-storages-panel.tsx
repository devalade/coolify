import { Form } from '@inertiajs/react';
import { AlertTriangle, File as FileIcon, FolderOpen, HardDrive, Plus, Server } from 'lucide-react';
import type { ReactNode } from 'react';

import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import type { U10FileMount, U10StoragesPage, U10Volume } from './u10-types';

/**
 * The persistent storage screen shared by applications and standalone
 * databases, ported from App\Livewire\Project\Service\Storage and
 * App\Livewire\Project\Shared\Storages\All: named Docker volumes, file mounts,
 * and directory mounts.
 */
export default function U10StoragesPanel({ page, base }: { page: U10StoragesPage; base: string }) {
    const storage = `${base}/persistent-storage`;
    const disabled = !page.canUpdate;

    return (
        <div className="flex min-w-0 flex-col gap-5">
            <div>
                <h1 className="text-lg leading-6 font-semibold tracking-tight">Persistent storage</h1>
                <p className="text-muted-foreground mt-0.5 text-[12px]">
                    Volumes, files, and directories that keep data between deployments.
                </p>
            </div>
            {!page.canUpdate ? (
                <div className="border-warning/30 bg-warning/10 text-warning flex items-start gap-2 rounded-lg border px-4 py-3 text-[12px] leading-5">
                    <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                    <p>You can view the storage of this resource, but not change it.</p>
                </div>
            ) : null}
            {page.isCompose ? (
                <div className="border-warning/30 bg-warning/10 text-warning flex items-start gap-2 rounded-lg border px-4 py-3 text-[12px] leading-5">
                    <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                    <p>
                        This application deploys a Docker Compose file. Its volumes and mounts are managed in that file
                        and are read-only here.
                    </p>
                </div>
            ) : null}
            {page.volumeUnavailableReason ? (
                <div className="border-warning/30 bg-warning/10 text-warning flex items-start gap-2 rounded-lg border px-4 py-3 text-[12px] leading-5">
                    <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                    <p>{page.volumeUnavailableReason}</p>
                </div>
            ) : null}

            <U10Section
                title="Persistent volumes"
                description="A named Docker volume keeps its data when the container is replaced."
                icon={<HardDrive aria-hidden="true" className="size-3.5" />}
                count={page.volumes.length}
            >
                {page.volumes.length === 0 ? (
                    <U10Empty title="No volume" description="Add a named volume to keep data across deployments." />
                ) : (
                    <div className="flex flex-col divide-y">
                        {page.volumes.map((volume) => (
                            <U10VolumeRow key={volume.uuid} volume={volume} storage={storage} disabled={disabled} />
                        ))}
                    </div>
                )}

                {page.canUpdate && !page.isCompose && !page.volumeUnavailableReason ? (
                    <U10Add
                        title="Add a volume"
                        action={`${storage}/volumes`}
                        submit="Add volume"
                        defaultOpen={page.volumes.length === 0}
                    >
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Name</span>
                            <input
                                name="name"
                                defaultValue={page.defaultVolumeName}
                                required
                                pattern="[a-zA-Z0-9][a-zA-Z0-9._-]*"
                                className={u10Input}
                            />
                            <span className="text-muted-foreground text-[11px]">
                                Coolify prefixes the name with the resource id. The result must be unique.
                            </span>
                        </label>
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Mount path</span>
                            <input name="mount_path" placeholder="/app/data" required className={u10Input} />
                        </label>
                    </U10Add>
                ) : null}
            </U10Section>

            <U10Section
                title="Files"
                description="A file that Coolify writes next to the resource on its server and mounts into the container."
                icon={<FileIcon aria-hidden="true" className="size-3.5" />}
                count={page.files.length}
            >
                {page.files.length === 0 ? (
                    <U10Empty title="No file mount" description="Add a file to mount configuration into the container." />
                ) : (
                    <div className="flex flex-col divide-y">
                        {page.files.map((file) => (
                            <U10FileRow key={file.uuid} file={file} storage={storage} disabled={disabled} kind="file" />
                        ))}
                    </div>
                )}

                {page.canUpdate && !page.isCompose ? (
                    <div className="flex flex-col gap-2">
                        <U10Add title="Add a file" action={`${storage}/files`} submit="Add file" defaultOpen={false}>
                            <label className="flex flex-col gap-1.5">
                                <span className="text-[12px] font-medium">Mount path</span>
                                <input name="mount_path" placeholder="/app/config.yml" required className={u10Input} />
                            </label>
                            <label className="flex flex-col gap-1.5">
                                <span className="text-[12px] font-medium">Content</span>
                                <textarea name="content" rows={4} className={cn(u10Input, 'h-auto py-2 font-mono text-[12px]')} />
                            </label>
                            <label className="flex flex-col gap-1.5">
                                <span className="text-[12px] font-medium">Host path (optional)</span>
                                <input
                                    name="source"
                                    placeholder="A path under the resource directory, or an absolute path"
                                    className={u10Input}
                                />
                                <span className="text-muted-foreground text-[11px]">
                                    Empty writes the file at the resource directory plus the mount path.
                                </span>
                            </label>
                        </U10Add>
                        <U10Add title="Add a host file" action={`${storage}/host-files`} submit="Add host file" defaultOpen={false}>
                            <label className="flex flex-col gap-1.5">
                                <span className="text-[12px] font-medium">Source path on the server</span>
                                <input name="source" placeholder="/etc/localtime" required className={u10Input} />
                            </label>
                            <label className="flex flex-col gap-1.5">
                                <span className="text-[12px] font-medium">Mount path</span>
                                <input name="mount_path" placeholder="/etc/localtime" required className={u10Input} />
                            </label>
                        </U10Add>
                    </div>
                ) : null}
            </U10Section>

            <U10Section
                title="Directories"
                description="A directory on the server that is mounted into the container, so its data survives deployments."
                icon={<FolderOpen aria-hidden="true" className="size-3.5" />}
                count={page.directories.length}
            >
                {page.directories.length === 0 ? (
                    <U10Empty title="No directory mount" description="Add a directory to keep data between deployments." />
                ) : (
                    <div className="flex flex-col divide-y">
                        {page.directories.map((directory) => (
                            <U10FileRow
                                key={directory.uuid}
                                file={directory}
                                storage={storage}
                                disabled={disabled}
                                kind="directory"
                            />
                        ))}
                    </div>
                )}

                {page.canUpdate && !page.isCompose ? (
                    <U10Add
                        title="Add a directory"
                        action={`${storage}/directories`}
                        submit="Add directory"
                        defaultOpen={false}
                    >
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Source path</span>
                            <input name="source" defaultValue={page.defaultDirectorySource} required className={u10Input} />
                            <span className="text-muted-foreground text-[11px]">
                                A path under the resource directory, or an absolute path on the server.
                            </span>
                        </label>
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Mount path</span>
                            <input name="mount_path" placeholder="/app/data" required className={u10Input} />
                        </label>
                    </U10Add>
                ) : null}
            </U10Section>
        </div>
    );
}

function U10VolumeRow({ volume, storage, disabled }: { volume: U10Volume; storage: string; disabled: boolean }) {
    const locked = disabled || volume.readOnly;

    return (
        <div className="grid gap-3 py-3 first:pt-0 last:pb-0 lg:grid-cols-[minmax(0,1fr)_auto]">
            <Form action={`${storage}/volumes/${volume.uuid}`} method="post" className="grid gap-3 sm:grid-cols-2">
                {({ processing, errors }) => (
                    <>
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Name</span>
                            <input name="name" defaultValue={volume.name} disabled={locked} required className={u10Input} />
                            {errors.name ? <span className="text-destructive text-[11px]">{errors.name}</span> : null}
                        </label>
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Mount path</span>
                            <input
                                name="mount_path"
                                defaultValue={volume.mountPath}
                                disabled={locked}
                                required
                                className={u10Input}
                            />
                            {errors.mount_path ? (
                                <span className="text-destructive text-[11px]">{errors.mount_path}</span>
                            ) : null}
                        </label>
                        <label className="text-muted-foreground flex items-center gap-2 text-[12px]">
                            <input
                                type="checkbox"
                                name="is_preview_suffix_enabled"
                                defaultChecked={volume.previewSuffix}
                                disabled={locked}
                                className="size-3.5"
                            />
                            Suffix the volume in preview deployments
                        </label>
                        {volume.shared ? (
                            <p className="text-muted-foreground text-[11px]">
                                This volume is connected to a SQLite database.
                            </p>
                        ) : null}
                        {!locked ? (
                            <div className="flex items-center gap-2 sm:col-span-2">
                                <Button type="submit" variant="outline" disabled={processing}>
                                    Save
                                </Button>
                            </div>
                        ) : null}
                    </>
                )}
            </Form>
            {!locked && !volume.shared ? (
                <Form action={`${storage}/volumes/${volume.uuid}/delete`} method="post">
                    {({ processing }) => (
                        <Button type="submit" variant="ghost" disabled={processing}>
                            Delete
                        </Button>
                    )}
                </Form>
            ) : null}
        </div>
    );
}

function U10FileRow({
    file,
    storage,
    disabled,
    kind,
}: {
    file: U10FileMount;
    storage: string;
    disabled: boolean;
    kind: 'file' | 'directory';
}) {
    const locked = disabled || file.readOnly;
    const editable = kind === 'file' && !file.isHostFile;

    return (
        <div className="grid gap-3 py-3 first:pt-0 last:pb-0 lg:grid-cols-[minmax(0,1fr)_auto]">
            <Form action={`${storage}/files/${file.uuid}`} method="post" className="grid gap-3">
                {({ processing, errors }) => (
                    <>
                        <div className="flex flex-wrap items-center gap-2">
                            <span className="text-muted-foreground inline-flex items-center gap-1.5 text-[11px]">
                                <Server aria-hidden="true" className="size-3" />
                                {file.isHostFile ? 'Host file' : file.isDirectory ? 'Directory' : 'File'}
                            </span>
                            <code className="bg-muted overflow-x-auto rounded px-1.5 py-0.5 font-mono text-[11px]">
                                {file.fsPath}
                            </code>
                        </div>
                        <label className="flex flex-col gap-1.5">
                            <span className="text-[12px] font-medium">Mount path</span>
                            <input
                                name="mount_path"
                                defaultValue={file.mountPath}
                                disabled={locked}
                                required
                                className={u10Input}
                            />
                            {errors.mount_path ? (
                                <span className="text-destructive text-[11px]">{errors.mount_path}</span>
                            ) : null}
                        </label>
                        {editable ? (
                            <label className="flex flex-col gap-1.5">
                                <span className="text-[12px] font-medium">Content</span>
                                {!file.contentTooLarge ? <input type="hidden" name="content_editable" value="1" /> : null}
                                <textarea
                                    name="content"
                                    defaultValue={file.content}
                                    disabled={locked || file.contentTooLarge}
                                    rows={4}
                                    className={cn(u10Input, 'h-auto py-2 font-mono text-[12px]')}
                                />
                                {file.contentTooLarge ? (
                                    <span className="text-muted-foreground text-[11px]">
                                        This file is too large to edit here, so its content is left unchanged.
                                    </span>
                                ) : null}
                            </label>
                        ) : null}
                        {!locked ? (
                            <div className="flex items-center gap-2">
                                <Button type="submit" variant="outline" disabled={processing}>
                                    Save
                                </Button>
                            </div>
                        ) : null}
                    </>
                )}
            </Form>
            {!locked ? (
                <Form action={`${storage}/files/${file.uuid}/delete`} method="post">
                    {({ processing }) => (
                        <Button type="submit" variant="ghost" disabled={processing}>
                            Delete
                        </Button>
                    )}
                </Form>
            ) : null}
        </div>
    );
}

function U10Section({
    title,
    description,
    icon,
    count,
    children,
}: {
    title: string;
    description: string;
    icon: ReactNode;
    count: number;
    children: ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div className="min-w-0">
                    <h2 className="flex items-center gap-2 text-[13px] leading-5 font-semibold">
                        {icon}
                        {title}
                    </h2>
                    <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                </div>
                <span className="text-muted-foreground text-[11px] tabular-nums">{count}</span>
            </div>
            <div className="bg-background flex flex-col gap-3 rounded-lg border p-4 shadow-sm">{children}</div>
        </section>
    );
}

function U10Add({
    title,
    action,
    submit,
    defaultOpen,
    children,
}: {
    title: string;
    action: string;
    submit: string;
    defaultOpen: boolean;
    children: ReactNode;
}) {
    return (
        <details open={defaultOpen} className="border-t pt-3 first:border-t-0 first:pt-0">
            <summary className="text-muted-foreground hover:text-foreground inline-flex cursor-pointer items-center gap-1.5 text-[12px] font-medium">
                <Plus aria-hidden="true" className="size-3.5" />
                {title}
            </summary>
            <Form action={action} method="post" className="mt-3 flex flex-col gap-3">
                {({ processing, errors }) => (
                    <>
                        {children}
                        {errors.storage ? <span className="text-destructive text-[11px]">{errors.storage}</span> : null}
                        {errors.source ? <span className="text-destructive text-[11px]">{errors.source}</span> : null}
                        {errors.name ? <span className="text-destructive text-[11px]">{errors.name}</span> : null}
                        <div>
                            <Button type="submit" disabled={processing}>
                                {submit}
                            </Button>
                        </div>
                    </>
                )}
            </Form>
        </details>
    );
}

function U10Empty({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex min-h-24 flex-col items-center justify-center px-4 py-6 text-center">
            <p className="text-[13px] font-medium">{title}</p>
            <p className="text-muted-foreground mt-1 max-w-md text-[12px]">{description}</p>
        </div>
    );
}

const u10Input =
    'border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60';
