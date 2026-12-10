import type { Shell } from '@/components/app-shell/types';

export interface U09Project {
    uuid: string;
    name: string;
}

export interface U09Environment {
    uuid: string;
    name: string;
}

export interface U09Resource {
    uuid: string;
    name: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    kindLabel: string;
}

export interface U09Link {
    label: string;
    href: string;
    active: boolean;
}

export interface U09Screen {
    type: 'application' | 'service' | 'database' | string;
    project: U09Project;
    environment: U09Environment;
    resource: U09Resource;
    baseHref: string;
    pageHref: string;
    links: U09Link[];
    canView: boolean;
    canUpdate: boolean;
    canManage: boolean;
    canSensitive: boolean;
}

export interface U09Form {
    view: 'normal' | 'dev';
    variables: string;
    variablesPreview: string;
    sortEnabled: boolean;
    buildSecrets: boolean;
    includeDefaults: boolean;
    redactAllInLogs: boolean;
    hasLogSetting: boolean;
    showsSorting: boolean;
    isApplication: boolean;
    supportsPreview: boolean;
    showsHardcoded: boolean;
}

export interface U09Variable {
    id: string;
    kind: 'managed' | 'hardcoded';
    scope: 'production' | 'preview';
    key: string;
    comment: string;
    value: string;
    realValue: string;
    service: string;
    composeType: string;
    references: string[];
    isMultiline: boolean;
    isLiteral: boolean;
    isBuildtime: boolean;
    isRuntime: boolean;
    isRequired: boolean;
    reallyRequired: boolean;
    isShownOnce: boolean;
    isShared: boolean;
    isMagic: boolean;
    isValueHidden: boolean;
    usedByCompose: boolean;
    composeServices: string[];
    composeDefault: string;
    composeRequired: boolean;
    canEditKey: boolean;
    canDelete: boolean;
    legacyEscaping: boolean;
}

export interface U09Filter {
    search: string;
    scope: 'all' | 'production' | 'preview';
    filter: 'all' | 'managed' | 'user' | 'buildtime' | 'runtime' | 'multiline' | 'literal';
    sort: 'default' | 'name_asc' | 'name_desc';
    services: string[];
    service: string;
}

export interface U09Pagination {
    page: number;
    lastPage: number;
    perPage: number;
    total: number;
    from: number;
    to: number;
}

export interface U09SecretManagerToken {
    uuid: string;
    name: string;
    provider: string;
    providerName: string;
}

export interface U09SecretManagerLink {
    provider: string;
    providerName: string;
    tokenName: string;
    summary: string;
    settings: Record<string, string>;
    tokenUuid: string;
}

export interface U09SecretManager {
    link: U09SecretManagerLink | null;
    tokens: U09SecretManagerToken[];
    keys: string[];
    keysLoaded: boolean;
    invalidKeys: string[];
    canViewTokens: boolean;
    canUpdate: boolean;
    dopplerTokenType: string;
}

export interface U09Props {
    shell: Shell;
    screen: U09Screen;
    form: U09Form;
    variables: U09Variable[];
    hardcoded: U09Variable[];
    filter: U09Filter;
    pagination: U09Pagination;
    secretManager: U09SecretManager;
    errors?: Record<string, string>;
}
