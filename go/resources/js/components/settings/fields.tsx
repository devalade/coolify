import type { ReactNode } from 'react';

import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

/** A titled card of the settings pages. */
export function Section({
    title,
    description,
    actions,
    children,
    footer,
}: {
    title: string;
    description?: string;
    actions?: ReactNode;
    children: ReactNode;
    footer?: ReactNode;
}) {
    return (
        <section className="bg-card rounded-xl border">
            <header className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
                <div>
                    <h2 className="text-[13px] font-semibold">{title}</h2>
                    {description ? <p className="text-muted-foreground text-[11px]">{description}</p> : null}
                </div>
                {actions ? <div className="flex items-center gap-2">{actions}</div> : null}
            </header>
            <div className="p-4">{children}</div>
            {footer ? <footer className="flex justify-end gap-2 border-t px-4 py-3">{footer}</footer> : null}
        </section>
    );
}

function Hint({ error, helper }: { error?: string; helper?: string }) {
    return (
        <>
            {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
            {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
        </>
    );
}

export function TextField({
    id,
    label,
    value,
    onChange,
    error,
    helper,
    type = 'text',
    placeholder,
    className,
    autoComplete,
    disabled,
}: {
    id: string;
    label: string;
    value: string;
    onChange: (value: string) => void;
    error?: string;
    helper?: string;
    type?: string;
    placeholder?: string;
    className?: string;
    autoComplete?: string;
    disabled?: boolean;
}) {
    return (
        <div className={cn('grid content-start gap-1.5', className)}>
            <Label htmlFor={id}>{label}</Label>
            <Input
                id={id}
                type={type}
                value={value}
                placeholder={placeholder}
                autoComplete={autoComplete}
                disabled={disabled}
                aria-invalid={error ? true : undefined}
                onChange={(event) => onChange(event.target.value)}
            />
            <Hint error={error} helper={helper} />
        </div>
    );
}

export function TextAreaField({
    id,
    label,
    value,
    onChange,
    error,
    helper,
    placeholder,
    rows = 3,
    className,
}: {
    id: string;
    label: string;
    value: string;
    onChange: (value: string) => void;
    error?: string;
    helper?: string;
    placeholder?: string;
    rows?: number;
    className?: string;
}) {
    return (
        <div className={cn('grid content-start gap-1.5', className)}>
            <Label htmlFor={id}>{label}</Label>
            <textarea
                id={id}
                rows={rows}
                value={value}
                placeholder={placeholder}
                onChange={(event) => onChange(event.target.value)}
                className="border-input placeholder:text-muted-foreground rounded-md border bg-transparent px-3 py-2 text-sm shadow-xs outline-none focus-visible:border-ring"
            />
            <Hint error={error} helper={helper} />
        </div>
    );
}

export interface Option {
    value: string;
    label: string;
}

export function SelectField({
    id,
    label,
    value,
    options,
    onChange,
    error,
    helper,
    className,
    disabled,
}: {
    id: string;
    label: string;
    value: string;
    options: Option[];
    onChange: (value: string) => void;
    error?: string;
    helper?: string;
    className?: string;
    disabled?: boolean;
}) {
    return (
        <div className={cn('grid content-start gap-1.5', className)}>
            <Label htmlFor={id}>{label}</Label>
            <select
                id={id}
                value={value}
                disabled={disabled}
                onChange={(event) => onChange(event.target.value)}
                className="border-input h-9 rounded-md border bg-transparent px-3 text-sm disabled:opacity-50"
            >
                {options.map((option) => (
                    <option key={option.value} value={option.value}>
                        {option.label}
                    </option>
                ))}
            </select>
            <Hint error={error} helper={helper} />
        </div>
    );
}

/** An Enabled or Disabled choice, the listbox the PHP pages use for flags. */
export function BoolField({
    id,
    label,
    value,
    onChange,
    helper,
    labels = ['Enabled', 'Disabled'],
    className,
}: {
    id: string;
    label: string;
    value: boolean;
    onChange: (value: boolean) => void;
    helper?: string;
    labels?: [string, string];
    className?: string;
}) {
    return (
        <SelectField
            id={id}
            label={label}
            helper={helper}
            className={className}
            value={String(value)}
            options={[
                { value: 'true', label: labels[0] },
                { value: 'false', label: labels[1] },
            ]}
            onChange={(next) => onChange(next === 'true')}
        />
    );
}

export function CheckField({
    id,
    label,
    helper,
    checked,
    onChange,
}: {
    id: string;
    label: string;
    helper?: string;
    checked: boolean;
    onChange: (value: boolean) => void;
}) {
    return (
        <div className="flex items-start gap-2">
            <input
                id={id}
                type="checkbox"
                checked={checked}
                onChange={(event) => onChange(event.target.checked)}
                className="mt-0.5 size-4"
            />
            <div className="grid gap-0.5">
                <Label htmlFor={id}>{label}</Label>
                {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
            </div>
        </div>
    );
}
