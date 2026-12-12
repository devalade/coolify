import { Link, usePage } from '@inertiajs/react';
import {
    Activity,
    ArrowLeft,
    BarChart3,
    ChevronDown,
    Clock,
    CopyPlus,
    Eye,
    FolderOpen,
    Gauge,
    GitBranch,
    HardDrive,
    HeartPulse,
    KeyRound,
    RotateCcw,
    ScrollText,
    Server as ServerIcon,
    TerminalSquare,
    Settings2,
    ShieldAlert,
    SlidersHorizontal,
    Tag,
    TriangleAlert,
    Webhook,
    Wrench,
} from 'lucide-react';
import { useId, useState, type ReactNode } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { cn } from '@/lib/utils';

import type { ApplicationScreen } from './types';

export type ApplicationSection =
    | 'general'
    | 'advanced'
    | 'source'
    | 'environment-variables'
    | 'storage'
    | 'servers'
    | 'scheduled-tasks'
    | 'webhooks'
    | 'healthcheck'
    | 'resource-limits'
    | 'resource-operations'
    | 'maintenance'
    | 'deployment'
    | 'previews'
    | 'rollback'
    | 'logs'
    | 'terminal'
    | 'files'
    | 'metrics'
    | 'analytics'
    | 'tags'
    | 'vulnerabilities'
    | 'danger';
type SectionKey = ApplicationSection;

/**
 * The frame of an application screen: the name, its status, the server, and the
 * settings sidebar, ported from App\Livewire\Project\Application\Heading and
 * x-application.configuration-sidebar. Only the sections that U-04 ports are
 * listed; the deployment and shared screens arrive with U-05 and later.
 */
export default function ApplicationShell({
    screen,
    active,
    actions,
    children,
}: {
    screen: ApplicationScreen;
    active: SectionKey;
    actions?: ReactNode;
    children: ReactNode;
}) {
    const { shell } = usePage<{ shell: Shell }>().props;
    const { project, environment, application } = screen;
    const base = `/project/${project.uuid}/environment/${environment.uuid}/application/${application.uuid}`;
    const sections: { key: SectionKey; label: string; href: string; icon: typeof Settings2 }[] = [
        { key: 'general', label: 'General', href: base, icon: Settings2 },
        { key: 'advanced', label: 'Advanced', href: `${base}/advanced`, icon: SlidersHorizontal },
    ];
    if (application.buildPack !== 'dockerimage') {
        sections.push({ key: 'source', label: 'Source', href: `${base}/source`, icon: GitBranch });
    }
    sections.push(
        {
            key: 'environment-variables',
            label: 'Environment Variables',
            href: `${base}/environment-variables`,
            icon: KeyRound,
        },
        { key: 'storage', label: 'Persistent Storage', href: `${base}/persistent-storage`, icon: HardDrive },
        { key: 'servers', label: 'Servers', href: `${base}/servers`, icon: ServerIcon },
        { key: 'scheduled-tasks', label: 'Scheduled Tasks', href: `${base}/scheduled-tasks`, icon: Clock },
        { key: 'webhooks', label: 'Webhooks', href: `${base}/webhooks`, icon: Webhook },
    );
    if (application.buildPack !== 'dockercompose') {
        sections.push(
            { key: 'healthcheck', label: 'Healthcheck', href: `${base}/healthcheck`, icon: HeartPulse },
            { key: 'resource-limits', label: 'Resource Limits', href: `${base}/resource-limits`, icon: Gauge },
        );
    }
    sections.push(
        {
            key: 'resource-operations',
            label: 'Resource Operations',
            href: `${base}/resource-operations`,
            icon: CopyPlus,
        },
        { key: 'maintenance', label: 'Maintenance', href: `${base}/maintenance`, icon: Wrench },
        { key: 'deployment', label: 'Deployment Logs', href: `${base}/deployment`, icon: ScrollText },
        { key: 'previews', label: 'Preview Deployments', href: `${base}/preview-deployments`, icon: Eye },
        { key: 'rollback', label: 'Rollback', href: `${base}/rollback`, icon: RotateCcw },
        { key: 'logs', label: 'Logs', href: `${base}/logs`, icon: ScrollText },
        { key: 'terminal', label: 'Terminal', href: `${base}/terminal`, icon: TerminalSquare },
        { key: 'files', label: 'Files', href: `${base}/files`, icon: FolderOpen },
        { key: 'metrics', label: 'Metrics', href: `${base}/metrics`, icon: Activity },
        { key: 'analytics', label: 'Traffic', href: `${base}/analytics`, icon: BarChart3 },
        { key: 'vulnerabilities', label: 'Security', href: `${base}/vulnerabilities`, icon: ShieldAlert },
        { key: 'tags', label: 'Tags', href: `${base}/tags`, icon: Tag },
        { key: 'danger', label: 'Danger Zone', href: `${base}/danger`, icon: TriangleAlert },
    );

    return (
        <AppShell
            shell={shell}
            title={application.name}
            breadcrumb={[
                { label: project.name, href: `/project/${project.uuid}` },
                { label: environment.name, href: `/project/${project.uuid}/environment/${environment.uuid}` },
                { label: application.name, href: base },
            ]}
        >
            <div className="flex min-w-0 flex-col gap-6">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <Link
                            href={`/project/${project.uuid}/environment/${environment.uuid}`}
                            className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-[12px]"
                        >
                            <ArrowLeft aria-hidden="true" className="size-3.5" />
                            {environment.name}
                        </Link>
                        <div className="mt-1 flex min-w-0 flex-wrap items-center gap-2">
                            <h1 className="truncate text-[24px] leading-7 font-semibold tracking-tight">
                                {application.name}
                            </h1>
                            <StatusBadge status={application.status} type={application.statusType} />
                            {application.server ? (
                                <span className="text-muted-foreground inline-flex items-center gap-1 text-[11px]">
                                    <ServerIcon aria-hidden="true" className="size-3" />
                                    {application.server}
                                </span>
                            ) : null}
                        </div>
                        {application.domains.length > 0 ? (
                            <p className="text-muted-foreground mt-1 truncate text-[12px]">
                                {application.domains.join(', ')}
                            </p>
                        ) : null}
                    </div>
                    {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
                </div>

                <div className="grid min-w-0 gap-6 xl:grid-cols-[210px_minmax(0,1fr)]">
                    <nav aria-label="Application sections" className="flex flex-col gap-0.5">
                        {sections.map((section) => {
                            const Icon = section.icon;
                            const isActive = section.key === active;

                            return (
                                <Link
                                    key={section.key}
                                    href={section.href}
                                    aria-current={isActive ? 'page' : undefined}
                                    className={cn(
                                        'hover:bg-accent flex h-8 items-center gap-2.5 rounded-lg px-2 text-[13px] transition-colors',
                                        isActive && 'bg-accent font-medium',
                                    )}
                                >
                                    <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-80" />
                                    <span className="truncate">{section.label}</span>
                                </Link>
                            );
                        })}
                    </nav>
                    <div className="flex min-w-0 flex-col gap-6">{children}</div>
                </div>
            </div>
        </AppShell>
    );
}

export function StatusBadge({ status, type }: { status: string; type: 'success' | 'warning' | 'error' }) {
    return (
        <span className="bg-card text-muted-foreground inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
            <span
                aria-hidden="true"
                className={cn(
                    'size-1.5 shrink-0 rounded-full',
                    type === 'success' && 'bg-success',
                    type === 'warning' && 'bg-warning',
                    type === 'error' && 'bg-error',
                )}
            />
            {status}
        </span>
    );
}

/** The layer card of DESIGN.md: a title row and an inset well. */
export function U04Section({
    title,
    description,
    actions,
    children,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
}) {
    return (
        <section className="bg-card flex flex-col gap-2 rounded-xl border p-1.5 shadow-sm">
            <div className="flex flex-wrap items-start justify-between gap-3 px-2 py-1">
                <div className="min-w-0">
                    <h2 className="text-[13px] leading-5 font-semibold">{title}</h2>
                    {description ? (
                        <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">{description}</p>
                    ) : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </div>
            <div className="bg-background rounded-lg border p-4 shadow-sm">{children}</div>
        </section>
    );
}

export function U04Subsection({ title, children }: { title: string; children: ReactNode }) {
    return (
        <div className="flex flex-col gap-3 border-t py-4 first:border-t-0 first:pt-0">
            <h3 className="text-[12px] font-semibold">{title}</h3>
            {children}
        </div>
    );
}

/** A text input with its label, hint, and error. */
export function U04Field({
    name,
    label,
    defaultValue,
    placeholder,
    hint,
    error,
    required,
    disabled,
    type = 'text',
    autoFocus,
}: {
    name: string;
    label: string;
    defaultValue?: string;
    placeholder?: string;
    hint?: string;
    error?: string;
    required?: boolean;
    disabled?: boolean;
    type?: string;
    autoFocus?: boolean;
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <label htmlFor={name} className="text-[12px] font-medium">
                {label}
            </label>
            <input
                id={name}
                name={name}
                type={type}
                defaultValue={defaultValue}
                placeholder={placeholder}
                required={required}
                disabled={disabled}
                autoFocus={autoFocus}
                aria-invalid={error ? true : undefined}
                autoComplete={type === 'password' ? 'new-password' : 'off'}
                className={cn(
                    'border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs transition-[border-color,box-shadow] outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60',
                )}
            />
            {hint ? <p className="text-muted-foreground text-[11px]">{hint}</p> : null}
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}

export function U04Textarea({
    name,
    label,
    defaultValue,
    placeholder,
    hint,
    error,
    rows = 4,
    disabled,
    readOnly,
    mono,
}: {
    name: string;
    label: string;
    defaultValue?: string;
    placeholder?: string;
    hint?: string;
    error?: string;
    rows?: number;
    disabled?: boolean;
    readOnly?: boolean;
    mono?: boolean;
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <label htmlFor={name} className="text-[12px] font-medium">
                {label}
            </label>
            <textarea
                id={name}
                name={name}
                defaultValue={defaultValue}
                placeholder={placeholder}
                rows={rows}
                disabled={disabled}
                readOnly={readOnly}
                aria-invalid={error ? true : undefined}
                className={cn(
                    'border-input bg-background w-full rounded-lg border px-3 py-2 text-[13px] shadow-xs transition-[border-color,box-shadow] outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60',
                    mono && 'font-mono text-[12px]',
                )}
            />
            {hint ? <p className="text-muted-foreground text-[11px]">{hint}</p> : null}
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}

/**
 * A custom listbox, since DESIGN.md forbids a native <select> on these routes.
 * The value posts through a hidden input, so it works inside an Inertia Form.
 */
export function U04Select({
    name,
    label,
    defaultValue,
    options,
    hint,
    error,
    disabled,
    onChange,
}: {
    name: string;
    label: string;
    defaultValue: string;
    options: { value: string; label: string }[];
    hint?: string;
    error?: string;
    disabled?: boolean;
    onChange?: (value: string) => void;
}) {
    const [value, setValue] = useState(defaultValue);
    const [open, setOpen] = useState(false);
    const listID = useId();
    const selected = options.find((option) => option.value === value) ?? options[0];

    return (
        <div className="flex flex-col gap-1.5">
            <span className="text-[12px] font-medium">{label}</span>
            <input type="hidden" name={name} value={value} />
            <div className="relative">
                <button
                    type="button"
                    aria-label={label}
                    aria-haspopup="listbox"
                    aria-expanded={open}
                    aria-controls={listID}
                    disabled={disabled}
                    onClick={() => setOpen((current) => !current)}
                    className="border-input bg-background flex h-8 w-full items-center justify-between gap-2 rounded-lg border px-3 text-left text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60"
                >
                    <span className="truncate">{selected?.label ?? label}</span>
                    <ChevronDown aria-hidden="true" className="size-3.5 shrink-0 opacity-55" />
                </button>
                {open ? (
                    <div
                        id={listID}
                        role="listbox"
                        aria-label={label}
                        className="bg-popover text-popover-foreground absolute z-50 mt-1 flex w-full flex-col overflow-hidden rounded-[10px] border p-1 shadow-md"
                    >
                        {options.map((option) => (
                            <button
                                key={option.value}
                                type="button"
                                role="option"
                                aria-selected={option.value === value}
                                onClick={() => {
                                    setValue(option.value);
                                    setOpen(false);
                                    onChange?.(option.value);
                                }}
                                className={cn(
                                    'hover:bg-accent flex items-center justify-between rounded-md px-2 py-1.5 text-left text-[13px]',
                                    option.value === value && 'bg-accent',
                                )}
                            >
                                <span className="truncate">{option.label}</span>
                                {option.value === value ? <span aria-hidden="true">✓</span> : null}
                            </button>
                        ))}
                    </div>
                ) : null}
            </div>
            {hint ? <p className="text-muted-foreground text-[11px]">{hint}</p> : null}
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}

/** A boolean as the descriptive two-option listbox that DESIGN.md asks for. */
export function U04Toggle({
    name,
    label,
    defaultValue,
    on = 'Enabled',
    off = 'Disabled',
    hint,
    disabled,
}: {
    name: string;
    label: string;
    defaultValue: boolean;
    on?: string;
    off?: string;
    hint?: string;
    disabled?: boolean;
}) {
    return (
        <U04Select
            name={name}
            label={label}
            defaultValue={defaultValue ? '1' : '0'}
            options={[
                { value: '1', label: on },
                { value: '0', label: off },
            ]}
            hint={hint}
            disabled={disabled}
        />
    );
}
