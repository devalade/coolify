/** The page props of the U-10 shared storage screen. */
export interface U10Project {
    uuid: string;
    name: string;
}

export interface U10Environment {
    uuid: string;
    name: string;
}

export interface U10Resource {
    uuid: string;
    name: string;
    kind: 'application' | 'database';
    status: string;
    statusType: string;
    serverName: string;
    typeLabel: string;
    /** The database type, such as standalone-postgresql; absent for applications. */
    type?: string;
}

export interface U10Volume {
    uuid: string;
    name: string;
    mountPath: string;
    previewSuffix: boolean;
    readOnly: boolean;
    shared: boolean;
    usedByContainers: string[];
}

export interface U10FileMount {
    uuid: string;
    fsPath: string;
    mountPath: string;
    content: string;
    contentTooLarge: boolean;
    isDirectory: boolean;
    isHostFile: boolean;
    readOnly: boolean;
}

export interface U10StoragesPage {
    project: U10Project;
    environment: U10Environment;
    resource: U10Resource;
    canUpdate: boolean;
    isCompose: boolean;
    supportsPreviewSuffix: boolean;
    volumeUnavailableReason: string;
    defaultVolumeName: string;
    defaultDirectorySource: string;
    volumes: U10Volume[];
    files: U10FileMount[];
    directories: U10FileMount[];
}

/** The props of the maintenance screen of an application or a service. */
export interface U10Maintenance {
    isSupported: boolean;
    isEnabled: boolean;
    page: string;
    canUpdate: boolean;
    maxBytes: number;
    unsupportedHint: string;
}
