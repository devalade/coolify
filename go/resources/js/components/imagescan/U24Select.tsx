import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

export type U24Option = { value: string; label: string };

/** The select primitive keeps '' for "nothing chosen", so an option whose value is '' travels as this. */
const BLANK = '__blank__';

const toItem = (value: string) => (value === '' ? BLANK : value);

/**
 * A choice of the image scan screens. A value that no option has, as '' on a rule that has no "use the default"
 * option, shows the placeholder and not a blank box.
 */
export default function U24Select({
    id,
    value,
    options,
    onChange,
    disabled,
    placeholder = 'Select an option',
}: {
    id: string;
    value: string;
    options: U24Option[];
    onChange: (value: string) => void;
    disabled?: boolean;
    placeholder?: string;
}) {
    const items = options.map((option) => ({ value: toItem(option.value), label: option.label }));
    const chosen = options.some((option) => option.value === value) ? toItem(value) : null;

    return (
        <Select
            items={items}
            value={chosen}
            disabled={disabled}
            onValueChange={(next) => {
                if (next !== null) {
                    onChange(next === BLANK ? '' : next);
                }
            }}
        >
            <SelectTrigger id={id} className="w-full">
                <SelectValue placeholder={placeholder} />
            </SelectTrigger>
            <SelectContent>
                {items.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                        {item.label}
                    </SelectItem>
                ))}
            </SelectContent>
        </Select>
    );
}
