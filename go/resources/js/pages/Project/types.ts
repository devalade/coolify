export interface U03ProjectDetail {
    uuid: string;
    name: string;
    description: string;
    createdAt: string;
}

export interface U03EnvironmentDetail {
    uuid: string;
    name: string;
    description: string;
}

export interface U03ProjectCard extends U03ProjectDetail {
    iconUrl: string | null;
    environmentCount: number;
    resourceCount: number;
    settingsHref: string | null;
    addResourceHref: string | null;
}

export interface U03EnvironmentCard extends U03EnvironmentDetail {
    resourceCount: number;
    href: string;
    settingsHref: string | null;
    addResourceHref: string | null;
}

export interface U03Resource {
    uuid: string;
    name: string;
    type: string;
    typeLabel: string;
    status: string;
    description: string;
    fqdn: string;
    server: string;
    href: string;
}

export interface U03TypeCard {
    id: string;
    name: string;
    description: string;
    documentation: string;
    section: string;
    experimental: boolean;
}

export interface U03WizardServer {
    id: number;
    name: string;
    description: string;
    host: string;
    buildOnly: boolean;
}

export interface U03WizardDestination {
    uuid: string;
    name: string;
    network: string;
    serverName: string;
    swarm: boolean;
}

export interface U03WizardForm {
    imageName: string;
    imageTag: string;
    imageSha256: string;
    dockerfile: string;
    repositoryUrl: string;
    gitBranch: string;
    buildPack: string;
    portsExposes: string;
    name: string;
    image: string;
    /** The deploy keys and Git sources of the private source types (U-04). */
    privateKeys?: { id: number; name: string }[];
    gitSources?: { id: number; name: string; type: string; subtitle: string }[];
    description?: string;
    dockerComposeRaw?: string;
}
