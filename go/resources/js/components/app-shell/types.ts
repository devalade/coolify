export interface ShellUser {
    name: string;
    email: string;
    initial: string;
    avatarUrl: string;
}

export interface ShellTeam {
    id: number;
    name: string;
}

export interface ShellDeployment {
    id: number;
    applicationName: string;
    status: string;
    url: string;
}

export interface ShellUpgrade {
    available: boolean;
    currentVersion: string;
    latestVersion: string;
    canUpgrade: boolean;
}

/** The shared prop of every signed-in page, built by handlers/appshell. */
export interface Shell {
    user: ShellUser;
    team: ShellTeam;
    teams: ShellTeam[];
    deployments: ShellDeployment[];
    upgrade: ShellUpgrade;
    changelogUnread: number;
    notificationsEnabled: boolean;
    sponsorshipPopup: boolean;
    dev: boolean;
    cloud: boolean;
    instanceAdmin: boolean;
    teamWide: boolean;
    /** The Terminal entry: an admin or owner of the team. */
    terminalAccess: boolean;
    version: string;
    /** The Admin entry: the root user on Cloud or a development instance. */
    adminLink: boolean;
    /** The Subscription entry on Coolify Cloud, or an empty string. */
    billingLink: string;
    /** The star button of a resource or server page. */
    star: ShellStar | null;
}

export interface ShellStar {
    kind: 'server' | 'application' | 'service' | 'database';
    uuid: string;
    starred: boolean;
}

export interface ChangelogEntry {
    tag_name: string;
    title: string;
    content_html: string;
    published_at: string;
    is_read: boolean;
}

export interface ChangelogResponse {
    entries: ChangelogEntry[];
    unread: number;
}

export interface SearchResult {
    label: string;
    description: string;
    href: string;
    type: string;
}
