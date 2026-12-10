export interface U08Project {
    uuid: string;
    name: string;
}

export interface U08Environment {
    uuid: string;
    name: string;
}

export interface U08Service {
    uuid: string;
    name: string;
    description: string;
    status: string;
    statusLabel: string;
    statusType: 'success' | 'warning' | 'error';
    serviceType: string;
    documentation: string;
    connectToDockerNetwork: boolean;
    composeParsingVersion: string;
    isContainerLabelEscapeEnabled: boolean;
    isDeployable: boolean;
    canDeploy: boolean;
    canUpdate: boolean;
    canDelete: boolean;
    serverName: string;
}

export interface U08Part {
    uuid: string;
    name: string;
    displayName: string;
    kind: 'application' | 'database';
    image: string;
    status: string;
    statusLabel: string;
    statusType: 'success' | 'warning' | 'error';
    excludeFromStatus: boolean;
    removedFromCompose: boolean;
    href: string;
    fqdn: string;
    isPublic: boolean;
    publicPort: number;
    publicPortTimeout: number;
    humanName: string;
    description: string;
    isGzipEnabled: boolean;
    isStripprefixEnabled: boolean;
    isLogDrainEnabled: boolean;
    isForceHttpsEnabled: boolean;
    isPermanentRedirectEnabled: boolean;
    redirect: string;
    maxRestartCount: number;
    restartCount: number;
    restartLimitReached: boolean;
    noindexDomains: string[];
}

export interface U08DomainRow {
    url: string;
    host: string;
    port: string;
    path: string;
    application: string;
    applicationUuid: string;
    noindex: boolean;
    forceHttps: boolean;
    permanentRedirect: boolean;
    redirect: string;
}

export interface U08StorageVolume {
    uuid: string;
    name: string;
    mountPath: string;
    hostPath: string;
}

export interface U08FileMount {
    uuid: string;
    path: string;
    mountPath: string;
    isDirectory: boolean;
    isHostFile: boolean;
    isReadOnly: boolean;
}

export interface U08StorageGroup {
    uuid: string;
    name: string;
    kind: 'application' | 'database';
    volumes: U08StorageVolume[];
    files: U08FileMount[];
}

export interface U08VolumeBackup {
    uuid: string;
    target: string;
    targetType: string;
    part: string;
    frequency: string;
    enabled: boolean;
    lastStatus: string;
    lastRun: string;
    executions: number;
    canRun: boolean;
}

export interface U08DatabaseBackup {
    uuid: string;
    database: string;
    frequency: string;
    enabled: boolean;
    lastStatus: string;
    lastRun: string;
    executions: number;
    canRun: boolean;
    running: boolean;
}

export interface U08BackupTarget {
    key: string;
    label: string;
    type: string;
    part: string;
    frequency: string;
    scheduled: boolean;
}
