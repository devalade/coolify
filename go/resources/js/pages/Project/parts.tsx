import { Form, Link } from '@inertiajs/react';
import { FolderKanban, Layers, Plus, Settings } from 'lucide-react';
import type { InputHTMLAttributes, ReactNode } from 'react';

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
import { cn } from '@/lib/utils';

/** The compact page title of a project page: a 24px title and a 13px summary. */
export function U03PageHeader({ title, summary, actions }: { title: string; summary: ReactNode; actions?: ReactNode }) {
    return (
        <header className="mb-5 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div className="min-w-0">
                <h1 className="truncate text-2xl leading-7 font-semibold tracking-tight">{title}</h1>
                <p className="text-muted-foreground mt-1 text-[13px]">{summary}</p>
            </div>
            {actions ? <div className="flex w-fit shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
        </header>
    );
}

/** The layer card of DESIGN.md: an outer box with a title row and an inset well. */
export function U03Card({
    title,
    description,
    actions,
    children,
    flush,
}: {
    title?: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
    flush?: boolean;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            {title ? (
                <div className="flex flex-wrap items-start justify-between gap-4 px-2 py-1">
                    <div>
                        <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                        {description ? (
                            <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                        ) : null}
                    </div>
                    {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
                </div>
            ) : null}
            <div className={cn('bg-background rounded-lg border shadow-sm', flush ? '' : 'p-4')}>{children}</div>
        </section>
    );
}

/** The card of a project in the project list. */
export function U03ProjectTile({
    project,
}: {
    project: {
        uuid: string;
        name: string;
        description: string;
        environmentCount: number;
        resourceCount: number;
        iconUrl: string | null;
        settingsHref: string | null;
        addResourceHref: string | null;
    };
}) {
    return (
        <article className="bg-card group hover:border-foreground/20 relative flex min-h-28 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md">
            <Link
                href={`/project/${project.uuid}`}
                aria-label={`Open ${project.name}`}
                className="absolute inset-0 rounded-xl"
            />
            <div className="flex items-start gap-3">
                <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border">
                    {project.iconUrl ? (
                        <img src={project.iconUrl} alt="" className="size-full object-cover" />
                    ) : (
                        <FolderKanban aria-hidden="true" className="size-4" />
                    )}
                </span>
                <div className="min-w-0 flex-1 self-center">
                    <h2 className="truncate text-[13px] leading-4 font-semibold">{project.name}</h2>
                    {project.description ? (
                        <p className="text-muted-foreground mt-0.5 truncate text-[11px]">{project.description}</p>
                    ) : null}
                </div>
            </div>
            <div className="mt-auto flex items-center justify-between gap-3 border-t pt-2.5">
                <p className="text-muted-foreground min-w-0 truncate text-[11px]">
                    <b>{project.environmentCount}</b> {project.environmentCount === 1 ? 'environment' : 'environments'}
                    <span aria-hidden="true"> · </span>
                    <b>{project.resourceCount}</b> {project.resourceCount === 1 ? 'resource' : 'resources'}
                </p>
                <div className="relative z-10 flex shrink-0 items-center gap-0.5">
                    {project.addResourceHref ? (
                        <IconLink href={project.addResourceHref} label={`Add resource to ${project.name}`}>
                            <Plus aria-hidden="true" className="size-3.5" />
                        </IconLink>
                    ) : null}
                    {project.settingsHref ? (
                        <IconLink href={project.settingsHref} label={`Open settings for ${project.name}`}>
                            <Settings aria-hidden="true" className="size-3.5" />
                        </IconLink>
                    ) : null}
                </div>
            </div>
        </article>
    );
}

function IconLink({ href, label, children }: { href: string; label: string; children: ReactNode }) {
    return (
        <Link
            href={href}
            aria-label={label}
            title={label
                .replace(/^Open settings for /, 'Project settings')
                .replace(/^Add resource to /, 'Add resource')}
            className="text-muted-foreground hover:text-foreground flex size-7 items-center justify-center rounded-md transition-colors hover:bg-accent"
        >
            {children}
        </Link>
    );
}

/** A form field with its label and error. */
export function U03Field({
    name,
    label,
    error,
    hint,
    ...props
}: Omit<InputHTMLAttributes<HTMLInputElement>, 'defaultValue' | 'className' | 'value'> & {
    name: string;
    label: string;
    error?: string;
    hint?: string;
    defaultValue?: string;
    value?: string;
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={name}>{label}</Label>
            <Input id={name} name={name} aria-invalid={error ? true : undefined} {...props} />
            {hint ? <p className="text-muted-foreground text-[11px]">{hint}</p> : null}
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}

/** The two-step delete dialog that names the record before it deletes it. */
export function U03DeleteDialog({
    open,
    onOpenChange,
    trigger,
    title,
    description,
    nameLabel,
    recordName,
    action,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    trigger: ReactNode;
    title: string;
    description: ReactNode;
    nameLabel: string;
    recordName: string;
    action: string;
}) {
    return (
        <>
            {trigger}
            <Dialog open={open} onOpenChange={onOpenChange}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{title}</DialogTitle>
                        <DialogDescription>{description}</DialogDescription>
                    </DialogHeader>
                    <Form action={action} method="post" className="flex flex-col gap-4">
                        {({ processing }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="confirm-name">{nameLabel}</Label>
                                    <Input
                                        id="confirm-name"
                                        name="confirm_name"
                                        placeholder={recordName}
                                        autoComplete="off"
                                    />
                                </div>
                                <DialogFooter>
                                    <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" variant="destructive" disabled={processing}>
                                        Permanently Delete
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </>
    );
}

/** The tile of an environment in the project page. */
export function U03EnvironmentTile({
    environment,
}: {
    environment: {
        name: string;
        description: string;
        resourceCount: number;
        href: string;
        settingsHref: string | null;
        addResourceHref: string | null;
    };
}) {
    return (
        <article className="bg-card group relative flex min-h-28 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md">
            <Link
                href={environment.href}
                aria-label={`Open ${environment.name}`}
                className="absolute inset-0 rounded-xl"
            />
            <div className="flex items-start gap-3">
                <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                    <Layers aria-hidden="true" className="size-4" />
                </span>
                <div className="min-w-0 flex-1">
                    <h2 className="truncate text-[13px] leading-4 font-semibold">{environment.name}</h2>
                    <p className="text-muted-foreground mt-0.5 truncate text-[11px]">
                        {environment.description || 'Environment'}
                    </p>
                </div>
            </div>
            <div className="mt-auto flex items-center justify-between gap-3 pt-4">
                <p className="text-muted-foreground min-w-0 truncate text-[11px]">
                    {environment.resourceCount} {environment.resourceCount === 1 ? 'resource' : 'resources'}
                </p>
                <div className="relative z-10 flex shrink-0 items-center gap-0.5">
                    {environment.addResourceHref ? (
                        <Link
                            href={environment.addResourceHref}
                            aria-label={`Add resource to ${environment.name}`}
                            title="Add resource"
                            className="text-muted-foreground hover:text-foreground flex size-7 items-center justify-center rounded-md transition-colors hover:bg-accent"
                        >
                            <Plus aria-hidden="true" className="size-3.5" />
                        </Link>
                    ) : null}
                    {environment.settingsHref ? (
                        <Link
                            href={environment.settingsHref}
                            aria-label={`Open settings for ${environment.name}`}
                            title="Environment settings"
                            className="text-muted-foreground hover:text-foreground flex size-7 items-center justify-center rounded-md transition-colors hover:bg-accent"
                        >
                            <Settings aria-hidden="true" className="size-3.5" />
                        </Link>
                    ) : null}
                </div>
            </div>
        </article>
    );
}
