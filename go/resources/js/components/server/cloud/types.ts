import type { PrivateKeyOption } from '@/components/server/types';

export interface CloudProviderInfo {
    type: string;
    label: string;
    accountUrl: string;
    accountText: string;
}

export interface CloudToken {
    uuid: string;
    name: string;
    description: string;
}

export interface SavedScript {
    id: number;
    name: string;
    script: string;
}

export interface Choice {
    value: string;
    label: string;
    description?: string;
}

/** What every provider form receives next to its own catalog. */
export interface CloudFormProps {
    provider: CloudProviderInfo;
    token: CloudToken;
    limitReached: boolean;
    privateKeys: PrivateKeyOption[];
    selectedKeyId: number;
    canCreateKey: boolean;
    scripts: SavedScript[];
    defaultName: string;
    scanImages: boolean;
}
