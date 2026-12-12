import { useState } from 'react';

import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import type { Choice } from './types';

interface MultiPickerProps {
    id: string;
    label: string;
    helper?: string;
    options: Choice[];
    selected: number[];
    onChange: (selected: number[]) => void;
    searchPlaceholder: string;
    emptyText: string;
}

/** Several choices of the provider account, with a search box. */
export function MultiPicker({
    id,
    label,
    helper,
    options,
    selected,
    onChange,
    searchPlaceholder,
    emptyText,
}: MultiPickerProps) {
    const [search, setSearch] = useState('');
    const query = search.trim().toLowerCase();
    const visible = options.filter((option) => option.label.toLowerCase().includes(query));

    return (
        <div className="flex min-w-0 flex-col gap-2">
            <Label htmlFor={id}>{label}</Label>
            {options.length === 0 ? (
                <p className="text-muted-foreground rounded-md border border-dashed px-3 py-2 text-[12px]">
                    {emptyText}
                </p>
            ) : (
                <div className="rounded-md border">
                    {options.length > 5 ? (
                        <div className="border-b p-1.5">
                            <Input
                                id={id}
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                                placeholder={searchPlaceholder}
                                className="h-8 border-0 shadow-none"
                            />
                        </div>
                    ) : null}
                    <ul className="max-h-44 overflow-y-auto p-1" aria-label={label}>
                        {visible.length === 0 ? (
                            <li className="text-muted-foreground px-2 py-1.5 text-[12px]">Nothing matches.</li>
                        ) : null}
                        {visible.map((option) => {
                            const value = Number(option.value);

                            return (
                                <li key={option.value}>
                                    <label className="hover:bg-accent flex min-w-0 cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 text-[13px]">
                                        <Checkbox
                                            checked={selected.includes(value)}
                                            onCheckedChange={(checked) =>
                                                onChange(
                                                    checked === true
                                                        ? [...selected, value]
                                                        : selected.filter((item) => item !== value),
                                                )
                                            }
                                        />
                                        <span className="min-w-0 flex-1 truncate">{option.label}</span>
                                        {option.description ? (
                                            <span className="text-muted-foreground shrink-0 text-[11px]">
                                                {option.description}
                                            </span>
                                        ) : null}
                                    </label>
                                </li>
                            );
                        })}
                    </ul>
                </div>
            )}
            {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
        </div>
    );
}
