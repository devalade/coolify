import type { ReactNode } from 'react';
import { usePage } from '@inertiajs/react';

import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import U10DatabaseShell from '@/components/database/u10-database-shell';
import ServiceShell, { type U08Tab } from '@/components/service/ServiceShell';
import type { DatabaseSection } from '@/pages/Project/Database/parts';

import type { U12FrameProps } from './u12-types';

export type U12Section =
    | 'servers'
    | 'scheduled-tasks'
    | 'webhooks'
    | 'healthcheck'
    | 'resource-limits'
    | 'resource-operations'
    | 'tags'
    | 'vulnerabilities'
    | 'danger';

function serviceTab(section: U12Section): U08Tab {
    switch (section) {
        case 'scheduled-tasks':
        case 'webhooks':
        case 'resource-operations':
        case 'tags':
        case 'vulnerabilities':
        case 'danger':
            return section;
        default:
            return 'general';
    }
}

function databaseSection(section: U12Section): DatabaseSection {
    switch (section) {
        case 'servers':
        case 'webhooks':
        case 'resource-limits':
        case 'resource-operations':
        case 'tags':
        case 'vulnerabilities':
        case 'danger':
            return section;
        default:
            return 'general';
    }
}

/**
 * The resource frame of a shared U-12 screen: it picks the application, service,
 * or database shell by the kind of the resource, so every section keeps the
 * heading and the settings sidebar of the resource it belongs to.
 */
export default function U12Frame({
    frame,
    section,
    children,
}: {
    frame: U12FrameProps;
    section: U12Section;
    children: ReactNode;
}) {
    const { shell } = usePage<{ shell: Shell }>().props;

    if (frame.kind === 'application' && frame.screen) {
        return (
            <ApplicationShell screen={frame.screen} active={section}>
                {children}
            </ApplicationShell>
        );
    }
    if (frame.kind === 'service' && frame.service) {
        return (
            <ServiceShell
                shell={shell}
                project={frame.project}
                environment={frame.environment}
                service={frame.service}
                active={serviceTab(section)}
            >
                {children}
            </ServiceShell>
        );
    }

    return (
        <U10DatabaseShell
            shell={shell}
            project={frame.project}
            environment={frame.environment}
            database={{
                uuid: frame.resource.uuid,
                name: frame.resource.name,
                kind: 'database',
                status: frame.resource.status,
                statusType: frame.resource.statusType,
                serverName: frame.resource.serverName,
                typeLabel: frame.resource.typeLabel,
                type: frame.resource.type,
            }}
            active={databaseSection(section)}
        >
            {children}
        </U10DatabaseShell>
    );
}
