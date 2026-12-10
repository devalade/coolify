import { Link, router, usePage } from '@inertiajs/react';
import { useState, type ReactNode } from 'react';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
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

import type { NewSecret, SourceResource } from './types';

/** The title row of a source page, with the way back to the list. */
export function SourceHeader({
    title,
    subtitle,
    badge,
    actions,
}: {
    title: string;
    subtitle: string;
    badge?: ReactNode;
    actions?: ReactNode;
}) {
    return (
        <header className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div className="min-w-0">
                <Link href="/sources" className="text-muted-foreground hover:text-foreground text-[11px]">
                    Sources
                </Link>
                <div className="flex flex-wrap items-center gap-2">
                    <h1 className="truncate text-xl font-semibold tracking-tight">{title}</h1>
                    {badge}
                </div>
                <p className="text-muted-foreground text-[13px]">{subtitle}</p>
            </div>
            {actions ? <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
        </header>
    );
}

export function ConnectionBadge({ connected }: { connected: boolean }) {
    return connected ? (
        <Badge variant="secondary" className="text-[10px]">
            Connected
        </Badge>
    ) : (
        <Badge variant="outline" className="text-[10px]">
            Setup incomplete
        </Badge>
    );
}

/** A secret the server made and shows once, such as a new webhook token. */
export function NewSecretNotice() {
    const flash = usePage().flash as { newSecret?: NewSecret } | undefined;
    const secret = flash?.newSecret;
    if (!secret) {
        return null;
    }

    return (
        <Alert>
            <AlertTitle>{secret.label}</AlertTitle>
            <AlertDescription>
                <p>Copy it now. Coolify stores it encrypted and cannot show it again.</p>
                <code className="bg-muted rounded px-2 py-1 font-mono text-[12px] break-all select-all">
                    {secret.value}
                </code>
            </AlertDescription>
        </Alert>
    );
}

/** The applications that deploy from a source. */
export function ResourcesTable({ resources, repository }: { resources: SourceResource[]; repository: boolean }) {
    const [search, setSearch] = useState('');
    const query = search.trim().toLowerCase();
    const visible = resources.filter((resource) =>
        `${resource.project} ${resource.environment} ${resource.name} ${repository ? resource.repository : resource.type}`
            .toLowerCase()
            .includes(query),
    );

    if (resources.length === 0) {
        return (
            <div className="flex min-h-32 flex-col items-center justify-center p-6 text-center">
                <h3 className="text-[13px] font-semibold">No resources use this source</h3>
                <p className="text-muted-foreground mt-1 text-[12px]">
                    Applications appear here after this source is selected as their source.
                </p>
            </div>
        );
    }

    return (
        <div>
            <div className="border-b p-3">
                <Input
                    type="search"
                    value={search}
                    placeholder="Search resources"
                    aria-label="Search resources"
                    className="max-w-sm"
                    onChange={(event) => setSearch(event.target.value)}
                />
            </div>
            <div className="overflow-x-auto">
                <table className="w-full min-w-[640px] text-left text-[12px]">
                    <thead className="bg-muted/40 text-muted-foreground text-[11px]">
                        <tr>
                            <th className="px-4 py-2.5 font-medium">Project</th>
                            <th className="px-4 py-2.5 font-medium">Environment</th>
                            <th className="px-4 py-2.5 font-medium">Resource</th>
                            <th className="px-4 py-2.5 font-medium">{repository ? 'Repository' : 'Type'}</th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {visible.map((resource) => (
                            <tr key={resource.href} className="hover:bg-accent/40">
                                <td className="text-muted-foreground px-4 py-2.5">{resource.project}</td>
                                <td className="text-muted-foreground px-4 py-2.5">{resource.environment}</td>
                                <td className="px-4 py-2.5">
                                    <Link href={resource.href} className="font-medium hover:underline">
                                        {resource.name}
                                    </Link>
                                </td>
                                <td className="text-muted-foreground px-4 py-2.5">
                                    {repository ? resource.repository : resource.type}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        </div>
    );
}

/** A delete that asks for the name of the source, as the PHP modal does. */
export function DeleteSource({
    name,
    label,
    path,
    canDelete,
}: {
    name: string;
    label: string;
    path: string;
    canDelete: boolean;
}) {
    const [open, setOpen] = useState(false);
    const [confirmation, setConfirmation] = useState('');

    return (
        <>
            <Button
                type="button"
                variant="destructive"
                size="sm"
                disabled={!canDelete}
                title={canDelete ? undefined : `You do not have permission to delete this ${label}.`}
                onClick={() => setOpen(true)}
            >
                Delete
            </Button>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete {label}?</DialogTitle>
                        <DialogDescription>
                            The source is permanently deleted from Coolify. Applications that use it need another Git
                            provider first.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="delete-source-name">Enter the name {name} to confirm</Label>
                        <Input
                            id="delete-source-name"
                            value={confirmation}
                            autoComplete="off"
                            onChange={(event) => setConfirmation(event.target.value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                            Cancel
                        </Button>
                        <Button
                            type="button"
                            variant="destructive"
                            disabled={confirmation !== name}
                            onClick={() => router.delete(path)}
                        >
                            Permanently delete
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}

export function SharedNotice({ ownTeam, isSystemWide }: { ownTeam: boolean; isSystemWide: boolean }) {
    if (ownTeam) {
        return null;
    }

    return (
        <Alert>
            <AlertTitle>Shared by another team</AlertTitle>
            <AlertDescription>
                {isSystemWide
                    ? 'This source is available to every team on this instance. Only an instance admin can change it.'
                    : 'You can read this source, not change it.'}
            </AlertDescription>
        </Alert>
    );
}
