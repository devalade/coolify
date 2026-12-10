import { Form } from '@inertiajs/react';
import { Globe, Plus } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import ServiceShell, { ServiceEmpty, ServiceSection } from '@/components/service/ServiceShell';
import type { U08DomainRow, U08Environment, U08Part, U08Project, U08Service } from '@/components/service/types';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface DomainsProps {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    rows: U08DomainRow[];
    applications: U08Part[];
}

export default function ServiceDomains({ shell, project, environment, service, rows, applications }: DomainsProps) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;
    const [adding, setAdding] = useState(false);

    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="domains">
            <ServiceSection
                title="Domains"
                description="Each domain routes to one application container of this stack."
                actions={
                    service.canUpdate && applications.length > 0 ? (
                        <Button type="button" size="sm" onClick={() => setAdding(true)}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            Add domain
                        </Button>
                    ) : null
                }
                flush
            >
                {rows.length === 0 ? (
                    <ServiceEmpty
                        title="No domains"
                        description="Add a domain to an application container to route traffic to it."
                    />
                ) : (
                    <div className="overflow-x-auto">
                        <table className="w-full min-w-[64rem] border-collapse text-left">
                            <thead>
                                <tr className="text-muted-foreground border-b text-[11px] font-medium">
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Domain
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Container
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Indexing
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        HTTPS
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Permanent
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 font-medium">
                                        Redirect
                                    </th>
                                    <th scope="col" className="px-4 py-2.5 text-right font-medium">
                                        Actions
                                    </th>
                                </tr>
                            </thead>
                            <tbody>
                                {rows.map((row) => (
                                    <tr key={`${row.applicationUuid}-${row.url}`} className="border-b last:border-b-0">
                                        <td className="px-4 py-3">
                                            <div className="flex min-w-0 items-center gap-2">
                                                <Globe
                                                    aria-hidden="true"
                                                    className="text-muted-foreground size-3.5 shrink-0"
                                                />
                                                <span className="truncate font-mono text-[12px]">{row.url}</span>
                                            </div>
                                        </td>
                                        <td className="text-muted-foreground px-4 py-3 text-[12px]">
                                            {row.application}
                                        </td>
                                        <td className="px-4 py-3">
                                            {service.canUpdate ? (
                                                <ToggleForm
                                                    action={`${base}/domains/toggle`}
                                                    application={row.applicationUuid}
                                                    domain={row.url}
                                                    field="noindex"
                                                    value={!row.noindex}
                                                    label={row.noindex ? 'Index' : 'Noindex'}
                                                />
                                            ) : (
                                                <span className="text-muted-foreground text-[11px]">
                                                    {row.noindex ? 'Noindex' : 'Index'}
                                                </span>
                                            )}
                                        </td>
                                        <td className="px-4 py-3">
                                            {service.canUpdate ? (
                                                <ToggleForm
                                                    action={`${base}/domains/toggle`}
                                                    application={row.applicationUuid}
                                                    domain={row.url}
                                                    field="force_https"
                                                    value={!row.forceHttps}
                                                    label={row.forceHttps ? 'Disable' : 'Force'}
                                                />
                                            ) : (
                                                <span className="text-muted-foreground text-[11px]">
                                                    {row.forceHttps ? 'Forced' : 'Off'}
                                                </span>
                                            )}
                                        </td>
                                        <td className="px-4 py-3">
                                            {service.canUpdate ? (
                                                <ToggleForm
                                                    action={`${base}/domains/toggle`}
                                                    application={row.applicationUuid}
                                                    domain={row.url}
                                                    field="permanent"
                                                    value={!row.permanentRedirect}
                                                    label={row.permanentRedirect ? 'Disable' : 'Enable'}
                                                />
                                            ) : (
                                                <span className="text-muted-foreground text-[11px]">
                                                    {row.permanentRedirect ? 'Permanent' : 'Temporary'}
                                                </span>
                                            )}
                                        </td>
                                        <td className="px-4 py-3">
                                            {service.canUpdate ? (
                                                <Form
                                                    action={`${base}/domains/toggle`}
                                                    method="post"
                                                    className="flex items-center gap-1.5"
                                                >
                                                    {({ processing }) => (
                                                        <>
                                                            <input
                                                                type="hidden"
                                                                name="application"
                                                                value={row.applicationUuid}
                                                            />
                                                            <input type="hidden" name="domain" value={row.url} />
                                                            <input type="hidden" name="field" value="redirect" />
                                                            <select
                                                                name="value"
                                                                defaultValue={row.redirect}
                                                                className="border-input h-7 rounded-md border bg-transparent px-2 text-[11px]"
                                                            >
                                                                <option value="both">Both</option>
                                                                <option value="www">To www</option>
                                                                <option value="non-www">To non-www</option>
                                                            </select>
                                                            <Button
                                                                type="submit"
                                                                variant="ghost"
                                                                size="sm"
                                                                disabled={processing}
                                                            >
                                                                Set
                                                            </Button>
                                                        </>
                                                    )}
                                                </Form>
                                            ) : (
                                                <span className="text-muted-foreground text-[11px]">
                                                    {row.redirect}
                                                </span>
                                            )}
                                        </td>
                                        <td className="px-4 py-3 text-right">
                                            {service.canUpdate ? (
                                                <Form
                                                    action={`${base}/domains/remove`}
                                                    method="post"
                                                    className="inline-flex"
                                                >
                                                    {({ processing }) => (
                                                        <>
                                                            <input
                                                                type="hidden"
                                                                name="application"
                                                                value={row.applicationUuid}
                                                            />
                                                            <input type="hidden" name="domain" value={row.url} />
                                                            <Button
                                                                type="submit"
                                                                variant="ghost"
                                                                size="sm"
                                                                disabled={processing}
                                                            >
                                                                Remove
                                                            </Button>
                                                        </>
                                                    )}
                                                </Form>
                                            ) : null}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}
            </ServiceSection>

            {adding ? (
                <ServiceSection title="Add domain" description="The domain must already point at this server.">
                    <Form
                        action={`${base}/domains`}
                        method="post"
                        onSuccess={() => setAdding(false)}
                        className="flex flex-col gap-4"
                    >
                        {({ processing, errors }) => (
                            <>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="application">Container</Label>
                                    <select
                                        id="application"
                                        name="application"
                                        className="border-input h-9 rounded-md border bg-transparent px-3 text-[13px]"
                                        required
                                    >
                                        {applications.map((application) => (
                                            <option key={application.uuid} value={application.uuid}>
                                                {application.displayName}
                                            </option>
                                        ))}
                                    </select>
                                </div>
                                <div className="flex flex-col gap-1.5">
                                    <Label htmlFor="domain">Domain</Label>
                                    <Input
                                        id="domain"
                                        name="domain"
                                        placeholder="https://app.example.com"
                                        required
                                        autoFocus
                                    />
                                    {errors.domain ? (
                                        <p className="text-destructive text-[11px]">{errors.domain}</p>
                                    ) : null}
                                </div>
                                <div className="flex justify-end gap-2">
                                    <Button type="button" variant="outline" onClick={() => setAdding(false)}>
                                        Cancel
                                    </Button>
                                    <Button type="submit" disabled={processing}>
                                        Add domain
                                    </Button>
                                </div>
                            </>
                        )}
                    </Form>
                </ServiceSection>
            ) : null}
        </ServiceShell>
    );
}

function ToggleForm({
    action,
    application,
    domain,
    field,
    value,
    label,
}: {
    action: string;
    application: string;
    domain: string;
    field: string;
    value: boolean;
    label: string;
}) {
    return (
        <Form action={action} method="post" className="inline-flex">
            {({ processing }) => (
                <>
                    <input type="hidden" name="application" value={application} />
                    <input type="hidden" name="domain" value={domain} />
                    <input type="hidden" name="field" value={field} />
                    <input type="hidden" name="value" value={value ? 'true' : 'false'} />
                    <Button type="submit" variant="ghost" size="sm" disabled={processing}>
                        {label}
                    </Button>
                </>
            )}
        </Form>
    );
}
