export interface U24Option {
    value: string;
    label: string;
    description?: string;
}

export interface U24Ignore {
    uuid: string;
    vulnerabilityId: string | null;
    package: string | null;
    reason: string;
    expiresAt: string;
    setFor: string;
    teamWide: boolean;
    action: '' | 'remove' | 'team-link';
}

export interface U24Settings {
    scopeType: string;
    scopeUuid: string;
    scopeKey: string;
    canEdit: boolean;
    ignoreOnly: boolean;
    gateMode: string;
    onScanError: string;
    countMedium: string;
    appScanEnabled: boolean;
    buildsByTeam: string;
    scanNewServers: boolean;
    inheritLabels: Record<string, string> | null;
    gateModeOptions: U24Option[];
    onScanErrorOptions: U24Option[];
    countMediumOptions: U24Option[];
    appScanOn: boolean;
    isDockerImage: boolean;
    showsIgnores: boolean;
    showsTeamSettingsLink: boolean;
    ignores: U24Ignore[];
}

export interface U24ServerImageScanning {
    enabled: boolean;
    canUpdate: boolean;
    prepareState: string;
    failedStep: string;
    builtAt: string;
    diskUsed: string;
    hasScannerData: boolean;
    toolVersions: string;
    registries: string;
    costText: string;
    syftTimeout: string;
    grypeTimeout: string;
    cpus: string;
    memoryMb: string;
    timeoutOptions: U24Option[];
    cpuOptions: U24Option[];
    memoryOptions: U24Option[];
    settings: U24Settings;
}
