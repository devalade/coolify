/** The server summary that every server screen receives from handlers/servers. */
export interface ServerSummary {
    uuid: string;
    name: string;
    description: string;
    ip: string;
    port: number;
    user: string;
    privateKey: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    proxyType: string;
    isLocalhost: boolean;
    isTransferred: boolean;
    canValidate: boolean;
    isFunctional: boolean;
}

export interface PrivateKeyOption {
    id: number;
    uuid: string;
    name: string;
    description: string;
    publicKey: string;
    isActive: boolean;
    isWeak: boolean;
}

export interface ServerRow {
    uuid: string;
    name: string;
    description: string;
    href: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    resourceCount: number;
}

export interface RoleOption {
    value: string;
    label: string;
    description: string;
}
