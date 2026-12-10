import { Form, Link, router } from '@inertiajs/react';
import { Copy, KeyRound, Lock, Pencil, Plus, Search, Trash2 } from 'lucide-react';
import { useMemo, useState } from 'react';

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

import SharedEnvShell, { U09Card } from './parts';
import type { U09Filter, U09Pagination, U09Props, U09Variable } from './types';

type Errors = Record<string, string>;

/** Builds a page URL from the current toolbar state. */
function pageHref(base: string, filter: U09Filter, pagination: U09Pagination, overrides: Record<string, string>): string {
    const params = new URLSearchParams();
    if (filter.search) {
        params.set('search', filter.search);
    }
    if (filter.scope !== 'all') {
        params.set('scope', filter.scope);
    }
    if (filter.filter !== 'all') {
        params.set('filter', filter.filter);
    }
    if (filter.sort !== 'default') {
        params.set('sort', filter.sort);
    }
    if (filter.service) {
        params.set('service', filter.service);
    }
    if (pagination.page > 1) {
        params.set('page', String(pagination.page));
    }
    if (pagination.perPage !== 10) {
        params.set('per_page', String(pagination.perPage));
    }
    for (const [key, value] of Object.entries(overrides)) {
        if (value === '') {
            params.delete(key);
        } else {
            params.set(key, value);
        }
    }
    const query = params.toString();

    return query ? `${base}?${query}` : base;
}

export default function EnvironmentVariables({ shell, screen, form, variables, hardcoded, filter, pagination, secretManager, errors }: U09Props) {
    const base = screen.pageHref;
    const [adding, setAdding] = useState(false);
    const [editing, setEditing] = useState<U09Variable | null>(null);
    const [deleting, setDeleting] = useState<U09Variable | null>(null);
    const [settingsOpen, setSettingsOpen] = useState(false);

    const rows = useMemo(() => [...variables, ...hardcoded], [variables, hardcoded]);
    const addHref = `${base}/add`;
    const updateHref = `${base}/update`;
    const deleteHref = `${base}/delete`;
    const lockHref = `${base}/lock`;
    const bulkHref = `${base}/bulk`;
    const settingsHref = `${base}/settings`;
    const secretHref = `${base}/secret-manager`;
    const scopeChoices = form.supportsPreview ? ['all', 'production', 'preview'] : ['all', 'production'];

    return (
        <SharedEnvShell
            shell={shell}
            screen={screen}
            actions={
                screen.canManage ? (
                    <Button variant="outline" onClick={() => setSettingsOpen(true)}>
                        Settings
                    </Button>
                ) : null
            }
        >
            <U09Card
                title="Environment variables"
                description="Secrets and configuration values this resource receives at build time and at runtime."
                actions={
                    screen.canManage ? (
                        <Link
                            href={form.view === 'dev' ? pageHref(base, filter, pagination, { view: '' }) : pageHref(base, filter, pagination, { view: 'dev' })}
                            className="bg-background hover:bg-accent inline-flex h-8 items-center rounded-lg border px-3 text-[12px] font-medium"
                        >
                            {form.view === 'dev' ? 'Normal view' : 'Developer view'}
                        </Link>
                    ) : null
                }
            >
                {form.view === 'dev' ? (
                    <Form action={`${bulkHref}?view=dev`} method="post" className="flex w-full flex-col gap-4">
                        {({ processing, errors: formErrors }) => (
                            <>
                                <input type="hidden" name="view" value="dev" />
                                <p className="border-border bg-muted/40 rounded-lg border px-3 py-2 text-[11px] leading-5">
                                    Inline comments with a space before <code>#</code> are stripped. Put{' '}
                                    <code># coolify: literal buildtime=false runtime=false</code> directly above a variable to
                                    change its flags.
                                </p>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="variables">Production</Label>
                                    <textarea
                                        id="variables"
                                        name="variables"
                                        rows={12}
                                        defaultValue={form.variables}
                                        disabled={!screen.canSensitive}
                                        className="border-input bg-control w-full rounded-lg border px-3 py-2 font-mono text-[12px] leading-5 outline-none focus-visible:ring-2"
                                    />
                                    {formErrors.variables ? <p className="text-destructive text-[11px]">{formErrors.variables}</p> : null}
                                    {errors?.variables ? <p className="text-destructive text-[11px]">{errors.variables}</p> : null}
                                </div>
                                {form.supportsPreview ? (
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="variablesPreview">Preview deployments</Label>
                                        <textarea
                                            id="variablesPreview"
                                            name="variablesPreview"
                                            rows={12}
                                            defaultValue={form.variablesPreview}
                                            disabled={!screen.canManage}
                                            className="border-input bg-control w-full rounded-lg border px-3 py-2 font-mono text-[12px] leading-5 outline-none focus-visible:ring-2"
                                        />
                                        {formErrors.variablesPreview ? (
                                            <p className="text-destructive text-[11px]">{formErrors.variablesPreview}</p>
                                        ) : null}
                                    </div>
                                ) : null}
                                <div className="flex justify-end">
                                    <Button type="submit" disabled={processing || !screen.canManage}>
                                        Save changes
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                ) : (
                    <>
                        <form
                            action={base}
                            method="get"
                            className="flex w-full flex-wrap items-end gap-2"
                            onSubmit={(event) => {
                                event.preventDefault();
                                const data = new FormData(event.currentTarget);
                                const params = new URLSearchParams();
                                for (const [key, value] of data.entries()) {
                                    if (typeof value === 'string' && value !== '' && value !== 'all' && value !== 'default') {
                                        params.set(key, value);
                                    }
                                }
                                const query = params.toString();
                                router.get(query ? `${base}?${query}` : base, {}, { preserveState: false });
                            }}
                        >
                            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                                <Label htmlFor="search">Search environment variables</Label>
                                <div className="relative">
                                    <Search aria-hidden="true" className="text-muted-foreground absolute top-2 left-2.5 size-3.5" />
                                    <Input
                                        id="search"
                                        name="search"
                                        defaultValue={filter.search}
                                        placeholder="Search environment variables"
                                        className="pl-8"
                                        onChange={(event) => {
                                            const form = event.currentTarget.form;
                                            if (form) {
                                                window.setTimeout(() => form.requestSubmit(), 250);
                                            }
                                        }}
                                    />
                                </div>
                            </div>
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="scope">Scope</Label>
                                <select
                                    id="scope"
                                    name="scope"
                                    defaultValue={filter.scope}
                                    className="border-input bg-control h-8 rounded-lg border px-2.5 text-[13px] outline-none focus-visible:ring-2"
                                >
                                    {scopeChoices.map((scope) => (
                                        <option key={scope} value={scope}>
                                            {scope === 'all' ? 'All environments' : scope === 'production' ? 'Production' : 'Preview'}
                                        </option>
                                    ))}
                                </select>
                            </div>
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="filter">Type</Label>
                                <select
                                    id="filter"
                                    name="filter"
                                    defaultValue={filter.filter}
                                    className="border-input bg-control h-8 rounded-lg border px-2.5 text-[13px] outline-none focus-visible:ring-2"
                                >
                                    {[
                                        ['all', 'All'],
                                        ['managed', 'Managed'],
                                        ['user', 'User-defined'],
                                        ['buildtime', 'Buildtime'],
                                        ['runtime', 'Runtime'],
                                        ['multiline', 'Multiline'],
                                        ['literal', 'Literal'],
                                    ].map(([value, label]) => (
                                        <option key={value} value={value}>
                                            {label}
                                        </option>
                                    ))}
                                </select>
                            </div>
                            <div className="flex flex-col gap-1.5">
                                <Label htmlFor="sort">Order</Label>
                                <select
                                    id="sort"
                                    name="sort"
                                    defaultValue={filter.sort}
                                    className="border-input bg-control h-8 rounded-lg border px-2.5 text-[13px] outline-none focus-visible:ring-2"
                                >
                                    <option value="default">Default order</option>
                                    <option value="name_asc">Name A-Z</option>
                                    <option value="name_desc">Name Z-A</option>
                                </select>
                            </div>
                            {filter.services.length > 0 ? (
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="service">Service</Label>
                                    <select
                                        id="service"
                                        name="service"
                                        defaultValue={filter.service}
                                        className="border-input bg-control h-8 rounded-lg border px-2.5 text-[13px] outline-none focus-visible:ring-2"
                                    >
                                        <option value="">All services</option>
                                        {filter.services.map((service) => (
                                            <option key={service} value={service}>
                                                {service}
                                            </option>
                                        ))}
                                    </select>
                                </div>
                            ) : null}
                            <Button type="submit" variant="outline">
                                Apply
                            </Button>
                            <Button type="button" variant="ghost" onClick={() => router.get(base, {}, { preserveState: false })}>
                                Clear
                            </Button>
                            {screen.canManage ? (
                                <Button type="button" className="ml-auto" onClick={() => setAdding(true)}>
                                    <Plus aria-hidden="true" className="size-3.5" />
                                    Add
                                </Button>
                            ) : null}
                        </form>

                        {rows.length === 0 ? (
                            <div className="rounded-lg border border-dashed px-4 py-10 text-center">
                                <p className="text-[13px] font-medium">No environment variables</p>
                                <p className="text-muted-foreground mt-1 text-[11px]">
                                    {filter.search || filter.filter !== 'all'
                                        ? 'No variables match the search and filters.'
                                        : 'Add the first variable with the Add button above.'}
                                </p>
                            </div>
                        ) : (
                            <div className="w-full overflow-x-auto">
                                <table className="w-full min-w-[720px] border-collapse text-[13px]">
                                    <thead>
                                        <tr className="text-muted-foreground border-b text-left text-[11px] font-medium uppercase tracking-wide">
                                            <th className="px-2 py-2">Name</th>
                                            <th className="px-2 py-2 text-center">Scope</th>
                                            <th className="px-2 py-2 text-center">Literal</th>
                                            <th className="px-2 py-2 text-center">Multiline</th>
                                            <th className="px-2 py-2 text-center">Buildtime</th>
                                            <th className="px-2 py-2 text-center">Runtime</th>
                                            <th className="px-2 py-2 text-right">Actions</th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {rows.map((row) => (
                                            <tr
                                                key={row.id}
                                                data-env-key={row.key}
                                                className="hover:bg-accent/40 border-b last:border-b-0"
                                            >
                                                <td className="max-w-[280px] px-2 py-2">
                                                    <div className="flex min-w-0 items-center gap-1.5">
                                                        {row.isShownOnce ? <Lock aria-hidden="true" className="text-muted-foreground size-3.5 shrink-0" /> : null}
                                                        <span className="truncate font-mono text-[12px]" title={row.key}>
                                                            {row.key}
                                                        </span>
                                                        {row.reallyRequired ? <Badge variant="destructive">Required</Badge> : null}
                                                        {row.usedByCompose ? (
                                                            <Badge variant="secondary" title={row.composeServices.join(', ')}>
                                                                Used by Compose
                                                            </Badge>
                                                        ) : null}
                                                        {row.kind === 'hardcoded' ? <Badge variant="outline">Compose</Badge> : null}
                                                    </div>
                                                    {row.comment ? (
                                                        <p className="text-muted-foreground mt-0.5 truncate text-[11px]">{row.comment}</p>
                                                    ) : null}
                                                </td>
                                                <td className="px-2 py-2 text-center text-[12px]">
                                                    {row.kind === 'managed' ? (row.scope === 'preview' ? 'Preview' : 'Production') : row.service || 'Compose'}
                                                </td>
                                                <td className="px-2 py-2 text-center">{row.isLiteral ? '✓' : '-'}</td>
                                                <td className="px-2 py-2 text-center">{row.isMultiline ? '✓' : '-'}</td>
                                                <td className="px-2 py-2 text-center">{row.isBuildtime ? '✓' : '-'}</td>
                                                <td className="px-2 py-2 text-center">{row.isRuntime ? '✓' : '-'}</td>
                                                <td className="px-2 py-2">
                                                    <div className="flex items-center justify-end gap-0.5">
                                                        {row.kind === 'managed' && !row.isValueHidden && !row.isShownOnce ? (
                                                            <Button
                                                                type="button"
                                                                variant="ghost"
                                                                size="icon"
                                                                aria-label="Copy value"
                                                                onClick={() => {
                                                                    void navigator.clipboard?.writeText(row.value);
                                                                }}
                                                            >
                                                                <Copy aria-hidden="true" className="size-3.5" />
                                                            </Button>
                                                        ) : null}
                                                        {row.kind === 'managed' && screen.canManage ? (
                                                            <Button
                                                                type="button"
                                                                variant="ghost"
                                                                size="icon"
                                                                aria-label="Edit environment variable"
                                                                onClick={() => setEditing(row)}
                                                            >
                                                                <Pencil aria-hidden="true" className="size-3.5" />
                                                            </Button>
                                                        ) : null}
                                                    </div>
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        )}

                        {pagination.total > 0 ? (
                            <div className="flex flex-wrap items-center justify-between gap-2 text-[12px]">
                                <span className="text-muted-foreground">
                                    Showing {pagination.from}-{pagination.to} of {pagination.total}
                                </span>
                                <div className="flex items-center gap-2">
                                    <select
                                        aria-label="Variables per page"
                                        value={String(pagination.perPage)}
                                        onChange={(event) =>
                                            router.get(pageHref(base, filter, pagination, { per_page: event.target.value, page: '' }), {}, { preserveState: false })
                                        }
                                        className="border-input bg-control h-8 rounded-lg border px-2 text-[12px]"
                                    >
                                        {[10, 25, 50, 100].map((size) => (
                                            <option key={size} value={size}>
                                                {size} per page
                                            </option>
                                        ))}
                                    </select>
                                    {pagination.page <= 1 ? (
                                        <span className="bg-background inline-flex h-8 items-center rounded-lg border px-3 text-[12px] opacity-50">
                                            Previous
                                        </span>
                                    ) : (
                                        <Link
                                            href={pageHref(base, filter, pagination, { page: String(pagination.page - 1) })}
                                            className="bg-background hover:bg-accent inline-flex h-8 items-center rounded-lg border px-3 text-[12px] font-medium"
                                        >
                                            Previous
                                        </Link>
                                    )}
                                    {pagination.page >= pagination.lastPage ? (
                                        <span className="bg-background inline-flex h-8 items-center rounded-lg border px-3 text-[12px] opacity-50">
                                            Next
                                        </span>
                                    ) : (
                                        <Link
                                            href={pageHref(base, filter, pagination, { page: String(pagination.page + 1) })}
                                            className="bg-background hover:bg-accent inline-flex h-8 items-center rounded-lg border px-3 text-[12px] font-medium"
                                        >
                                            Next
                                        </Link>
                                    )}
                                </div>
                            </div>
                        ) : null}
                    </>
                )}
            </U09Card>

            <SecretManagerCard base={base} secretManager={secretManager} errors={errors} />

            <Dialog open={settingsOpen} onOpenChange={setSettingsOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Environment variable settings</DialogTitle>
                        <DialogDescription>How the variables are ordered, built, and written to the logs.</DialogDescription>
                    </DialogHeader>
                    <Form
                        action={settingsHref}
                        method="post"
                        onSuccess={() => setSettingsOpen(false)}
                        className="flex flex-col gap-4"
                    >
                        {({ processing }) => (
                            <>
                                {form.showsSorting ? (
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="is_env_sorting_enabled">Environment variable order</Label>
                                        <select
                                            id="is_env_sorting_enabled"
                                            name="is_env_sorting_enabled"
                                            defaultValue={form.sortEnabled ? '1' : '0'}
                                            className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                        >
                                            <option value="0">Creation order</option>
                                            <option value="1">Alphabetical</option>
                                        </select>
                                    </div>
                                ) : (
                                    <input type="hidden" name="is_env_sorting_enabled" value={form.sortEnabled ? '1' : '0'} />
                                )}
                                {form.isApplication ? (
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="use_build_secrets">Build secrets</Label>
                                        <select
                                            id="use_build_secrets"
                                            name="use_build_secrets"
                                            defaultValue={form.buildSecrets ? '1' : '0'}
                                            className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                        >
                                            <option value="0">Standard build arguments</option>
                                            <option value="1">Docker BuildKit secrets</option>
                                        </select>
                                    </div>
                                ) : (
                                    <input type="hidden" name="use_build_secrets" value={form.buildSecrets ? '1' : '0'} />
                                )}
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="include_coolify_default_variables">Include Coolify default variables</Label>
                                    <select
                                        id="include_coolify_default_variables"
                                        name="include_coolify_default_variables"
                                        defaultValue={form.includeDefaults ? '1' : '0'}
                                        className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                    >
                                        <option value="1">Include COOLIFY_* variables</option>
                                        <option value="0">Do not include them</option>
                                    </select>
                                    <p className="text-muted-foreground text-[11px]">
                                        Adds COOLIFY_APP_NAME, COOLIFY_PROJECT_NAME, COOLIFY_ENVIRONMENT_NAME and
                                        COOLIFY_SERVER_IP at runtime. A variable with the same name wins.
                                    </p>
                                </div>
                                {form.hasLogSetting ? (
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="redact_all_env_values_in_logs">Environment values in logs</Label>
                                        <select
                                            id="redact_all_env_values_in_logs"
                                            name="redact_all_env_values_in_logs"
                                            defaultValue={form.redactAllInLogs ? '1' : '0'}
                                            className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                        >
                                            <option value="1">Hide all values</option>
                                            <option value="0">Hide locked values only</option>
                                        </select>
                                    </div>
                                ) : null}
                                <DialogFooter>
                                    <Button type="button" variant="outline" onClick={() => setSettingsOpen(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" disabled={processing}>
                                        Save changes
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>

            <Dialog open={adding} onOpenChange={setAdding}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>New Environment Variable</DialogTitle>
                        <DialogDescription>Add a secret or a configuration value to this resource.</DialogDescription>
                    </DialogHeader>
                    <Form action={addHref} method="post" onSuccess={() => setAdding(false)} className="flex flex-col gap-4">
                        {({ processing, errors: formErrors }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="key">Name</Label>
                                    <Input id="key" name="key" placeholder="NODE_ENV" required />
                                    {formErrors.key ? <p className="text-destructive text-[11px]">{formErrors.key}</p> : null}
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="comment">Comment</Label>
                                    <Input id="comment" name="comment" placeholder="Optional note" maxLength={256} />
                                    {formErrors.comment ? <p className="text-destructive text-[11px]">{formErrors.comment}</p> : null}
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="value">Value</Label>
                                    <Input id="value" name="value" placeholder="production" />
                                    {formErrors.value ? <p className="text-destructive text-[11px]">{formErrors.value}</p> : null}
                                </div>
                                <div className="grid gap-4 sm:grid-cols-2">
                                    {form.isApplication ? (
                                        <>
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="is_multiline">Value type</Label>
                                                <select id="is_multiline" name="is_multiline" defaultValue="0" className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]">
                                                    <option value="0">Single line</option>
                                                    <option value="1">Multiline</option>
                                                </select>
                                            </div>
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="is_literal">Interpolation</Label>
                                                <select id="is_literal" name="is_literal" defaultValue="0" className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]">
                                                    <option value="0">Interpolate $VARIABLES</option>
                                                    <option value="1">Literal (keep $ characters as-is)</option>
                                                </select>
                                            </div>
                                        </>
                                    ) : (
                                        <>
                                            <input type="hidden" name="is_multiline" value="0" />
                                            <input type="hidden" name="is_literal" value="0" />
                                        </>
                                    )}
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="is_buildtime">Build time</Label>
                                        <select id="is_buildtime" name="is_buildtime" defaultValue="1" className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]">
                                            <option value="1">Available during build</option>
                                            <option value="0">Not available during build</option>
                                        </select>
                                    </div>
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="is_runtime">Runtime</Label>
                                        <select id="is_runtime" name="is_runtime" defaultValue="1" className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]">
                                            <option value="1">Available in the container</option>
                                            <option value="0">Not available in the container</option>
                                        </select>
                                    </div>
                                    {form.supportsPreview ? (
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="is_preview">Scope</Label>
                                            <select id="is_preview" name="is_preview" defaultValue="0" className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]">
                                                <option value="0">Production</option>
                                                <option value="1">Preview deployments</option>
                                            </select>
                                        </div>
                                    ) : null}
                                </div>
                                <DialogFooter>
                                    <Button type="button" variant="outline" onClick={() => setAdding(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" disabled={processing}>
                                        Add variable
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>

            <Dialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
                <DialogContent className="sm:max-w-xl">
                    <DialogHeader>
                        <DialogTitle>Edit environment variable</DialogTitle>
                        <DialogDescription>{editing?.key}</DialogDescription>
                    </DialogHeader>
                    {editing ? (
                        <Form
                            key={editing.id}
                            action={updateHref}
                            method="post"
                            onSuccess={() => setEditing(null)}
                            className="flex flex-col gap-4"
                        >
                            {({ processing, errors: formErrors }) => (
                                <>
                                    <input type="hidden" name="id" value={editing.id.replace('environment-', '')} />
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="edit-key">Name</Label>
                                            <Input
                                                id="edit-key"
                                                name="key"
                                                defaultValue={editing.key}
                                                readOnly={!editing.canEditKey}
                                                disabled={!editing.canEditKey}
                                                className="font-mono"
                                            />
                                            {formErrors.key ? <p className="text-destructive text-[11px]">{formErrors.key}</p> : null}
                                        </div>
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="edit-comment">Comment</Label>
                                            <Input id="edit-comment" name="comment" defaultValue={editing.comment} maxLength={256} />
                                        </div>
                                    </div>
                                    {editing.isShownOnce ? (
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="new_locked_value">Value</Label>
                                            <Input
                                                id="new_locked_value"
                                                name="new_locked_value"
                                                type="password"
                                                placeholder="Hidden after locking. Enter a new value to replace it."
                                            />
                                            <p className="text-muted-foreground text-[11px]">
                                                The locked value cannot be shown. Leave this empty to keep it.
                                            </p>
                                        </div>
                                    ) : editing.isValueHidden ? (
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="hidden-value">Value</Label>
                                            <Input id="hidden-value" disabled defaultValue="Hidden (only admins can view)" />
                                        </div>
                                    ) : (
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="edit-value">Value</Label>
                                            {editing.isMultiline ? (
                                                <textarea
                                                    id="edit-value"
                                                    name="value"
                                                    rows={6}
                                                    defaultValue={editing.value}
                                                    className="border-input bg-control w-full rounded-lg border px-3 py-2 font-mono text-[12px] leading-5"
                                                />
                                            ) : (
                                                <Input id="edit-value" name="value" defaultValue={editing.value} className="font-mono" />
                                            )}
                                            {formErrors.value ? <p className="text-destructive text-[11px]">{formErrors.value}</p> : null}
                                            {editing.isShared ? (
                                                <p className="text-muted-foreground text-[11px]">
                                                    This value references a shared variable, so the stored reference is edited here.
                                                </p>
                                            ) : null}
                                        </div>
                                    )}
                                    {editing.usedByCompose ? (
                                        <div className="border-border bg-muted/40 rounded-lg border px-3 py-2 text-[12px]">
                                            Used by: {editing.composeServices.join(', ')}.
                                            {editing.composeDefault ? (
                                                <>
                                                    {' '}
                                                    Compose default: <span className="font-mono">{editing.composeDefault}</span>.
                                                </>
                                            ) : null}
                                        </div>
                                    ) : null}
                                    {!editing.isMagic ? (
                                        <div className="grid gap-4 border-t pt-4 sm:grid-cols-2">
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="edit-is_multiline">Value type</Label>
                                                <select
                                                    id="edit-is_multiline"
                                                    name="is_multiline"
                                                    defaultValue={editing.isMultiline ? '1' : '0'}
                                                    className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                                >
                                                    <option value="0">Single line</option>
                                                    <option value="1">Multiline</option>
                                                </select>
                                            </div>
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="edit-is_literal">Interpolation</Label>
                                                <select
                                                    id="edit-is_literal"
                                                    name="is_literal"
                                                    defaultValue={editing.isLiteral ? '1' : '0'}
                                                    className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                                >
                                                    <option value="0">Interpolate $VARIABLES</option>
                                                    <option value="1">Literal (keep $ characters as-is)</option>
                                                </select>
                                            </div>
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="edit-is_buildtime">Build time</Label>
                                                <select
                                                    id="edit-is_buildtime"
                                                    name="is_buildtime"
                                                    defaultValue={editing.isBuildtime ? '1' : '0'}
                                                    className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                                >
                                                    <option value="1">Available during build</option>
                                                    <option value="0">Not available during build</option>
                                                </select>
                                            </div>
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="edit-is_runtime">Runtime</Label>
                                                <select
                                                    id="edit-is_runtime"
                                                    name="is_runtime"
                                                    defaultValue={editing.isRuntime ? '1' : '0'}
                                                    className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                                >
                                                    <option value="1">Available in the container</option>
                                                    <option value="0">Not available in the container</option>
                                                </select>
                                            </div>
                                            <div className="flex flex-col gap-1.5">
                                                <Label htmlFor="edit-is_required">Required</Label>
                                                <select
                                                    id="edit-is_required"
                                                    name="is_required"
                                                    defaultValue={editing.isRequired ? '1' : '0'}
                                                    className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                                >
                                                    <option value="0">Optional</option>
                                                    <option value="1">Required, must have a value</option>
                                                </select>
                                            </div>
                                        </div>
                                    ) : (
                                        <>
                                            <input type="hidden" name="is_multiline" value={editing.isMultiline ? '1' : '0'} />
                                            <input type="hidden" name="is_literal" value={editing.isLiteral ? '1' : '0'} />
                                            <input type="hidden" name="is_buildtime" value={editing.isBuildtime ? '1' : '0'} />
                                            <input type="hidden" name="is_runtime" value={editing.isRuntime ? '1' : '0'} />
                                            <input type="hidden" name="is_required" value={editing.isRequired ? '1' : '0'} />
                                        </>
                                    )}
                                    <DialogFooter className="justify-between">
                                        <div className="flex gap-2">
                                            {editing.canDelete ? (
                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    onClick={() => {
                                                        setDeleting(editing);
                                                        setEditing(null);
                                                    }}
                                                >
                                                    <Trash2 aria-hidden="true" className="size-3.5" />
                                                    Delete
                                                </Button>
                                            ) : null}
                                            {!editing.isShownOnce && editing.kind === 'managed' ? (
                                                <Button
                                                    type="button"
                                                    variant="outline"
                                                    onClick={() => {
                                                        router.post(lockHref, { id: editing.id.replace('environment-', '') }, { preserveScroll: true });
                                                        setEditing(null);
                                                    }}
                                                >
                                                    <Lock aria-hidden="true" className="size-3.5" />
                                                    Lock
                                                </Button>
                                            ) : null}
                                        </div>
                                        <div className="flex gap-2">
                                            <Button type="button" variant="outline" onClick={() => setEditing(null)}>
                                                Cancel
                                            </Button>
                                            <Button type="submit" disabled={processing}>
                                                Update variable
                                            </Button>
                                        </div>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    ) : null}
                </DialogContent>
            </Dialog>

            <Dialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm Environment Variable Deletion?</DialogTitle>
                        <DialogDescription>The selected environment variable will be permanently deleted.</DialogDescription>
                    </DialogHeader>
                    {deleting ? (
                        <Form action={deleteHref} method="post" onSuccess={() => setDeleting(null)} className="flex flex-col gap-4">
                            {({ processing, errors: formErrors }) => (
                                <>
                                    <input type="hidden" name="id" value={deleting.id.replace('environment-', '')} />
                                    <div className="flex flex-col gap-1.5">
                                        <Label htmlFor="confirm">Environment Variable Name</Label>
                                        <Input id="confirm" name="confirm" placeholder={deleting.key} className="font-mono" />
                                        {formErrors.confirm ? <p className="text-destructive text-[11px]">{formErrors.confirm}</p> : null}
                                    </div>
                                    <DialogFooter>
                                        <Button type="button" variant="outline" onClick={() => setDeleting(null)}>
                                            Cancel
                                        </Button>
                                        <Button type="submit" variant="destructive" disabled={processing}>
                                            Permanently Delete
                                        </Button>
                                    </DialogFooter>
                                </>
                            )}
                        </Form>
                    ) : null}
                </DialogContent>
            </Dialog>
        </SharedEnvShell>
    );
}

/** The secret manager source card: link, settings, key browsing, and import. */
function SecretManagerCard({
    base,
    secretManager,
    errors,
}: {
    base: string;
    secretManager: U09Props['secretManager'];
    errors?: Errors;
}) {
    const [selectedToken, setSelectedToken] = useState(secretManager.link?.tokenUuid ?? '');
    const [keySearch, setKeySearch] = useState('');
    const provider = secretManager.tokens.find((token) => token.uuid === selectedToken)?.provider ?? secretManager.link?.provider ?? '';

    const filteredKeys = secretManager.keys.filter((key) => key.toLowerCase().includes(keySearch.trim().toLowerCase()));

    return (
        <U09Card
            title="Secret manager"
            description="Reference remote secrets in your environment variables with {{vault.KEY}}. Values are fetched at deployment time and are never stored in the Coolify database."
        >
            {!secretManager.link && secretManager.tokens.length === 0 ? (
                <div className="px-1 py-3 text-center">
                    <KeyRound aria-hidden="true" className="text-muted-foreground mx-auto size-5" />
                    <p className="mt-2 text-[13px] font-medium">
                        {secretManager.canViewTokens ? 'No secret manager tokens' : 'No secret manager source'}
                    </p>
                    <p className="text-muted-foreground mt-1 text-[11px]">
                        {secretManager.canViewTokens
                            ? 'Add a Doppler, Infisical, or HashiCorp Vault token first.'
                            : 'This resource does not use a secret manager.'}
                    </p>
                    {secretManager.canViewTokens ? (
                        <Link href="/security/integration-tokens" className="text-[12px] font-medium underline-offset-2 hover:underline">
                            Integration tokens
                        </Link>
                    ) : null}
                </div>
            ) : (
                <div className="flex w-full flex-col gap-4">
                    {!secretManager.canUpdate ? (
                        secretManager.link ? (
                            <p className="text-[12px]">
                                <span className="font-medium">{secretManager.link.providerName}</span>{' '}
                                <span className="text-muted-foreground">
                                    {secretManager.link.tokenName} · {secretManager.link.summary}
                                </span>
                            </p>
                        ) : (
                            <p className="text-muted-foreground text-[12px]">This resource does not use a secret manager.</p>
                        )
                    ) : null}
                    {secretManager.canUpdate ? (
                        <>
                    <div className="flex flex-wrap items-end gap-2">
                        <Form
                            action={`${base}/secret-manager`}
                            method="post"
                            onSuccess={() => setKeySearch('')}
                            className="flex items-end gap-2"
                        >
                            {({ processing }) => (
                                <>
                                    <div className="flex min-w-[240px] flex-col gap-1.5">
                                        <Label htmlFor="integration_token_uuid">Integration token</Label>
                                        <select
                                            id="integration_token_uuid"
                                            name="integration_token_uuid"
                                            value={selectedToken}
                                            onChange={(event) => setSelectedToken(event.target.value)}
                                            className="border-input bg-control h-9 rounded-lg border px-2.5 text-[13px]"
                                        >
                                            <option value="">Select a secret manager token</option>
                                            {secretManager.tokens.map((token) => (
                                                <option key={token.uuid} value={token.uuid}>
                                                    {token.name} ({token.providerName})
                                                </option>
                                            ))}
                                        </select>
                                        {errors?.integration_token_uuid ? (
                                            <p className="text-destructive text-[11px]">{errors.integration_token_uuid}</p>
                                        ) : null}
                                    </div>
                                    <Button type="submit" disabled={processing || selectedToken === ''}>
                                        Save source
                                    </Button>
                                </>
                            )}
                        </Form>
                        {secretManager.link ? (
                            <Form action={`${base}/secret-manager/remove`} method="post">
                                {({ processing }) => (
                                    <Button type="submit" variant="outline" disabled={processing}>
                                        Remove
                                    </Button>
                                )}
                            </Form>
                        ) : null}
                    </div>

                    {secretManager.link ? (
                        <>
                            <p className="text-[12px]">
                                <span className="font-medium">{secretManager.link.providerName}</span>{' '}
                                <span className="text-muted-foreground">
                                    {secretManager.link.tokenName} · {secretManager.link.summary}
                                </span>
                            </p>

                            <Form action={`${base}/secret-manager/settings`} method="post" className="flex flex-col gap-4">
                                {({ processing, errors: formErrors }) => (
                                    <>
                                        {provider === 'doppler' && secretManager.dopplerTokenType === 'service_account' ? (
                                            <div className="grid gap-4 sm:grid-cols-2">
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_project">Project</Label>
                                                    <Input id="settings_project" name="settings_project" defaultValue={secretManager.link?.settings['project'] ?? ''} />
                                                    {formErrors.settings_project ? (
                                                        <p className="text-destructive text-[11px]">{formErrors.settings_project}</p>
                                                    ) : null}
                                                </div>
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_config">Config</Label>
                                                    <Input id="settings_config" name="settings_config" defaultValue={secretManager.link?.settings['config'] ?? ''} placeholder="prd" />
                                                    {formErrors.settings_config ? (
                                                        <p className="text-destructive text-[11px]">{formErrors.settings_config}</p>
                                                    ) : null}
                                                </div>
                                            </div>
                                        ) : null}
                                        {provider === 'doppler' && secretManager.dopplerTokenType !== 'service_account' ? (
                                            <p className="text-muted-foreground text-[12px]">Project and config are fixed by this service token.</p>
                                        ) : null}
                                        {provider === 'infisical' ? (
                                            <div className="grid gap-4 sm:grid-cols-3">
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_project_id">Project ID</Label>
                                                    <Input id="settings_project_id" name="settings_project_id" defaultValue={secretManager.link?.settings['project_id'] ?? ''} />
                                                </div>
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_environment">Environment slug</Label>
                                                    <Input id="settings_environment" name="settings_environment" defaultValue={secretManager.link?.settings['environment'] ?? ''} placeholder="prod" />
                                                </div>
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_secret_path">Secret path</Label>
                                                    <Input id="settings_secret_path" name="settings_secret_path" defaultValue={secretManager.link?.settings['secret_path'] ?? ''} placeholder="/" />
                                                </div>
                                            </div>
                                        ) : null}
                                        {provider === 'vault' ? (
                                            <div className="grid gap-4 sm:grid-cols-2">
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_mount">KV v2 mount</Label>
                                                    <Input id="settings_mount" name="settings_mount" defaultValue={secretManager.link?.settings['mount'] ?? ''} placeholder="secret" />
                                                </div>
                                                <div className="flex flex-col gap-1.5">
                                                    <Label htmlFor="settings_path">Secret path</Label>
                                                    <Input id="settings_path" name="settings_path" defaultValue={secretManager.link?.settings['path'] ?? ''} placeholder="my-app/production" />
                                                </div>
                                            </div>
                                        ) : null}
                                        {provider !== 'doppler' || secretManager.dopplerTokenType === 'service_account' ? (
                                            <div className="flex justify-end">
                                                <Button type="submit" variant="outline" disabled={processing}>
                                                    Save settings
                                                </Button>
                                            </div>
                                        ) : null}
                                    </>
                                )}
                            </Form>

                            <div className="flex flex-wrap items-center gap-2">
                                <Form action={`${base}/secret-manager/keys`} method="post">
                                    {({ processing }) => (
                                        <Button type="submit" variant="outline" disabled={processing}>
                                            {secretManager.keysLoaded ? 'Reload keys' : 'Browse keys'}
                                        </Button>
                                    )}
                                </Form>
                                {secretManager.keysLoaded ? (
                                    <Form action={`${base}/secret-manager/import`} method="post">
                                        {({ processing }) => (
                                            <Button type="submit" disabled={processing}>
                                                Import all keys
                                            </Button>
                                        )}
                                    </Form>
                                ) : null}
                            </div>

                            {secretManager.keysLoaded ? (
                                secretManager.keys.length === 0 ? (
                                    <p className="text-muted-foreground text-[12px]">No secrets found at this source.</p>
                                ) : (
                                    <div className="flex flex-col gap-3">
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="secret-key-search">Search keys</Label>
                                            <Input
                                                id="secret-key-search"
                                                value={keySearch}
                                                onChange={(event) => setKeySearch(event.target.value)}
                                                placeholder="Filter key names"
                                            />
                                        </div>
                                        <div className="divide-y rounded-lg border">
                                            {filteredKeys.map((key) => (
                                                <div key={key} className="flex items-center justify-between gap-3 px-3 py-2">
                                                    <div className="flex min-w-0 flex-col">
                                                        <span className="truncate font-mono text-[12px]">{key}</span>
                                                        <span className="text-muted-foreground truncate font-mono text-[11px]">
                                                            {`{{vault.${key}}}`}
                                                        </span>
                                                    </div>
                                                    {secretManager.invalidKeys.includes(key) ? (
                                                        <span className="text-muted-foreground shrink-0 text-[11px]">
                                                            Not a valid variable name
                                                        </span>
                                                    ) : (
                                                        <Form action={`${base}/secret-manager/reference`} method="post">
                                                            {({ processing }) => (
                                                                <>
                                                                    <input type="hidden" name="key" value={key} />
                                                                    <Button type="submit" variant="outline" size="sm" disabled={processing}>
                                                                        Add as variable
                                                                    </Button>
                                                                </>
                                                            )}
                                                        </Form>
                                                    )}
                                                </div>
                                            ))}
                                            {filteredKeys.length === 0 ? (
                                                <p className="text-muted-foreground px-3 py-2 text-[12px]">No keys match the search.</p>
                                            ) : null}
                                        </div>
                                    </div>
                                )
                            ) : null}
                        </>
                    ) : null}
                        </>
                    ) : null}
                </div>
            )}
        </U09Card>
    );
}
