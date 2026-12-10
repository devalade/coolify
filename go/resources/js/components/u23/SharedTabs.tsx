import U23Tabs from '@/components/u23/Tabs';

/** The sections of the shared variables area. Team and server variables need team-wide access. */
export default function SharedTabs({ active, teamWide }: { active: string; teamWide: boolean }) {
    return (
        <U23Tabs
            label="Shared variables"
            active={active}
            tabs={[
                { key: 'overview', label: 'Overview', href: '/shared-variables', show: teamWide },
                { key: 'team', label: 'Team', href: '/shared-variables/team', show: teamWide },
                { key: 'project', label: 'Projects', href: '/shared-variables/projects' },
                { key: 'environment', label: 'Environments', href: '/shared-variables/environments' },
                { key: 'server', label: 'Servers', href: '/shared-variables/servers', show: teamWide },
            ]}
        />
    );
}
