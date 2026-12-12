import { Plus } from 'lucide-react';
import { useEffect, useState } from 'react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group';
import { cn } from '@/lib/utils';

import type { Field, FlowNode, SelectField } from './flow';
import { useList, type Option } from './lists';
import type { Canvas } from './types';

/** The empty value of an optional select ("Default"): a select item needs a value of its own. */
const DEFAULT_VALUE = '__default';

const textareaClass =
    'border-input placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-ring/50 w-full resize-y rounded-md border bg-transparent px-2.5 py-1.5 text-[12px] shadow-xs outline-none focus-visible:ring-[3px]';

/** One field of a card: a note, segmented buttons, a select, or a text input. */
export function StepField({ node, field, cv }: { node: FlowNode; field: Field; cv: Canvas }) {
    if (field.kind === 'note') {
        return <p className="text-muted-foreground text-[11px] leading-snug">{field.text}</p>;
    }
    const id = `${node.id}-${field.key}`;
    const value = node.data[field.key] ?? '';
    const set = (next: string) => cv.setField(node.id, field, next);

    return (
        <div className="flex flex-col gap-1">
            <label htmlFor={id} className="text-muted-foreground text-[11px] font-medium">
                {field.label}
                {field.required === true ? <em className="text-destructive not-italic"> *</em> : null}
            </label>
            {field.kind === 'segmented' ? (
                <ToggleGroup
                    aria-label={field.label}
                    variant="outline"
                    size="sm"
                    value={[value === '' ? (field.value ?? '') : value]}
                    onValueChange={(next) => {
                        const picked = next[0];
                        if (picked !== undefined) {
                            set(picked);
                        }
                    }}
                    className="w-full"
                >
                    {field.options.map(([option, label]) => (
                        <ToggleGroupItem key={option} value={option} className="h-7 flex-1 text-[11px]">
                            {label}
                        </ToggleGroupItem>
                    ))}
                </ToggleGroup>
            ) : field.kind === 'select' ? (
                <SelectInput id={id} node={node} field={field} value={value} set={set} cv={cv} />
            ) : field.kind === 'textarea' ? (
                <textarea
                    id={id}
                    className={cn(textareaClass, field.mono === true && 'font-mono')}
                    rows={field.rows ?? 3}
                    placeholder={field.placeholder}
                    spellCheck={false}
                    value={value}
                    onChange={(event) => set(event.target.value)}
                />
            ) : (
                <Input
                    id={id}
                    className={cn('h-8 text-[12px] md:text-[12px]', field.mono === true && 'font-mono')}
                    placeholder={field.placeholder}
                    spellCheck={false}
                    value={value}
                    onChange={(event) => set(event.target.value)}
                />
            )}
        </div>
    );
}

function SelectInput({
    id,
    node,
    field,
    value,
    set,
    cv,
}: {
    id: string;
    node: FlowNode;
    field: SelectField;
    value: string;
    set: (value: string) => void;
    cv: Canvas;
}) {
    const ref = field.load === undefined ? null : field.load(node.data);
    const loaded = useList(ref);
    const options: Option[] | null = field.options ?? loaded.options;
    // A select with `only` takes its option when it has exactly one.
    const onlyOption =
        field.only === true && value === '' && options !== null && options.length === 1 ? options[0]?.[0] : undefined;
    const setQuiet = cv.setFieldQuiet;
    useEffect(() => {
        if (onlyOption !== undefined) {
            setQuiet(node.id, field.key, onlyOption);
        }
    }, [onlyOption, setQuiet, node.id, field.key]);
    const entries: Option[] = [
        ...(field.optional === undefined ? [] : [[DEFAULT_VALUE, field.optional] as const]),
        ...(options ?? []),
    ];
    const items = entries.map(([entry, label, badge]) => ({
        value: entry,
        label: badge === undefined ? label : `${label} · ${badge}`,
    }));
    const loading = field.load !== undefined && ref !== null && options === null && loaded.error === undefined;
    const selected = value === '' && field.optional !== undefined && options !== null ? DEFAULT_VALUE : value;
    const placeholder = loading
        ? 'Loading…'
        : field.load !== undefined && ref === null
          ? 'Pick the field above first'
          : `Choose ${field.label.toLowerCase()}`;

    return (
        <>
            <Select
                items={items}
                value={selected === '' ? null : selected}
                disabled={options === null}
                onValueChange={(next) => set(next === null || next === DEFAULT_VALUE ? '' : String(next))}
            >
                <SelectTrigger id={id} size="sm" className="h-8 w-full text-[12px]" aria-label={field.label}>
                    <SelectValue placeholder={placeholder} />
                </SelectTrigger>
                <SelectContent>
                    {items.map((item) => (
                        <SelectItem key={item.value} value={item.value} className="text-[12px]">
                            {item.label}
                        </SelectItem>
                    ))}
                </SelectContent>
            </Select>
            {loaded.error === undefined ? null : <span className="text-destructive text-[11px]">{loaded.error}</span>}
            {field.add !== undefined && cv.canAdd ? <AddRow node={node} field={field} cv={cv} /> : null}
        </>
    );
}

/** The "New …" row of a select: a name field that creates one and selects it. */
function AddRow({ node, field, cv }: { node: FlowNode; field: SelectField; cv: Canvas }) {
    const [open, setOpen] = useState(false);
    const [name, setName] = useState('');
    const [busy, setBusy] = useState(false);
    const add = field.add;
    if (add === undefined) {
        return null;
    }
    if (field.load !== undefined && field.load(node.data) === null) {
        return null;
    }

    const submit = async () => {
        const typed = name.trim();
        if (typed === '' || busy) {
            return;
        }
        setBusy(true);
        try {
            const picked = await add.create(typed, node.data);
            cv.listChanged(add.list(node.data));
            cv.setField(node.id, field, picked);
            setName('');
            setOpen(false);
        } catch (error) {
            cv.toastMessage(error instanceof Error ? error.message : 'It could not be created.', true);
        } finally {
            setBusy(false);
        }
    };

    if (!open) {
        return (
            <button
                type="button"
                className="text-muted-foreground hover:text-foreground flex w-fit items-center gap-1 text-[11px]"
                onClick={() => setOpen(true)}
            >
                <Plus aria-hidden="true" className="size-3" />
                {add.label}
            </button>
        );
    }

    return (
        <div className="flex items-center gap-1.5">
            <Input
                autoFocus
                className="h-7 flex-1 text-[12px] md:text-[12px]"
                placeholder={add.placeholder}
                aria-label={add.label}
                value={name}
                onChange={(event) => setName(event.target.value)}
                onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                        event.preventDefault();
                        void submit();
                    } else if (event.key === 'Escape') {
                        setOpen(false);
                    }
                }}
            />
            <Button
                type="button"
                size="sm"
                className="h-7 px-2 text-[11px]"
                disabled={busy || name.trim() === ''}
                onClick={() => void submit()}
            >
                {busy ? 'Creating…' : 'Create'}
            </Button>
        </div>
    );
}
