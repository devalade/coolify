import { Form, Link } from '@inertiajs/react';
import { Database, ExternalLink, FileCode2, Grid2x2, Play, RotateCcw, Square, Trash2 } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import ServiceShell, { ServiceEmpty, ServiceSection, ServiceStatusBadge } from '@/components/service/ServiceShell';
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

interface ConfigurationProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    parts: U08Part[];
}

export default function ServiceConfiguration({ shell, project, environment, service, parts }: ConfigurationProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;
    const running = service.status.includes('running');
    const [deleting, setDeleting] = useState(false);

    const actions = (
        <>
            {service.canDeploy ? (
                <>
                    {running ? (
                        <Form action={`${base}/restart`} method="post">
                            {({ processing }) => (
                                <Button type="submit" disabled={processing}>
                                    <RotateCcw aria-hidden="true" className="size-3.5" />
                                    Restart
                                </Button>
                            )}
                        </Form>
                    ) : (
                        <Form action={`${base}/start`} method="post">
                            {({ processing }) => (
                                <Button type="submit" disabled={processing}>
                                    <Play aria-hidden="true" className="size-3.5" />
                                    Deploy
                                </Button>
                            )}
                        </Form>
                    )}
                    <Form action={`${base}/stop`} method="post">
                        {({ processing }) => (
                            <>
                                <input type="hidden" name="docker_cleanup" value="true" />
                                <Button type="submit" variant="outline" disabled={processing}>
                                    <Square aria-hidden="true" className="size-3.5" />
                                    Stop
                                </Button>
                            </>
                        )}
                    </Form>
                </>
            ) : null}
        </>
    );

    return (
        <ServiceShell
            shell={shell}
            project={project}
            environment={environment}
            service={service}
            active="general"
            actions={actions}
        >
            <ServiceSection
                title="Service details"
                description="The identity, Compose configuration, and network of this stack."
                actions={
                    <>
                        <a
                            href={service.documentation}
                            target="_blank"
                            rel="noreferrer"
                            className={buttonVariants({ variant: 'outline', size: 'sm' })}
                        >
                            Documentation
                            <ExternalLink aria-hidden="true" className="size-3.5" />
                        </a>
                        {service.canUpdate ? (
                            <Link
                                href={`${base}/compose`}
                                className={buttonVariants({ variant: 'outline', size: 'sm' })}
                            >
                                <FileCode2 aria-hidden="true" className="size-3.5" />
                                Edit Compose file
                            </Link>
                        ) : null}
                    </>
                }
            >
                <Form action={base} method="post" className="flex flex-col gap-4">
                    {({ processing, errors }) => (
                        <>
                            <div className="grid gap-4 lg:grid-cols-2">
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="name">Service name</Label>
                                    <Input
                                        id="name"
                                        name="name"
                                        defaultValue={service.name}
                                        required
                                        disabled={!service.canUpdate}
                                    />
                                    {errors.name ? <p className="text-destructive text-[11px]">{errors.name}</p> : null}
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="description">Description</Label>
                                    <Input
                                        id="description"
                                        name="description"
                                        defaultValue={service.description}
                                        disabled={!service.canUpdate}
                                    />
                                </div>
                            </div>

                            <div className="flex max-w-md flex-col gap-1.5">
                                <Label htmlFor="connect_to_docker_network">Predefined network</Label>
                                <select
                                    id="connect_to_docker_network"
                                    name="connect_to_docker_network"
                                    defaultValue={service.connectToDockerNetwork ? 'true' : 'false'}
                                    disabled={!service.canUpdate}
                                    className="border-input focus-visible:border-ring focus-visible:ring-ring/50 h-9 rounded-md border bg-transparent px-3 text-[13px] shadow-xs outline-none focus-visible:ring-[3px]"
                                >
                                    <option value="false">Use the stack network only</option>
                                    <option value="true">Connect to the predefined Coolify network</option>
                                </select>
                                <p className="text-muted-foreground text-[11px]">
                                    Whether this Compose stack joins Coolify&apos;s predefined network.
                                </p>
                            </div>

                            {service.canUpdate ? (
                                <div className="flex justify-end">
                                    <Button type="submit" disabled={processing}>
                                        Save changes
                                    </Button>
                                </div>
                            ) : null}
                        </>
                    )}
                </Form>
            </ServiceSection>

            <ServiceSection
                title="Compose resources"
                description="The applications and databases defined in this service."
                flush
            >
                {parts.length === 0 ? (
                    <ServiceEmpty
                        title="No compose resources"
                        description="No applications or databases are defined in this Docker Compose file."
                    />
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full min-w-[44rem] border-collapse text-left">
                            <thead>
                                <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Resource
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Image
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Status
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 text-right font-medium">
                                        Actions
                                    </th>
                                </tr>
                            </thead>
                            <tbody>
                                {parts.map((part) => (
                                    <tr key={`${part.kind}-${part.uuid}`} className="border-b last:border-b-0">
                                        <td className="px-4 py-3">
                                            <div className="flex min-w-0 items-center gap-3">
                                                <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                                    {part.kind === 'database' ? (
                                                        <Database aria-hidden="true" className="size-4" />
                                                    ) : (
                                                        <Grid2x2 aria-hidden="true" className="size-4" />
                                                    )}
                                                </span>
                                                <div className="min-w-0">
                                                    <Link
                                                        href={part.href}
                                                        className="block truncate text-[13px] font-semibold hover:underline"
                                                    >
                                                        {part.displayName}
                                                    </Link>
                                                    {part.fqdn ? (
                                                        <p className="text-muted-foreground truncate text-[11px]">
                                                            {part.fqdn}
                                                        </p>
                                                    ) : null}
                                                </div>
                                            </div>
                                        </td>
                                        <td className="text-muted-foreground px-4 py-3 font-mono text-[11px]">
                                            {part.image || '-'}
                                        </td>
                                        <td className="px-4 py-3">
                                            {part.removedFromCompose ? (
                                                <span className="text-destructive text-[11px] font-medium">
                                                    Not in Compose file
                                                </span>
                                            ) : (
                                                <ServiceStatusBadge status={part.statusLabel} type={part.statusType} />
                                            )}
                                        </td>
                                        <td className="px-4 py-3 text-right">
                                            <Link
                                                href={part.href}
                                                className={buttonVariants({ variant: 'ghost', size: 'sm' })}
                                            >
                                                Settings
                                            </Link>
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </ServiceSection>

            {service.canDelete ? (
                <ServiceSection
                    title="Danger zone"
                    description="The containers, volumes, and configuration directory are removed from the server."
                >
                    <div className="flex flex-wrap items-center justify-between gap-3">
                        <p className="text-muted-foreground max-w-xl text-[12px]">
                            Deleting this service stops its containers and permanently removes the stack from Coolify.
                        </p>
                        <Button type="button" variant="destructive" onClick={() => setDeleting(true)}>
                            <Trash2 aria-hidden="true" className="size-3.5" />
                            Delete service
                        </Button>
                    </div>
                </ServiceSection>
            ) : null}

            <Dialog open={deleting} onOpenChange={setDeleting}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete {service.name}?</DialogTitle>
                        <DialogDescription>
                            Enter the service name to confirm. The containers, volumes, and configuration directory are
                            removed from the server.
                        </DialogDescription>
                    </DialogHeader>
                    <Form action={`${base}/delete`} method="post" className="flex flex-col gap-4">
                        {({ processing }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="confirm_name">Service name</Label>
                                    <Input
                                        id="confirm_name"
                                        name="confirm_name"
                                        placeholder={service.name}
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
        </ServiceShell>
    );
}
