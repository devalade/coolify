export interface U06Project {
    uuid: string;
    name: string;
}

export interface U06Environment {
    uuid: string;
    name: string;
}

export interface U06Database {
    uuid: string;
    name: string;
    type: string;
    typeLabel: string;
    status: string;
    statusType: 'success' | 'warning' | 'error' | 'default';
    serverName: string;
    isExited: boolean;
    canStart: boolean;
    description: string;
}

export interface U06Field {
    name: string;
    label: string;
    type: 'text' | 'password' | 'number' | 'textarea';
    value: string;
    placeholder: string;
    hint: string;
    required: boolean;
    readOnly: boolean;
}

export interface U06Access {
    hasAccess: boolean;
    isPublic: boolean;
    publicPort: string;
    publicPortTimeout: string;
    portsMappings: string;
    internalUrl: string | null;
    publicUrl: string | null;
    sslEnabled: boolean;
    sslMode: string;
}

export interface U06Container {
    customDockerRunOptions: string;
    isLogDrainEnabled: boolean;
}

export interface U06InitScript {
    filename: string;
    content: string;
}
