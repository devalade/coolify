import { router, useForm } from '@inertiajs/react';
import { Lock, Plus, Trash2 } from 'lucide-react';
import { useMemo, useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { CheckField, Section, TextAreaField, TextField } from '@/components/settings/fields';
import SharedTabs from '@/components/u23/SharedTabs';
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
import { cn } from '@/lib/utils';

interface Variable {
    id: number;
    key: string;
    value: string;
    valueHidden: boolean;
    isShownOnce: boolean;
    isMultiline: boolean;
    isLiteral: boolean;
    comment: string;
    canUpdate: boolean;
    canDelete: boolean;
    createdAt: string;
}

interface Scope {
    kind: string;
    title: string;
    subtitle: string;
    pageUrl: string;
    writeUrl: string;
    canvasUrl: string;
}

interface Props {
    shell: Shell;
    scope: Scope;
    variables: Variable[];
    builtIn: { key: string; value: string }[];
    devView: string;
    canUpdate: boolean;
    view: 'normal' | 'dev';
}

interface VariableForm {
    key: string;
    value: string;
    comment: string;
    isMultiline: boolean;
    isLiteral: boolean;
    isShownOnce: boolean;
}

const emptyForm: VariableForm = {
    key: '',
    value: '',
    comment: '',
    isMultiline: false,
    isLiteral: false,
    isShownOnce: false,
};

export default function SharedVariablesEditor({ shell, scope, variables, builtIn, devView, canUpdate, view }: Props) {
    const [mode, setMode] = useState<'normal' | 'dev'>(view);
    const [search, setSearch] = useState('');
    const [sort, setSort] = useState<'alphabetical' | 'created'>('alphabetical');
    const [adding, setAdding] = useState(false);

    const visible = useMemo(() => {
        const query = search.trim().toLowerCase();
        const rows = variables.filter(
            (variable) =>
                query === '' ||
                variable.key.toLowerCase().includes(query) ||
                variable.comment.toLowerCase().includes(query),
        );
        return [...rows].sort((a, b) =>
            sort === 'created' ? a.createdAt.localeCompare(b.createdAt) : a.key.localeCompare(b.key),
        );
    }, [variables, search, sort]);

    return (
        <AppShell shell={shell} title={scope.title}>
            <div className="flex flex-col gap-5">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-2xl font-semibold tracking-tight">{scope.title}</h1>
                        <p className="text-muted-foreground mt-1 text-[13px]">{scope.subtitle}</p>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                        <Button variant="outline" size="sm" onClick={() => router.visit(scope.canvasUrl)}>
                            Canvas view
                        </Button>
                        <Button
                            variant="outline"
                            size="sm"
                            onClick={() => setMode(mode === 'normal' ? 'dev' : 'normal')}
                        >
                            {mode === 'normal' ? 'Developer view' : 'Normal view'}
                        </Button>
                        {canUpdate && mode === 'normal' ? (
                            <Button size="sm" onClick={() => setAdding(true)}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                Add variable
                            </Button>
                        ) : null}
                    </div>
                </header>
                <SharedTabs active={scope.kind} teamWide={shell.teamWide} />

                {mode === 'dev' ? (
                    <DevView scope={scope} devView={devView} canUpdate={canUpdate} />
                ) : (
                    <Section
                        title="Variables"
                        description={`${variables.length} ${variables.length === 1 ? 'variable' : 'variables'}`}
                        actions={
                            <>
                                <Input
                                    type="search"
                                    aria-label="Search variables"
                                    placeholder="Search variables"
                                    className="h-8 w-48"
                                    value={search}
                                    onChange={(event) => setSearch(event.target.value)}
                                />
                                <select
                                    aria-label="Sort variables"
                                    value={sort}
                                    onChange={(event) => setSort(event.target.value as 'alphabetical' | 'created')}
                                    className="border-input h-8 rounded-md border bg-transparent px-2 text-xs"
                                >
                                    <option value="alphabetical">Alphabetical</option>
                                    <option value="created">Creation order</option>
                                </select>
                            </>
                        }
                    >
                        {variables.length === 0 && builtIn.length === 0 ? (
                            <p className="text-muted-foreground py-4 text-center text-[13px]">
                                No variables yet.{canUpdate ? ' Add the first one.' : ''}
                            </p>
                        ) : (
                            <ul className="divide-y">
                                {builtIn.map((entry) => (
                                    <li key={entry.key} className="grid gap-2 py-3 sm:grid-cols-[14rem_1fr]">
                                        <div className="flex items-center gap-2">
                                            <span className="font-mono text-[13px]">{entry.key}</span>
                                            <Badge variant="outline">Built-in</Badge>
                                        </div>
                                        <Input readOnly value={entry.value} aria-label={`${entry.key} value`} />
                                    </li>
                                ))}
                                {visible.map((variable) => (
                                    <VariableRow key={variable.id} variable={variable} scope={scope} />
                                ))}
                            </ul>
                        )}
                        {visible.length === 0 && variables.length > 0 ? (
                            <p className="text-muted-foreground py-4 text-center text-[13px]">
                                No variables match your search.
                            </p>
                        ) : null}
                    </Section>
                )}
            </div>

            {adding ? <AddDialog scope={scope} onClose={() => setAdding(false)} /> : null}
        </AppShell>
    );
}

function VariableRow({ variable, scope }: { variable: Variable; scope: Scope }) {
    const form = useForm<VariableForm>({
        key: variable.key,
        value: variable.valueHidden ? '' : variable.value,
        comment: variable.comment,
        isMultiline: variable.isMultiline,
        isLiteral: variable.isLiteral,
        isShownOnce: variable.isShownOnce,
    });
    const [confirming, setConfirming] = useState(false);
    const url = `${scope.writeUrl}/${variable.id}`;
    const readOnly = !variable.canUpdate;

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch(url, {
            preserveScroll: true,
            onSuccess: () => form.setData('value', variable.valueHidden ? '' : form.data.value),
        });
    };

    return (
        <li className="py-3">
            <form onSubmit={submit} className="grid gap-3">
                <div className="grid gap-3 sm:grid-cols-[14rem_1fr]">
                    <div className="grid content-start gap-1.5">
                        <Input
                            aria-label={`Key of ${variable.key}`}
                            className="font-mono"
                            value={form.data.key}
                            disabled={readOnly}
                            onChange={(event) => form.setData('key', event.target.value)}
                        />
                        {form.errors.key ? (
                            <p className="text-destructive-foreground text-[11px]">{form.errors.key}</p>
                        ) : null}
                    </div>
                    <div className="grid content-start gap-1.5">
                        {variable.isMultiline && !variable.valueHidden ? (
                            <textarea
                                aria-label={`Value of ${variable.key}`}
                                rows={3}
                                disabled={readOnly}
                                value={form.data.value}
                                onChange={(event) => form.setData('value', event.target.value)}
                                className="border-input min-h-16 rounded-md border bg-transparent px-3 py-2 font-mono text-xs"
                            />
                        ) : (
                            <Input
                                aria-label={`Value of ${variable.key}`}
                                type={variable.valueHidden ? 'password' : 'text'}
                                autoComplete="off"
                                disabled={readOnly}
                                value={form.data.value}
                                placeholder={
                                    variable.isShownOnce
                                        ? 'Locked. Enter a new value to replace it.'
                                        : variable.valueHidden
                                          ? 'Hidden, only admins can view'
                                          : ''
                                }
                                onChange={(event) => form.setData('value', event.target.value)}
                            />
                        )}
                        {form.errors.value ? (
                            <p className="text-destructive-foreground text-[11px]">{form.errors.value}</p>
                        ) : null}
                    </div>
                </div>
                <div className="grid gap-3 sm:grid-cols-[14rem_1fr]">
                    <div className="flex flex-wrap items-center gap-3">
                        {variable.isShownOnce ? (
                            <Badge variant="outline">
                                <Lock aria-hidden="true" />
                                Locked
                            </Badge>
                        ) : (
                            <>
                                <Flag
                                    id={`literal-${variable.id}`}
                                    label="Literal"
                                    checked={form.data.isLiteral}
                                    disabled={readOnly}
                                    onChange={(value) => form.setData('isLiteral', value)}
                                />
                                <Flag
                                    id={`multiline-${variable.id}`}
                                    label="Multiline"
                                    checked={form.data.isMultiline}
                                    disabled={readOnly}
                                    onChange={(value) => form.setData('isMultiline', value)}
                                />
                                <Flag
                                    id={`lock-${variable.id}`}
                                    label="Lock"
                                    checked={form.data.isShownOnce}
                                    disabled={readOnly}
                                    onChange={(value) => form.setData('isShownOnce', value)}
                                />
                            </>
                        )}
                    </div>
                    <div className="flex flex-wrap items-start gap-2">
                        <Input
                            aria-label={`Comment of ${variable.key}`}
                            placeholder="Comment"
                            className="min-w-48 flex-1"
                            disabled={readOnly}
                            value={form.data.comment}
                            onChange={(event) => form.setData('comment', event.target.value)}
                        />
                        {variable.canUpdate ? (
                            <Button type="submit" size="sm" disabled={form.processing}>
                                Save
                            </Button>
                        ) : null}
                        {variable.canDelete ? (
                            <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                aria-label={`Delete ${variable.key}`}
                                onClick={() => setConfirming(true)}
                            >
                                <Trash2 aria-hidden="true" className="text-destructive size-3.5" />
                            </Button>
                        ) : null}
                    </div>
                </div>
            </form>

            <Dialog open={confirming} onOpenChange={setConfirming}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete {variable.key}?</DialogTitle>
                        <DialogDescription>
                            Resources that reference it get an empty value. This cannot be undone.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setConfirming(false)}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() =>
                                router.delete(url, { preserveScroll: true, onSuccess: () => setConfirming(false) })
                            }
                        >
                            Delete
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </li>
    );
}

function Flag({
    id,
    label,
    checked,
    disabled,
    onChange,
}: {
    id: string;
    label: string;
    checked: boolean;
    disabled?: boolean;
    onChange: (value: boolean) => void;
}) {
    return (
        <label htmlFor={id} className="flex items-center gap-1.5 text-[12px]">
            <input
                id={id}
                type="checkbox"
                checked={checked}
                disabled={disabled}
                onChange={(event) => onChange(event.target.checked)}
            />
            {label}
        </label>
    );
}

function AddDialog({ scope, onClose }: { scope: Scope; onClose: () => void }) {
    const form = useForm<VariableForm>(emptyForm);

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post(scope.writeUrl, { preserveScroll: true, onSuccess: onClose });
    };

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>Add variable</DialogTitle>
                    <DialogDescription>Reference it from a resource with {`{{${scope.kind}.KEY}}`}.</DialogDescription>
                </DialogHeader>
                <form onSubmit={submit} className="grid gap-3">
                    <TextField
                        id="add-key"
                        label="Key"
                        value={form.data.key}
                        error={form.errors.key}
                        onChange={(value) => form.setData('key', value)}
                    />
                    <TextAreaField
                        id="add-value"
                        label="Value"
                        value={form.data.value}
                        error={form.errors.value}
                        onChange={(value) => form.setData('value', value)}
                    />
                    <TextField
                        id="add-comment"
                        label="Comment"
                        value={form.data.comment}
                        error={form.errors.comment}
                        onChange={(value) => form.setData('comment', value)}
                    />
                    <div className={cn('flex flex-wrap gap-4')}>
                        <CheckField
                            id="add-multiline"
                            label="Multiline"
                            checked={form.data.isMultiline}
                            onChange={(value) => form.setData('isMultiline', value)}
                        />
                        <CheckField
                            id="add-literal"
                            label="Literal"
                            checked={form.data.isLiteral}
                            onChange={(value) => form.setData('isLiteral', value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>
                            Cancel
                        </Button>
                        <Button type="submit" disabled={form.processing}>
                            Add
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

function DevView({ scope, devView, canUpdate }: { scope: Scope; devView: string; canUpdate: boolean }) {
    const form = useForm({ variables: devView });

    return (
        <form
            onSubmit={(event) => {
                event.preventDefault();
                form.post(`${scope.writeUrl}/bulk`, { preserveScroll: true });
            }}
        >
            <Section
                title="Developer view"
                description="One KEY=value per line. A line above a key, # coolify: literal, sets its flag. Removing a line deletes the variable."
                footer={
                    canUpdate ? (
                        <Button type="submit" disabled={form.processing}>
                            Save all
                        </Button>
                    ) : null
                }
            >
                <div className="grid gap-1.5">
                    <label htmlFor="shared-dev-view" className="text-sm font-medium">
                        Variables
                    </label>
                    <textarea
                        id="shared-dev-view"
                        rows={14}
                        spellCheck={false}
                        disabled={!canUpdate}
                        value={form.data.variables}
                        onChange={(event) => form.setData('variables', event.target.value)}
                        className="border-input rounded-md border bg-transparent px-3 py-2 font-mono text-xs"
                    />
                    {form.errors.variables ? (
                        <p className="text-destructive-foreground text-[11px]">{form.errors.variables}</p>
                    ) : null}
                </div>
            </Section>
        </form>
    );
}
