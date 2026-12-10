import { Plus, Trash2 } from 'lucide-react';
import { useState } from 'react';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';

export interface ScopeOption {
    value: string;
    label: string;
    header?: boolean;
}

export interface AccessLevel {
    name: string;
    label: string;
    description: string;
    includes: string[];
}

export type AccessRow = {
    targets: string[];
    levels: string[];
};

export interface AccessConfig {
    scopeOptions: ScopeOption[];
    levels: AccessLevel[];
    defaultRows: AccessRow[];
}

interface EditorRow extends AccessRow {
    key: string;
}

let nextKey = 0;

function withKeys(rows: AccessRow[]): EditorRow[] {
    return rows.map((row) => ({ key: `row-${nextKey++}`, targets: [...row.targets], levels: [...row.levels] }));
}

/** A short description of rows, like Access::summary() of the PHP editor. */
export function summarizeRows(rows: AccessRow[], levels: AccessLevel[]): string {
    const filled = rows.filter((row) => row.levels.length > 0 && row.targets.length > 0);
    if (filled.length === 0) {
        return 'No access';
    }

    const labels = new Map(levels.map((level) => [level.name, level.label.toLowerCase()]));
    const parts: string[] = [];
    const counts: Record<string, number> = { project: 0, environment: 0, resource: 0 };
    for (const row of filled) {
        for (const target of row.targets) {
            if (target === 'team') {
                parts.push(`Team: ${row.levels.map((level) => labels.get(level) ?? level).join(', ')}`);
            } else {
                const scope = target.split(':')[0];
                counts[scope] = (counts[scope] ?? 0) + 1;
            }
        }
    }
    for (const scope of ['project', 'environment', 'resource']) {
        if (counts[scope] > 0) {
            parts.push(`${counts[scope]} ${scope}${counts[scope] === 1 ? '' : 's'}`);
        }
    }

    return parts.join(' + ');
}

/**
 * The access editor of app/Livewire/Team/Member/Access.php: presets, and rows
 * of scopes with the levels they get. Saving hands the rows to the caller.
 */
export default function AccessEditor({
    open,
    title,
    subtitle,
    config,
    initial,
    errors,
    processing,
    onSave,
    onClose,
}: {
    open: boolean;
    title: string;
    subtitle: string;
    config: AccessConfig;
    initial: AccessRow[];
    errors: Record<string, string>;
    processing: boolean;
    onSave: (rows: AccessRow[]) => void;
    onClose: () => void;
}) {
    // The caller mounts a new editor for each opening, so the rows start fresh.
    const [rows, setRows] = useState<EditorRow[]>(() => withKeys(initial));
    const [presetProject, setPresetProject] = useState('');

    const projects = config.scopeOptions.filter((option) => option.value.startsWith('project:'));

    const update = (key: string, change: Partial<AccessRow>) =>
        setRows((current) => current.map((row) => (row.key === key ? { ...row, ...change } : row)));

    const toggle = (list: string[], value: string) =>
        list.includes(value) ? list.filter((item) => item !== value) : [...list, value];

    const includedBy = (row: EditorRow, name: string): string | null => {
        const parent = config.levels
            .filter((level) => row.levels.includes(level.name) && level.name !== name && level.includes.includes(name))
            .sort((left, right) => right.includes.length - left.includes.length)[0];

        return parent?.label ?? null;
    };

    const applyPreset = (preset: 'viewer' | 'developer' | 'operator' | 'full') => {
        const presets: Record<string, AccessRow | null> = {
            viewer: { targets: ['team'], levels: ['read'] },
            developer: presetProject ? { targets: [presetProject], levels: ['deploy', 'write'] } : null,
            operator: { targets: ['team'], levels: ['deploy', 'write', 'delete'] },
            full: { targets: ['team'], levels: ['root'] },
        };
        const row = presets[preset];
        if (row) {
            setRows(withKeys([row]));
        }
    };

    return (
        <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
            <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription>{subtitle}</DialogDescription>
                </DialogHeader>

                <section className="flex flex-col gap-2">
                    <div>
                        <h4 className="text-[13px] font-medium">Start from a preset</h4>
                        <p className="text-muted-foreground text-[12px]">
                            A preset replaces the scopes below. You can change them after.
                        </p>
                    </div>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        <PresetButton
                            label="Viewer"
                            description="Read the whole team."
                            onClick={() => applyPreset('viewer')}
                        />
                        <div className="flex flex-col gap-1.5 rounded-lg border p-2">
                            <span className="text-[13px]">Developer</span>
                            <span className="text-muted-foreground text-[12px]">Write and deploy in one project.</span>
                            <div className="flex items-center gap-2">
                                <select
                                    aria-label="Project for the developer preset"
                                    value={presetProject}
                                    onChange={(event) => setPresetProject(event.target.value)}
                                    className="border-input h-8 min-w-0 flex-1 rounded-md border bg-transparent px-2 text-[12px]"
                                >
                                    <option value="">Choose a project</option>
                                    {projects.map((project) => (
                                        <option key={project.value} value={project.value}>
                                            {project.label}
                                        </option>
                                    ))}
                                </select>
                                <Button
                                    type="button"
                                    size="sm"
                                    variant="outline"
                                    disabled={!presetProject}
                                    onClick={() => applyPreset('developer')}
                                >
                                    Apply
                                </Button>
                            </div>
                        </div>
                        <PresetButton
                            label="Operator"
                            description="Write, deploy, and delete in the whole team."
                            onClick={() => applyPreset('operator')}
                        />
                        <PresetButton
                            label="Full access"
                            description="Every level in the whole team."
                            onClick={() => applyPreset('full')}
                        />
                    </div>
                </section>

                <section className="flex flex-col gap-3">
                    {rows.length === 0 ? (
                        <p className="text-muted-foreground rounded-lg border p-3 text-[12px]">
                            No scopes. The member has no access until you add one.
                        </p>
                    ) : null}
                    {rows.map((row, index) => (
                        <div key={row.key} className="flex flex-col gap-3 rounded-lg border p-3">
                            <div className="flex items-center justify-between">
                                <h4 className="text-[13px] font-medium">Scopes {index + 1}</h4>
                                <Button
                                    type="button"
                                    variant="ghost"
                                    size="sm"
                                    aria-label={`Remove scopes ${index + 1}`}
                                    onClick={() => setRows((current) => current.filter((item) => item.key !== row.key))}
                                >
                                    <Trash2 aria-hidden="true" className="size-3.5" />
                                </Button>
                            </div>

                            <fieldset className="grid gap-1">
                                <legend className="text-muted-foreground mb-1 text-[11px] uppercase">Applies to</legend>
                                <div className="max-h-40 overflow-y-auto rounded-md border p-2">
                                    {config.scopeOptions.map((option) =>
                                        option.header ? (
                                            <p
                                                key={option.value}
                                                className="text-muted-foreground mt-1 text-[10px] uppercase first:mt-0"
                                            >
                                                {option.label}
                                            </p>
                                        ) : (
                                            <div key={option.value} className="flex items-center gap-2 py-0.5">
                                                <Checkbox
                                                    id={`${row.key}-${option.value}`}
                                                    checked={row.targets.includes(option.value)}
                                                    onCheckedChange={() =>
                                                        update(row.key, { targets: toggle(row.targets, option.value) })
                                                    }
                                                />
                                                <Label
                                                    htmlFor={`${row.key}-${option.value}`}
                                                    className="text-[12px] font-normal"
                                                >
                                                    {option.label}
                                                </Label>
                                            </div>
                                        ),
                                    )}
                                </div>
                                {errors[`grants.${index}.targets`] ? (
                                    <p className="text-destructive-foreground text-[11px]">
                                        {errors[`grants.${index}.targets`]}
                                    </p>
                                ) : null}
                            </fieldset>

                            <fieldset className="grid gap-1">
                                <legend className="text-muted-foreground mb-1 text-[11px] uppercase">Levels</legend>
                                <div className="grid gap-1 sm:grid-cols-2">
                                    {config.levels.map((level) => {
                                        const parent = includedBy(row, level.name);

                                        return (
                                            <div key={level.name} className="flex items-start gap-2 py-0.5">
                                                <Checkbox
                                                    id={`${row.key}-level-${level.name}`}
                                                    checked={row.levels.includes(level.name)}
                                                    onCheckedChange={() =>
                                                        update(row.key, { levels: toggle(row.levels, level.name) })
                                                    }
                                                />
                                                <div className="grid">
                                                    <Label
                                                        htmlFor={`${row.key}-level-${level.name}`}
                                                        className="text-[12px]"
                                                    >
                                                        {level.label}
                                                    </Label>
                                                    <span className="text-muted-foreground text-[11px]">
                                                        {parent ? `Included in ${parent}.` : level.description}
                                                    </span>
                                                </div>
                                            </div>
                                        );
                                    })}
                                </div>
                                {errors[`grants.${index}.levels`] ? (
                                    <p className="text-destructive-foreground text-[11px]">
                                        {errors[`grants.${index}.levels`]}
                                    </p>
                                ) : null}
                            </fieldset>
                        </div>
                    ))}
                    <div>
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() =>
                                setRows((current) => [...current, ...withKeys([{ targets: [], levels: [] }])])
                            }
                        >
                            <Plus aria-hidden="true" className="size-3.5" />
                            Add scopes
                        </Button>
                    </div>
                </section>

                <DialogFooter>
                    <Button type="button" variant="outline" onClick={onClose}>
                        Cancel
                    </Button>
                    <Button
                        type="button"
                        disabled={processing}
                        onClick={() => onSave(rows.map((row) => ({ targets: row.targets, levels: row.levels })))}
                    >
                        Save
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function PresetButton({ label, description, onClick }: { label: string; description: string; onClick: () => void }) {
    return (
        <button
            type="button"
            onClick={onClick}
            className="hover:bg-accent flex w-full flex-col items-start gap-0.5 rounded-lg border px-3 py-2 text-left"
        >
            <span className="text-[13px]">{label}</span>
            <span className="text-muted-foreground text-[12px]">{description}</span>
        </button>
    );
}
