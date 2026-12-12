import { Link } from '@inertiajs/react';
import { useState } from 'react';

import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

import type { U06Field, U06InitScript } from './types';

/** A settings card: an outer box with a title row and an inset well. */
export function U06Card({
    title,
    description,
    actions,
    children,
}: {
    title: string;
    description?: string;
    actions?: React.ReactNode;
    children: React.ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div>
                    <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                    {description ? (
                        <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                    ) : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background flex flex-col gap-4 rounded-lg border p-4 shadow-sm">{children}</div>
        </section>
    );
}

/** One labelled input of a database form, with its hint and its error. */
export function U06FieldInput({ field, error }: { field: U06Field; error?: string }) {
    const describedBy = field.hint ? `${field.name}-hint` : undefined;

    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={field.name}>{field.label}</Label>
            {field.type === 'textarea' ? (
                <textarea
                    id={field.name}
                    name={field.name}
                    defaultValue={field.value}
                    placeholder={field.placeholder}
                    readOnly={field.readOnly}
                    rows={10}
                    aria-describedby={describedBy}
                    aria-invalid={error ? true : undefined}
                    className={cn(
                        'border-input bg-control placeholder:text-muted-foreground focus-visible:ring-ring w-full rounded-lg border px-3 py-2 font-mono text-[12px] leading-5 outline-none focus-visible:ring-2',
                        field.readOnly && 'opacity-60',
                    )}
                />
            ) : (
                <Input
                    id={field.name}
                    name={field.name}
                    type={field.type}
                    defaultValue={field.value}
                    placeholder={field.placeholder}
                    readOnly={field.readOnly}
                    aria-describedby={describedBy}
                    aria-invalid={error ? true : undefined}
                />
            )}
            {field.hint ? (
                <p id={describedBy} className="text-muted-foreground text-[11px]">
                    {field.hint}
                </p>
            ) : null}
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}

/** A labelled select of the access and log drain rows. */
export function U06Select({
    name,
    label,
    value,
    hint,
    disabled,
    options,
}: {
    name: string;
    label: string;
    value: string;
    hint?: string;
    disabled?: boolean;
    options: { value: string; label: string }[];
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={name}>{label}</Label>
            <select
                id={name}
                name={name}
                defaultValue={value}
                disabled={disabled}
                className="border-input bg-control h-8 rounded-lg border px-2.5 text-[13px] outline-none focus-visible:ring-2 disabled:opacity-60"
            >
                {options.map((option) => (
                    <option key={option.value} value={option.value}>
                        {option.label}
                    </option>
                ))}
            </select>
            {hint ? <p className="text-muted-foreground text-[11px]">{hint}</p> : null}
        </div>
    );
}

/** The editor of the PostgreSQL initialization scripts. It posts one JSON field. */
export function U06InitScripts({ scripts, canUpdate }: { scripts: U06InitScript[]; canUpdate: boolean }) {
    const [entries, setEntries] = useState<U06InitScript[]>(scripts);

    const update = (index: number, key: keyof U06InitScript, value: string) => {
        setEntries((current) =>
            current.map((entry, position) => (position === index ? { ...entry, [key]: value } : entry)),
        );
    };

    return (
        <div className="flex flex-col gap-3">
            <input type="hidden" name="init_scripts" value={JSON.stringify(entries)} readOnly />
            {entries.length === 0 ? (
                <p className="text-muted-foreground text-[12px]">
                    Add a SQL file to run during the first PostgreSQL initialization.
                </p>
            ) : null}
            {entries.map((entry, index) => (
                <div key={index} className="flex flex-col gap-2 rounded-lg border p-3">
                    <div className="flex items-end gap-2">
                        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                            <Label htmlFor={`init-script-${index}`}>File name</Label>
                            <Input
                                id={`init-script-${index}`}
                                value={entry.filename}
                                readOnly={!canUpdate}
                                onChange={(event) => update(index, 'filename', event.target.value)}
                            />
                        </div>
                        {canUpdate ? (
                            <button
                                type="button"
                                onClick={() =>
                                    setEntries((current) => current.filter((_, position) => position !== index))
                                }
                                className="text-destructive h-8 rounded-lg px-2.5 text-[12px] font-medium transition-colors hover:bg-accent"
                            >
                                Remove
                            </button>
                        ) : null}
                    </div>
                    <textarea
                        aria-label={`Content of ${entry.filename || 'the script'}`}
                        value={entry.content}
                        readOnly={!canUpdate}
                        onChange={(event) => update(index, 'content', event.target.value)}
                        rows={6}
                        className="border-input bg-control w-full rounded-lg border px-3 py-2 font-mono text-[12px] leading-5 outline-none focus-visible:ring-2"
                    />
                </div>
            ))}
            {canUpdate ? (
                <button
                    type="button"
                    onClick={() => setEntries((current) => [...current, { filename: '', content: '' }])}
                    className="h-8 w-fit rounded-lg border px-3 text-[12px] font-medium transition-colors hover:bg-accent"
                >
                    Add script
                </button>
            ) : null}
        </div>
    );
}

const u06NoBackups = ['standalone-redis', 'standalone-keydb', 'standalone-dragonfly'];

/** The settings sidebar of every database screen. */
export type DatabaseSection =
    | 'general'
    | 'backups'
    | 'storage'
    | 'environment-variables'
    | 'logs'
    | 'terminal'
    | 'files'
    | 'metrics'
    | 'servers'
    | 'webhooks'
    | 'resource-limits'
    | 'resource-operations'
    | 'tags'
    | 'vulnerabilities'
    | 'danger';

export function DatabaseNav({ base, type, active }: { base: string; type: string; active: DatabaseSection }) {
    const items: { key: typeof active; label: string; href: string }[] = [
        { key: 'general', label: 'General', href: base },
    ];
    if (!u06NoBackups.includes(type)) {
        items.push({ key: 'backups', label: 'Backups', href: `${base}/backups` });
    }
    items.push({ key: 'storage', label: 'Persistent Storage', href: `${base}/persistent-storage` });
    items.push({ key: 'environment-variables', label: 'Environment Variables', href: `${base}/environment-variables` });
    items.push({ key: 'logs', label: 'Logs', href: `${base}/logs` });
    items.push({ key: 'terminal', label: 'Terminal', href: `${base}/terminal` });
    items.push({ key: 'files', label: 'Files', href: `${base}/files` });
    items.push({ key: 'metrics', label: 'Metrics', href: `${base}/metrics` });
    items.push(
        { key: 'servers', label: 'Servers', href: `${base}/servers` },
        { key: 'webhooks', label: 'Webhooks', href: `${base}/webhooks` },
        { key: 'resource-limits', label: 'Resource Limits', href: `${base}/resource-limits` },
        { key: 'resource-operations', label: 'Resource Operations', href: `${base}/resource-operations` },
        { key: 'vulnerabilities', label: 'Security', href: `${base}/vulnerabilities` },
        { key: 'tags', label: 'Tags', href: `${base}/tags` },
        { key: 'danger', label: 'Danger Zone', href: `${base}/danger` },
    );

    return (
        <nav aria-label="Database settings" className="flex flex-col gap-0.5">
            {items.map((item) => (
                <Link
                    key={item.key}
                    href={item.href}
                    aria-current={item.key === active ? 'page' : undefined}
                    className={cn(
                        'flex h-8 items-center rounded-lg px-2 text-[13px] transition-colors hover:bg-accent',
                        item.key === active ? 'bg-accent font-medium' : 'text-muted-foreground',
                    )}
                >
                    {item.label}
                </Link>
            ))}
        </nav>
    );
}
