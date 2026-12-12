import { Link } from '@inertiajs/react';
import type { ReactNode } from 'react';

import { SettingsSection } from '@/components/server/ServerShell';
import { Skeleton } from '@/components/ui/skeleton';
import { buttonVariants } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Label } from '@/components/ui/label';
import { Input } from '@/components/ui/input';

import type { CloudProviderInfo } from './types';

/** Shown while the catalog of the provider account loads. */
export function CatalogLoading({ provider, what }: { provider: CloudProviderInfo; what: string }) {
    return (
        <SettingsSection title={`Loading ${provider.label}`} description={`Fetching ${what}.`}>
            <div role="status" aria-label={`Loading ${provider.label} data`} className="grid gap-4 lg:grid-cols-2">
                {Array.from({ length: 6 }, (_, index) => (
                    <div key={index} className="flex flex-col gap-2">
                        <Skeleton className="h-3 w-24" />
                        <Skeleton className="h-9 w-full" />
                    </div>
                ))}
            </div>
        </SettingsSection>
    );
}

/** Shown when the token cannot read the provider account. */
export function CatalogError({ provider, message }: { provider: CloudProviderInfo; message: string }) {
    return (
        <SettingsSection
            title={`Unable to load ${provider.label}`}
            description="The selected token could not access the provider API."
        >
            <div role="alert" className="border-destructive/30 bg-destructive/5 rounded-lg border px-3 py-2">
                <p className="text-[12px] font-medium">Provider request failed</p>
                <pre className="mt-1.5 text-[11px] break-words whitespace-pre-wrap">{message}</pre>
            </div>
            <div className="mt-4">
                <Link href={`/servers/new/${provider.type}`} className={buttonVariants({ variant: 'outline' })}>
                    Select another token
                </Link>
            </div>
        </SettingsSection>
    );
}

export function FieldError({ message }: { message?: string }) {
    return message ? <p className="text-destructive text-xs">{message}</p> : null;
}

export function TextField({
    id,
    label,
    value,
    onChange,
    helper,
    error,
}: {
    id: string;
    label: string;
    value: string;
    onChange: (value: string) => void;
    helper?: string;
    error?: string;
}) {
    return (
        <div className="flex min-w-0 flex-col gap-2">
            <Label htmlFor={id}>{label}</Label>
            <Input id={id} value={value} onChange={(event) => onChange(event.target.value)} />
            {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
            <FieldError message={error} />
        </div>
    );
}

/**
 * A checkbox with an optional help line under it. A row of these must use
 * items-start, or a checkbox without help centres itself against the taller
 * cell next to it.
 */
export function CheckField({
    label,
    checked,
    onChange,
    helper,
}: {
    label: string;
    checked: boolean;
    onChange: (checked: boolean) => void;
    helper?: string;
}) {
    return (
        <div className="flex min-w-0 flex-col gap-1">
            <label className="flex items-center gap-2 text-[13px]">
                <Checkbox checked={checked} onCheckedChange={(next) => onChange(next === true)} />
                {label}
            </label>
            {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
        </div>
    );
}

export function SummaryChips({ items }: { items: string[] }) {
    if (items.length === 0) {
        return null;
    }

    return (
        <div className="mb-4 flex flex-wrap gap-1.5">
            {items.map((item) => (
                <span
                    key={item}
                    className="bg-muted text-muted-foreground rounded-full px-2 py-0.5 text-[10px] font-medium"
                >
                    {item}
                </span>
            ))}
        </div>
    );
}

export function LimitReached({ children }: { children?: ReactNode }) {
    return (
        <p className="bg-warning/10 text-warning border-warning/30 rounded-lg border px-3 py-2 text-[12px]">
            {children ?? 'You have reached the server limit for your subscription.'}
        </p>
    );
}
