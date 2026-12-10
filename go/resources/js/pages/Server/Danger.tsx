import { useForm } from '@inertiajs/react';
import { AlertTriangle } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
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
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface Resource {
    kind: string;
    id: number;
    uuid: string;
    name: string;
}

interface CheckboxOption {
    id: string;
    label: string;
    defaultWarning: string;
}

interface DangerProps {
    shell: Shell;
    server: ServerSummary;
    resources: Resource[] | null;
    detached: Resource[] | null;
    checkboxes: CheckboxOption[] | null;
    canDelete: boolean;
    isCoolifyHost: boolean;
    isTransferred: boolean;
}

export default function ServerDanger({
    shell,
    server,
    resources,
    detached,
    checkboxes,
    canDelete,
    isCoolifyHost,
    isTransferred,
}: DangerProps) {
    const options = checkboxes ?? [];
    const [open, setOpen] = useState(false);
    const [selected, setSelected] = useState<string[]>(['remove_resources_from_server']);
    const form = useForm({ password: '', confirmation: '' });
    const errors = form.errors as Record<string, string | undefined>;

    const submit = () => {
        const values: Record<string, boolean> = {};
        for (const option of options) {
            values[option.id] = selected.includes(option.id);
        }
        form.transform((data) => ({ ...data, ...values }));
        form.post(`/server/${server.uuid}/danger`, {
            onSuccess: () => setOpen(false),
        });
    };

    const blocked =
        isCoolifyHost ||
        !canDelete ||
        (!isTransferred && (resources ?? []).length > 0 && !selected.includes('force_delete_resources'));

    return (
        <U15ServerShell shell={shell} server={server} active="danger">
            <SettingsSection title="Danger zone" description="Delete this server. This cannot be undone.">
                <div className="border-error/30 bg-error/5 flex items-start gap-3 rounded-lg border px-3 py-3">
                    <AlertTriangle aria-hidden="true" className="text-error mt-0.5 size-4 shrink-0" />
                    <div className="min-w-0 text-[12px]">
                        <p className="font-medium">Delete {server.name}</p>
                        <p className="text-muted-foreground mt-1">
                            {isCoolifyHost
                                ? 'The server that runs Coolify cannot be deleted.'
                                : (resources ?? []).length > 0
                                  ? `This server has ${(resources ?? []).length} resources. Delete them first, or choose to delete all resources.`
                                  : 'The server row, its settings, and its destinations are removed. The host itself stays.'}
                        </p>
                        {(detached ?? []).length > 0 ? (
                            <p className="text-muted-foreground mt-1">
                                {(detached ?? []).length} applications use this server only as an additional
                                destination. They stay and lose this server.
                            </p>
                        ) : null}
                    </div>
                </div>

                {options.length > 0 ? (
                    <div className="mt-4 flex flex-col gap-2">
                        {options.map((option) => {
                            const checked = selected.includes(option.id);
                            const warning = !checked ? option.defaultWarning : '';

                            return (
                                <div key={option.id} className="flex flex-col gap-1">
                                    <label className="flex items-start gap-2 text-[13px]">
                                        <Checkbox
                                            className="mt-0.5"
                                            checked={checked}
                                            disabled={!canDelete}
                                            onCheckedChange={(value) =>
                                                setSelected((current) =>
                                                    value === true
                                                        ? [...current, option.id]
                                                        : current.filter((item) => item !== option.id),
                                                )
                                            }
                                        />
                                        {option.label}
                                    </label>
                                    {warning ? (
                                        <p className="text-muted-foreground ml-6 text-[11px]">{warning}</p>
                                    ) : null}
                                </div>
                            );
                        })}
                    </div>
                ) : null}

                <div className="mt-4">
                    <Button variant="destructive" disabled={blocked} onClick={() => setOpen(true)}>
                        Delete server
                    </Button>
                </div>
            </SettingsSection>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete {server.name}?</DialogTitle>
                        <DialogDescription>
                            The server is removed from Coolify. Type the server name and your password to confirm.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="flex flex-col gap-4">
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="confirmation">Server name</Label>
                            <Input
                                id="confirmation"
                                value={form.data.confirmation}
                                onChange={(event) => form.setData('confirmation', event.target.value)}
                                placeholder={server.name}
                                autoComplete="off"
                            />
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="password">Your password</Label>
                            <Input
                                id="password"
                                type="password"
                                value={form.data.password}
                                onChange={(event) => form.setData('password', event.target.value)}
                                autoComplete="current-password"
                            />
                            {errors.server ? <p className="text-error text-[11px]">{errors.server}</p> : null}
                            {errors.password ? <p className="text-error text-[11px]">{errors.password}</p> : null}
                        </div>
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                            Cancel
                        </Button>
                        <Button
                            type="button"
                            variant="destructive"
                            disabled={form.processing || form.data.confirmation !== server.name}
                            onClick={submit}
                        >
                            Delete server
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </U15ServerShell>
    );
}
