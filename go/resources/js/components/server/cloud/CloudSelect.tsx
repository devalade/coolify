import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

export interface CloudSelectOption {
    value: string;
    label: string;
    disabled?: boolean;
}

interface CloudSelectProps {
    id: string;
    label: string;
    value: string;
    options: CloudSelectOption[];
    onChange: (value: string) => void;
    placeholder: string;
    helper?: string;
    error?: string;
    disabled?: boolean;
    optional?: boolean;
}

/** The select primitive keeps '' for "nothing chosen", so an option whose value is '' travels as this. */
const BLANK = '__blank__';

const toItem = (value: string) => (value === '' ? BLANK : value);

/** A labelled single choice. A value that no option has shows the placeholder. */
export function CloudSelect({
    id,
    label,
    value,
    options,
    onChange,
    placeholder,
    helper,
    error,
    disabled,
    optional,
}: CloudSelectProps) {
    const items = options.map((option) => ({
        ...option,
        value: toItem(option.value),
    }));
    const chosen = options.some((option) => option.value === value) ? toItem(value) : null;

    return (
        <div className="flex min-w-0 flex-col gap-2">
            <Label htmlFor={id}>
                {label}
                {optional ? null : (
                    <span aria-hidden="true" className="text-destructive">
                        *
                    </span>
                )}
            </Label>
            <Select
                items={items}
                value={chosen}
                disabled={disabled}
                onValueChange={(next) => {
                    if (next !== null) {
                        onChange(next === BLANK ? '' : String(next));
                    }
                }}
            >
                <SelectTrigger
                    id={id}
                    className="w-full min-w-0 text-left whitespace-normal data-[size=default]:h-auto data-[size=default]:min-h-9 *:data-[slot=select-value]:line-clamp-2"
                >
                    <SelectValue placeholder={placeholder} />
                </SelectTrigger>
                <SelectContent>
                    {items.map((option) => (
                        <SelectItem key={option.value} value={option.value} disabled={option.disabled}>
                            {option.label}
                        </SelectItem>
                    ))}
                </SelectContent>
            </Select>
            {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
            {error ? <p className="text-destructive text-xs">{error}</p> : null}
        </div>
    );
}
