import { Form, Link } from '@inertiajs/react';
import { ArrowLeft, Database, Globe, Grid2x2, RefreshCw, Trash2 } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import ServiceShell, { ServiceSection, ServiceStatusBadge } from '@/components/service/ServiceShell';
import type { U08Environment, U08Part, U08Project, U08Service } from '@/components/service/types';
import { Button, buttonVariants } from '@/components/ui/button';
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

interface ResourceProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    part: U08Part;
    domains: string[];
}

export default function ServiceResource({ shell, project, environment, service, part, domains }: ResourceProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;
    const partURL = `${base}/${part.uuid}`;
    const [deleting, setDeleting] = useState(false);
    const [converting, setConverting] = useState(false);

    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="general">
            <div className="-mt-2 flex flex-wrap items-center justify-between gap-3">
                <Link
                    href={base}
                    className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-[12px]"
                >
                    <ArrowLeft aria-hidden="true" className="size-3.5" />
                    Back to {service.name}
                </Link>
                <div className="flex items-center gap-2">
                    <ServiceStatusBadge status={part.statusLabel} type={part.statusType} />
                    {part.kind === 'application' ? (
                        <Link href={`${base}/domains`} className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                            <Globe aria-hidden="true" className="size-3.5" />
                            Manage domains
                        </Link>
                    ) : null}
                </div>
            </div>

            <ServiceSection
                title={part.displayName}
                description={
                    part.kind === 'database'
                        ? 'Identity, image, and public access for this compose database.'
                        : 'Identity, image, and public access for this compose application.'
                }
                actions={
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[11px]">
                        {part.kind === 'database' ? (
                            <Database aria-hidden="true" className="size-3.5" />
                        ) : (
                            <Grid2x2 aria-hidden="true" className="size-3.5" />
                        )}
                        {part.name}
                    </span>
                }
            >
                <Form action={partURL} method="post" className="flex flex-col gap-5">
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="human_name">Name</Label>
                                    <Input
                                        id="human_name"
                                        name="human_name"
                                        defaultValue={part.humanName}
                                        disabled={!service.canUpdate}
                                    />
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="description">Description</Label>
                                    <Input
                                        id="description"
                                        name="description"
                                        defaultValue={part.description}
                                        disabled={!service.canUpdate}
                                    />
                                </div>
                                <div className="flex flex-col gap-1.5 sm:col-span-2">
                                    <Label htmlFor="image">Image</Label>
                                    <Input
                                        id="image"
                                        name="image"
                                        defaultValue={part.image}
                                        disabled={!service.canUpdate}
                                    />
                                    <p className="text-muted-foreground text-[11px]">
                                        You can change the image. This can corrupt data, so only do it when you know
                                        what you are doing.
                                    </p>
                                    {errors.image ? (
                                        <p className="text-destructive text-[11px]">{errors.image}</p>
                                    ) : null}
                                </div>
                            </div>

                            {part.kind === 'application' ? (
                                <>
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <SelectField
                                            id="is_gzip_enabled"
                                            label="Gzip compression"
                                            value={part.isGzipEnabled}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['true', 'Enabled'],
                                                ['false', 'Disabled'],
                                            ]}
                                        />
                                        <SelectField
                                            id="is_stripprefix_enabled"
                                            label="Path prefixes"
                                            value={part.isStripprefixEnabled}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['true', 'Strip prefixes'],
                                                ['false', 'Keep prefixes'],
                                            ]}
                                        />
                                        <SelectField
                                            id="exclude_from_status"
                                            label="Service status"
                                            value={part.excludeFromStatus}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['false', 'Include in status'],
                                                ['true', 'Exclude from status'],
                                            ]}
                                        />
                                        <SelectField
                                            id="is_log_drain_enabled"
                                            label="Log drain"
                                            value={part.isLogDrainEnabled}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['true', 'Send logs to drain'],
                                                ['false', 'Do not drain logs'],
                                            ]}
                                        />
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="max_restart_count">Max restart count</Label>
                                            <Input
                                                id="max_restart_count"
                                                name="max_restart_count"
                                                type="number"
                                                min={0}
                                                defaultValue={String(part.maxRestartCount)}
                                                disabled={!service.canUpdate}
                                            />
                                            <p className="text-muted-foreground text-[11px]">
                                                Docker restarts allowed before Coolify stops this container. 0 disables
                                                the limit.
                                            </p>
                                        </div>
                                    </div>

                                    <div className="rounded-lg border p-4">
                                        <div className="flex flex-wrap items-center justify-between gap-3">
                                            <div>
                                                <p className="text-[13px] font-medium">
                                                    {domains.length === 0
                                                        ? 'No domains set.'
                                                        : domains.length === 1
                                                          ? '1 domain set.'
                                                          : `${domains.length} domains set.`}
                                                </p>
                                                {domains.length > 0 ? (
                                                    <p className="text-muted-foreground mt-1 font-mono text-[11px]">
                                                        {domains.join(', ')}
                                                    </p>
                                                ) : null}
                                            </div>
                                            <Link
                                                href={`${base}/domains`}
                                                className={buttonVariants({ variant: 'outline', size: 'sm' })}
                                            >
                                                Manage domains
                                            </Link>
                                        </div>
                                    </div>
                                </>
                            ) : (
                                <>
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        <SelectField
                                            id="exclude_from_status"
                                            label="Service status"
                                            value={part.excludeFromStatus}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['false', 'Include in status'],
                                                ['true', 'Exclude from status'],
                                            ]}
                                        />
                                        <SelectField
                                            id="is_log_drain_enabled"
                                            label="Log drain"
                                            value={part.isLogDrainEnabled}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['true', 'Send logs to drain'],
                                                ['false', 'Do not drain logs'],
                                            ]}
                                        />
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="public_port">Public port</Label>
                                            <Input
                                                id="public_port"
                                                name="public_port"
                                                type="number"
                                                min={1}
                                                max={65535}
                                                defaultValue={part.publicPort ? String(part.publicPort) : ''}
                                                disabled={!service.canUpdate}
                                            />
                                            {errors.public_port ? (
                                                <p className="text-destructive text-[11px]">{errors.public_port}</p>
                                            ) : null}
                                        </div>
                                        <div className="flex flex-col gap-1.5">
                                            <Label htmlFor="public_port_timeout">Public port timeout</Label>
                                            <Input
                                                id="public_port_timeout"
                                                name="public_port_timeout"
                                                type="number"
                                                min={1}
                                                defaultValue={
                                                    part.publicPortTimeout ? String(part.publicPortTimeout) : ''
                                                }
                                                disabled={!service.canUpdate}
                                            />
                                        </div>
                                        <SelectField
                                            id="is_public"
                                            label="Public access"
                                            value={part.isPublic}
                                            disabled={!service.canUpdate}
                                            options={[
                                                ['false', 'Private'],
                                                ['true', 'Publicly available'],
                                            ]}
                                        />
                                    </div>
                                    {part.isPublic && part.publicPort ? (
                                        <p className="text-muted-foreground font-mono text-[11px]">
                                            The database listens on port {part.publicPort}. Credentials are in the
                                            environment variables.
                                        </p>
                                    ) : null}
                                </>
                            )}

                            {service.canUpdate ? (
                                <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
                                    <div className="flex flex-wrap gap-2">
                                        <Button
                                            type="button"
                                            variant="destructive"
                                            size="sm"
                                            onClick={() => setDeleting(true)}
                                        >
                                            <Trash2 aria-hidden="true" className="size-3.5" />
                                            Delete
                                        </Button>
                                        <Button
                                            type="button"
                                            variant="outline"
                                            size="sm"
                                            onClick={() => setConverting(true)}
                                        >
                                            <RefreshCw aria-hidden="true" className="size-3.5" />
                                            {part.kind === 'application'
                                                ? 'Convert to database'
                                                : 'Convert to application'}
                                        </Button>
                                    </div>
                                    <Button type="submit" disabled={processing}>
                                        Save changes
                                    </Button>
                                </div>
                            ) : null}
                        </>
                    )}
                </Form>
            </ServiceSection>

            <Dialog open={deleting} onOpenChange={setDeleting}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete {part.displayName}?</DialogTitle>
                        <DialogDescription>
                            Enter the container name to confirm. Its container is removed the next time the stack
                            starts.
                        </DialogDescription>
                    </DialogHeader>
                    <Form action={`${partURL}/delete`} method="post" className="flex flex-col gap-4">
                        {({ processing }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="confirm_name">Container name</Label>
                                    <Input
                                        id="confirm_name"
                                        name="confirm_name"
                                        placeholder={part.name}
                                        autoComplete="off"
                                        required
                                    />
                                </div>
                                <DialogFooter>
                                    <Button type="button" variant="outline" onClick={() => setDeleting(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" variant="destructive" disabled={processing}>
                                        Permanently delete
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>

            <Dialog open={converting} onOpenChange={setConverting}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>
                            {part.kind === 'application' ? 'Convert to a database?' : 'Convert to an application?'}
                        </DialogTitle>
                        <DialogDescription>
                            The container keeps its name, image, and description. The stack is reparsed on the next
                            save.
                        </DialogDescription>
                    </DialogHeader>
                    <Form action={`${partURL}/convert`} method="post" className="flex flex-col gap-4">
                        {({ processing }) => (
                            <DialogFooter>
                                <Button type="button" variant="outline" onClick={() => setConverting(false)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={processing}>
                                    Convert
                                </Button>
                            </DialogFooter>
                        )}
                    </Form>
                </DialogContent>
            </Dialog>
        </ServiceShell>
    );
}

function SelectField({
    id,
    label,
    value,
    disabled,
    options,
}: {
    id: string;
    label: string;
    value: boolean;
    disabled: boolean;
    options: [string, string][];
}) {
    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor={id}>{label}</Label>
            <select
                id={id}
                name={id}
                defaultValue={value ? 'true' : 'false'}
                disabled={disabled}
                className="border-input h-9 rounded-md border bg-transparent px-3 text-[13px]"
            >
                {options.map(([optionValue, optionLabel]) => (
                    <option key={optionValue} value={optionValue}>
                        {optionLabel}
                    </option>
                ))}
            </select>
        </div>
    );
}
