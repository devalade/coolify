import { toast } from '@ui-sdk/react/toast';
import {
    ChevronDown,
    Download,
    File as FileIcon,
    FilePlus,
    Folder,
    FolderPlus,
    Link2,
    MoreHorizontal,
    Pencil,
    RefreshCw,
    Shield,
    TextCursorInput,
    Trash2,
    Upload,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type DragEvent, type FormEvent } from 'react';

import { Button, buttonVariants } from '@/components/ui/button';
import { CodeEditor } from '@/components/ui/code-editor';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { cn } from '@/lib/utils';

import { getJSON, postJSON } from './u11-http';
import type { U10bDownloadAnswer, U10bEntry, U10bFilesPage, U10bFilesState } from './u10b-files-types';

type Prompt =
    | { kind: 'file' }
    | { kind: 'folder' }
    | { kind: 'rename'; entry: U10bEntry }
    | { kind: 'chmod'; entry: U10bEntry }
    | { kind: 'delete'; entry: U10bEntry };

interface Editor {
    name: string;
    path: string;
    language: string;
    content: string;
}

const GRID = 'grid grid-cols-[1.5rem_minmax(0,1fr)_4.5rem_2rem] items-center gap-3 md:grid-cols-[1.5rem_minmax(0,1fr)_4rem_6rem_6rem_5rem_10rem_2rem]';

/**
 * The file browser of an application, a database or a service, ported from
 * App\Livewire\Project\Shared\FileBrowser. It lists a running container, opens
 * and edits text files, uploads, downloads, renames, changes the permissions,
 * creates and deletes. The server checks every request again, so the folder
 * and the container that this panel holds are only a request.
 */
export default function U10bFilesPanel({ files }: { files: U10bFilesPage }) {
    const base = files.base;
    const [state, setState] = useState<U10bFilesState | null>(null);
    const [failed, setFailed] = useState('');
    const [busy, setBusy] = useState('');
    const [prompt, setPrompt] = useState<Prompt | null>(null);
    const [editor, setEditor] = useState<Editor | null>(null);
    const [dragging, setDragging] = useState(false);
    const upload = useRef<HTMLInputElement>(null);
    const polls = useRef<number[]>([]);
    const loaded = useRef(false);

    const load = useCallback(
        async (params: { container?: string; path?: string; open?: string; helper?: boolean } = {}) => {
            const query = new URLSearchParams();
            if (params.container) {
                query.set('container', params.container);
            }
            if (params.path) {
                query.set('path', params.path);
            }
            if (params.open) {
                query.set('open', params.open);
            }
            if (params.helper) {
                query.set('helper', '1');
            }
            const result = await getJSON<U10bFilesState & { error?: string }>(`${base}/files/state?${query.toString()}`);
            if (result.ok && result.data) {
                loaded.current = true;
                setState(result.data);
                setFailed('');

                return;
            }
            if (loaded.current) {
                toast.error(result.data?.error ?? 'The files could not be loaded.');

                return;
            }
            setFailed(result.data?.error ?? 'The files could not be loaded.');
        },
        [base],
    );

    useEffect(() => {
        void load();
        const timers = polls.current;

        return () => timers.forEach((timer) => window.clearInterval(timer));
    }, [load]);

    const here = state
        ? { container: state.container, path: state.path, helper: state.helper }
        : { container: '', path: '', helper: false };

    const run = async (label: string, work: () => Promise<void>) => {
        setBusy(label);
        try {
            await work();
        } finally {
            setBusy('');
        }
    };

    const reload = () => load({ container: here.container, path: here.path, helper: here.helper });

    const act = (label: string, endpoint: string, body: Record<string, unknown>, done?: () => void) =>
        run(label, async () => {
            const result = await postJSON<{ message?: string; error?: string }>(`${base}/files/${endpoint}`, {
                ...here,
                ...body,
            });
            if (!result.ok) {
                toast.error(result.data?.error ?? 'The action failed. Check the connection and try again.');
                if (result.status === 409) {
                    await load();
                }

                return;
            }
            toast.success(result.data?.message ?? 'Done.');
            done?.();
            await reload();
        });

    const openFolder = (name: string) =>
        run('Loading files…', () => load({ container: here.container, path: here.path, open: name, helper: here.helper }));
    const goTo = (path: string) =>
        run('Loading files…', () => load({ container: here.container, path, helper: here.helper }));

    const edit = (entry: U10bEntry) =>
        run('Opening file…', async () => {
            const result = await postJSON<{ path: string; content: string; language: string; error?: string }>(
                `${base}/files/read`,
                { ...here, name: entry.name },
            );
            if (!result.ok || !result.data) {
                toast.error(result.data?.error ?? 'The file could not be opened.');

                return;
            }
            setEditor({ name: entry.name, path: result.data.path, language: result.data.language, content: result.data.content });
        });

    const save = () =>
        editor
            ? act('Saving file…', 'save', { name: editor.name, contentBase64: toBase64(editor.content) }, () => setEditor(null))
            : Promise.resolve();

    const download = (entry: U10bEntry) =>
        run(entry.type === 'dir' ? 'Preparing folder download…' : 'Preparing file download…', async () => {
            const result = await postJSON<U10bDownloadAnswer>(`${base}/files/download`, { ...here, name: entry.name });
            if (!result.ok || !result.data) {
                toast.error(result.data?.error ?? 'The download could not start.');

                return;
            }
            if (result.data.status === 'ready' && result.data.token) {
                window.location.href = `${base}/files/download/${result.data.token}`;

                return;
            }
            if (result.data.status === 'preparing' && result.data.id) {
                toast.info(result.data.message ?? 'Preparing the download.');
                const id = result.data.id;
                const timer = window.setInterval(() => {
                    void getJSON<U10bDownloadAnswer>(`${base}/files/download-status/${id}`).then((status) => {
                        if (status.data?.status === 'ready' && status.data.url) {
                            window.clearInterval(timer);
                            window.location.href = status.data.url;
                        } else if (status.data?.status === 'failed') {
                            window.clearInterval(timer);
                            toast.error(status.data.message ?? 'The download failed.');
                        }
                    });
                }, 3000);
                polls.current.push(timer);
            }
        });

    const send = (file: File) =>
        run('Uploading file…', async () => {
            const body = new FormData();
            body.set('container', here.container);
            body.set('path', here.path);
            body.set('helper', here.helper ? '1' : '0');
            body.set('file', file);
            const cookie = document.cookie
                .split('; ')
                .find((item) => item.startsWith('XSRF-TOKEN='))
                ?.slice('XSRF-TOKEN='.length);
            try {
                const response = await fetch(`${base}/files/upload`, {
                    method: 'POST',
                    headers: { Accept: 'application/json', 'X-XSRF-TOKEN': cookie ? decodeURIComponent(cookie) : '' },
                    body,
                });
                const data = response.headers.get('content-type')?.includes('json')
                    ? ((await response.json()) as { message?: string; error?: string })
                    : null;
                if (!response.ok) {
                    toast.error(data?.error ?? 'The upload failed.');

                    return;
                }
                toast.success(data?.message ?? 'Uploaded.');
                await reload();
            } catch {
                toast.error('The upload failed. Check the connection and try again.');
            }
        });

    const drop = (event: DragEvent<HTMLDivElement>) => {
        event.preventDefault();
        setDragging(false);
        const file = event.dataTransfer.files.item(0);
        if (file && state?.containerRunning) {
            void send(file);
        }
    };

    if (failed !== '') {
        return (
            <Panel>
                <Empty title="Could not load files" description={failed} />
                <div className="flex justify-center pb-4">
                    <Button variant="outline" size="sm" onClick={() => void load()}>
                        Retry
                    </Button>
                </div>
            </Panel>
        );
    }
    if (state === null) {
        return (
            <Panel>
                <p className="text-muted-foreground p-6 text-center text-[12px]">Loading files…</p>
            </Panel>
        );
    }

    const ready = state.containerRunning && !state.shellUnavailable;
    const crumbs = breadcrumbs(state.path);

    return (
        <div className="flex min-w-0 flex-col gap-4">
            <div className="flex flex-wrap items-end justify-between gap-3">
                <div className="min-w-0">
                    <h1 className="text-lg leading-6 font-semibold tracking-tight">Files</h1>
                    <p className="text-muted-foreground mt-0.5 text-[12px]">
                        Browse and manage files inside the running container.
                    </p>
                </div>
                {ready ? (
                    <div className="flex flex-wrap items-center gap-2">
                        <input
                            ref={upload}
                            type="file"
                            className="hidden"
                            aria-label="File to upload"
                            onChange={(event) => {
                                const file = event.target.files?.item(0);
                                event.target.value = '';
                                if (file) {
                                    void send(file);
                                }
                            }}
                        />
                        <Button variant="outline" size="sm" onClick={() => upload.current?.click()}>
                            <Upload aria-hidden="true" className="size-3.5" />
                            Upload
                        </Button>
                        <DropdownMenu>
                            <DropdownMenuTrigger className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                                New
                                <ChevronDown aria-hidden="true" className="size-3 opacity-60" />
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                                <DropdownMenuItem onClick={() => setPrompt({ kind: 'file' })}>
                                    <FilePlus aria-hidden="true" className="size-3.5" />
                                    New file
                                </DropdownMenuItem>
                                <DropdownMenuItem onClick={() => setPrompt({ kind: 'folder' })}>
                                    <FolderPlus aria-hidden="true" className="size-3.5" />
                                    New folder
                                </DropdownMenuItem>
                            </DropdownMenuContent>
                        </DropdownMenu>
                        <Button variant="outline" size="sm" onClick={() => void run('Loading files…', reload)}>
                            <RefreshCw aria-hidden="true" className="size-3.5" />
                            Refresh
                        </Button>
                    </div>
                ) : null}
            </div>

            <Panel>
                {Object.values(state.errors).map((error) => (
                    <p key={error} role="alert" className="text-destructive border-b px-4 py-2 text-[12px]">
                        {error}
                    </p>
                ))}
                {!state.containerRunning ? (
                    <Empty title="Container is not running" description="Start the container to browse its files." />
                ) : state.shellUnavailable ? (
                    <Empty
                        title="File browser is not available"
                        description={`Coolify cannot open the files of this container. ${state.helperError}`.trim()}
                    />
                ) : (
                    <div
                        onDragOver={(event) => {
                            event.preventDefault();
                            setDragging(true);
                        }}
                        onDragLeave={() => setDragging(false)}
                        onDrop={drop}
                        className={cn('relative', dragging && 'ring-ring/40 ring-2 ring-inset')}
                    >
                        <div className="flex flex-wrap items-center gap-3 border-b px-4 py-2.5">
                            {state.containers.length > 1 ? (
                                <div className="w-full sm:w-72">
                                    <Select
                                        items={state.containers.map((name) => ({ value: name, label: name }))}
                                        value={state.container}
                                        onValueChange={(name) => {
                                            if (name !== null) {
                                                void run('Loading files…', () => load({ container: name }));
                                            }
                                        }}
                                    >
                                        <SelectTrigger aria-label="Container" className="w-full" size="sm">
                                            <SelectValue placeholder="Select a container" />
                                        </SelectTrigger>
                                        <SelectContent>
                                            {state.containers.map((name) => (
                                                <SelectItem key={name} value={name}>
                                                    {name}
                                                </SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                            ) : null}
                            <nav aria-label="Folder" className="flex min-w-0 flex-wrap items-center text-[13px]">
                                {crumbs.map((crumb, index) => (
                                    <span key={crumb.path} className="flex items-center">
                                        {index > 1 ? <span className="text-muted-foreground">/</span> : null}
                                        {index === crumbs.length - 1 ? (
                                            <span className="font-medium">{crumb.label}</span>
                                        ) : (
                                            <button
                                                type="button"
                                                className="text-muted-foreground hover:text-foreground cursor-pointer underline-offset-4 hover:underline"
                                                onClick={() => void goTo(crumb.path)}
                                            >
                                                {crumb.label}
                                            </button>
                                        )}
                                    </span>
                                ))}
                            </nav>
                            {busy ? (
                                <span role="status" className="text-muted-foreground ml-auto text-[12px]">
                                    {busy}
                                </span>
                            ) : null}
                        </div>

                        {state.entries.length === 0 ? (
                            <Empty title="This folder is empty" description="Upload a file to get started." />
                        ) : (
                            <div className={cn(busy && 'opacity-60')}>
                                <div className={cn(GRID, 'text-muted-foreground border-b px-4 py-2 text-[11px] font-medium')}>
                                    <span />
                                    <span>Name</span>
                                    <span className="hidden md:block">Perms</span>
                                    <span className="hidden md:block">Owner</span>
                                    <span className="hidden md:block">Group</span>
                                    <span className="text-right">Size</span>
                                    <span className="hidden md:block">Modified</span>
                                    <span className="sr-only">Actions</span>
                                </div>
                                <ul className="divide-y">
                                    {state.entries.map((entry) => (
                                        <li key={entry.name} className={cn(GRID, 'min-h-11 px-4 py-1.5 text-[13px]')}>
                                            <span className="text-muted-foreground">
                                                {entry.type === 'dir' ? (
                                                    <Folder aria-hidden="true" className="size-4" />
                                                ) : entry.type === 'symlink' ? (
                                                    <Link2 aria-hidden="true" className="size-4" />
                                                ) : (
                                                    <FileIcon aria-hidden="true" className="size-4" />
                                                )}
                                            </span>
                                            {entry.type === 'dir' ? (
                                                <button
                                                    type="button"
                                                    className="hover:text-foreground min-w-0 cursor-pointer truncate text-left font-medium hover:underline"
                                                    onClick={() => void openFolder(entry.name)}
                                                >
                                                    {entry.name}
                                                </button>
                                            ) : (
                                                <span className="min-w-0 truncate" title={entry.name}>
                                                    {entry.name}
                                                </span>
                                            )}
                                            <span className="text-muted-foreground hidden font-mono text-[12px] md:block">
                                                {entry.perms || '-'}
                                            </span>
                                            <span className="text-muted-foreground hidden truncate md:block">
                                                {entry.owner || '-'}
                                            </span>
                                            <span className="text-muted-foreground hidden truncate md:block">
                                                {entry.group || '-'}
                                            </span>
                                            <span className="text-muted-foreground text-right tabular-nums">
                                                {entry.type === 'dir' ? '-' : formatBytes(entry.size)}
                                            </span>
                                            <span className="text-muted-foreground hidden tabular-nums md:block">
                                                {entry.mtime ? formatTime(entry.mtime) : '-'}
                                            </span>
                                            <DropdownMenu>
                                                <DropdownMenuTrigger
                                                    aria-label={`Actions for ${entry.name}`}
                                                    className={buttonVariants({ variant: 'ghost', size: 'icon' }) + ' size-8'}
                                                >
                                                    <MoreHorizontal aria-hidden="true" className="size-4" />
                                                </DropdownMenuTrigger>
                                                <DropdownMenuContent align="end">
                                                    {entry.type !== 'dir' ? (
                                                        <DropdownMenuItem onClick={() => void edit(entry)}>
                                                            <Pencil aria-hidden="true" className="size-3.5" />
                                                            Edit
                                                        </DropdownMenuItem>
                                                    ) : null}
                                                    <DropdownMenuItem onClick={() => void download(entry)}>
                                                        <Download aria-hidden="true" className="size-3.5" />
                                                        Download
                                                    </DropdownMenuItem>
                                                    <DropdownMenuItem onClick={() => setPrompt({ kind: 'chmod', entry })}>
                                                        <Shield aria-hidden="true" className="size-3.5" />
                                                        Permissions
                                                    </DropdownMenuItem>
                                                    <DropdownMenuItem onClick={() => setPrompt({ kind: 'rename', entry })}>
                                                        <TextCursorInput aria-hidden="true" className="size-3.5" />
                                                        Rename
                                                    </DropdownMenuItem>
                                                    <DropdownMenuSeparator />
                                                    <DropdownMenuItem
                                                        variant="destructive"
                                                        onClick={() => setPrompt({ kind: 'delete', entry })}
                                                    >
                                                        <Trash2 aria-hidden="true" className="size-3.5" />
                                                        Delete
                                                    </DropdownMenuItem>
                                                </DropdownMenuContent>
                                            </DropdownMenu>
                                        </li>
                                    ))}
                                </ul>
                            </div>
                        )}
                    </div>
                )}
            </Panel>

            <PromptDialog
                prompt={prompt}
                onClose={() => setPrompt(null)}
                onSubmit={(value) => {
                    if (prompt === null) {
                        return;
                    }
                    setPrompt(null);
                    switch (prompt.kind) {
                        case 'file':
                            void act('Creating file…', 'create', { name: value });
                            break;
                        case 'folder':
                            void act('Creating folder…', 'mkdir', { name: value });
                            break;
                        case 'rename':
                            void act('Renaming…', 'rename', { name: prompt.entry.name, newName: value });
                            break;
                        case 'chmod':
                            void act('Updating permissions…', 'chmod', { name: prompt.entry.name, mode: value });
                            break;
                        case 'delete':
                            void act(prompt.entry.type === 'dir' ? 'Deleting folder…' : 'Deleting file…', 'delete', {
                                name: prompt.entry.name,
                            });
                            break;
                    }
                }}
            />

            <Dialog open={editor !== null} onOpenChange={(open) => !open && setEditor(null)}>
                <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>Edit file</DialogTitle>
                        <DialogDescription className="font-mono text-[12px] break-all">{editor?.path}</DialogDescription>
                    </DialogHeader>
                    {editor ? (
                        <CodeEditor
                            id="u10b-file-content"
                            value={editor.content}
                            language={editor.language}
                            rows={16}
                            onChange={(content) => setEditor({ ...editor, content })}
                        />
                    ) : null}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEditor(null)}>
                            Cancel
                        </Button>
                        <Button onClick={() => void save()}>Save changes</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function PromptDialog({
    prompt,
    onClose,
    onSubmit,
}: {
    prompt: Prompt | null;
    onClose: () => void;
    onSubmit: (value: string) => void;
}) {
    const [value, setValue] = useState('');
    const kind = prompt?.kind;
    const entry = prompt && 'entry' in prompt ? prompt.entry : null;

    useEffect(() => {
        if (kind === 'rename' && entry) {
            setValue(entry.name);
        } else if (kind === 'chmod' && entry) {
            setValue(entry.perms);
        } else {
            setValue('');
        }
    }, [kind, entry]);

    const copy = {
        file: { title: 'New file', label: 'File name', placeholder: 'config.yml', submit: 'Create file' },
        folder: { title: 'New folder', label: 'Folder name', placeholder: 'plugins', submit: 'Create folder' },
        rename: { title: 'Rename', label: 'New name', placeholder: '', submit: 'Rename' },
        chmod: { title: 'Change permissions', label: 'Octal mode', placeholder: '644', submit: 'Apply' },
        delete: { title: 'Delete this item?', label: '', placeholder: '', submit: 'Delete' },
    };
    const text = kind ? copy[kind] : copy.file;

    const submit = (event: FormEvent) => {
        event.preventDefault();
        onSubmit(value);
    };

    return (
        <Dialog open={prompt !== null} onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="sm:max-w-md">
                <form onSubmit={submit} className="grid gap-4">
                    <DialogHeader>
                        <DialogTitle>{text.title}</DialogTitle>
                        <DialogDescription>
                            {kind === 'delete' && entry
                                ? `This permanently deletes ${entry.name} inside the container. This cannot be undone.`
                                : kind === 'chmod' && entry
                                  ? `Set the octal permission mode for ${entry.name}.`
                                  : kind === 'rename' && entry
                                    ? `Rename ${entry.name}.`
                                    : 'Created in the folder that is open.'}
                        </DialogDescription>
                    </DialogHeader>
                    {kind !== 'delete' ? (
                        <div className="grid gap-1.5">
                            <Label htmlFor="u10b-prompt">{text.label}</Label>
                            <Input
                                id="u10b-prompt"
                                value={value}
                                required
                                autoFocus
                                placeholder={text.placeholder}
                                onChange={(event) => setValue(event.target.value)}
                            />
                        </div>
                    ) : null}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>
                            Cancel
                        </Button>
                        <Button type="submit" variant={kind === 'delete' ? 'destructive' : 'default'}>
                            {text.submit}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

function Panel({ children }: { children: React.ReactNode }) {
    return <section className="bg-card min-w-0 overflow-hidden rounded-xl border shadow-sm">{children}</section>;
}

function Empty({ title, description }: { title: string; description: string }) {
    return (
        <div className="flex flex-col items-center gap-1 px-4 py-10 text-center">
            <Folder aria-hidden="true" className="text-muted-foreground size-8" />
            <h2 className="text-[13px] font-semibold">{title}</h2>
            <p className="text-muted-foreground max-w-md text-[12px] leading-5">{description}</p>
        </div>
    );
}

export function breadcrumbs(path: string): { label: string; path: string }[] {
    const crumbs = [{ label: '/', path: '/' }];
    let accumulated = '';
    for (const segment of path.split('/').filter((part) => part !== '')) {
        accumulated += `/${segment}`;
        crumbs.push({ label: segment, path: accumulated });
    }

    return crumbs;
}

/** The text of a file as base64 of its UTF-8 bytes: the server trims every plain string. */
function toBase64(text: string): string {
    let binary = '';
    for (const byte of new TextEncoder().encode(text)) {
        binary += String.fromCharCode(byte);
    }

    return btoa(binary);
}

function formatBytes(bytes: number): string {
    if (bytes <= 0) {
        return '0 B';
    }
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const exponent = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);

    return `${Math.round((bytes / 1024 ** exponent) * 100) / 100} ${units[exponent]}`;
}

function formatTime(seconds: number): string {
    return new Date(seconds * 1000).toISOString().slice(0, 16).replace('T', ' ');
}
