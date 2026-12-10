import type { U24Settings } from './u24-types';

export interface U24Call {
    name: string;
    args: string[];
}

export interface U24Button {
    label: string;
    title: string;
    submit: string;
    actions: string[];
    warning: string;
    call: U24Call;
}

export interface U24CardAction {
    key: string;
    type: string;
    sentence: string;
    copy: string | null;
    button: U24Button | null;
}

export interface U24Why {
    title: string;
    display_id: string;
    link: string | null;
    score: string;
    cvss: string | null;
    cvssNote: string | null;
    severity: string;
    signal: string | null;
    exploited: boolean;
    package: string;
    version: string;
}

export interface U24CardRow {
    key: string;
    name: string | null;
    ref: string;
    status: string;
    checking: boolean;
    badge: string | null;
    badgeType: string;
    open: boolean;
    sentence: string;
    attackNote: string | null;
    advice: string | null;
    lines: string[];
    primary: U24CardAction | null;
    mergedWith: string | null;
    why: U24Why[];
    whyMore: number;
    provenance: string | null;
    others: U24CardAction[];
    moreActions: number;
    versionNotes: { text: string; link: string | null }[];
    filter: string | null;
    override: { service: string; from: string; to: string } | null;
}

export interface U24Card {
    status: string;
    checking: boolean;
    badge: string | null;
    badgeType: string;
    header: string | null;
    total: number;
    single: boolean;
    rows: U24CardRow[];
}

export interface U24Finding {
    key: string;
    id: string;
    url: string | null;
    package: string;
    version: string;
    fixedIn: string | null;
    severity: string;
    kev: boolean;
    summary: string;
    likelihood: string | null;
    aliases: { id: string; url: string | null }[];
    base: string | null;
    ignore: { reason: string; until: string | null } | null;
    image: string;
    owner: string;
    neverAllowed: boolean;
}

export interface U24Group {
    key: string;
    package: string;
    version: string;
    type: string;
    image: string;
    owner: string;
    severity: string;
    kev: boolean;
    neverAllowed: boolean;
    fixed: string | null;
    count: number;
    rows: U24Finding[];
}

export interface U24Findings {
    findings: U24Finding[];
    groups: U24Group[];
    grouped: boolean;
    total: number;
    page: number;
    perPage: number;
    lastPage: number;
    findingCount: number;
    shownCount: number;
    stateCounts: Record<string, number>;
    fixStates: Record<string, string>;
    ignoredCount: number;
    imageOptions: string[];
    showsImage: boolean;
    hasFilters: boolean;
    severityOptions: string[];
}

export interface U24Package {
    key: string;
    name: string;
    version: string;
    type: string;
    licenses: string[];
    purl: string;
    image: string;
}

export interface U24Packages {
    items: U24Package[];
    total: number;
    shown: number;
    page: number;
    perPage: number;
    lastPage: number;
    typeOptions: string[];
    imageOptions: string[];
    showsImage: boolean;
    truncated: boolean;
    downloads: { image: string; cyclonedx: string; spdx: string }[];
}

export interface U24Query {
    fixState: string;
    severities: string[];
    images: string[];
    view: string;
    search: string;
    showIgnored: boolean;
    page: number;
    perPage: number;
    packagesSearch: string;
    packageTypes: string[];
    packageImages: string[];
    packagesPage: number;
    packagesPerPage: number;
}

export interface U24Security {
    offState: string;
    serverName: string;
    serverUrl: string | null;
    canUpdate: boolean;
    canIgnoreForTeam: boolean;
    isApplication: boolean;
    isService: boolean;
    card: U24Card | null;
    scanning: boolean;
    checkpoints: { title: string; status: string }[];
    errors: { message: string; detail: string | null }[];
    checkedAt: string | null;
    truncated: boolean;
    findings: U24Findings | null;
    packages: U24Packages | null;
    settings: U24Settings;
    query: U24Query;
    exportBase: string;
}
