/** The page props and the endpoint answers of the U-11 runtime screens. */
export interface U11LogsPage {
    kind: 'application' | 'database' | 'service';
    base: string;
    pullRequestId: string;
    service: string;
}

export interface U11Option {
    value: string;
    label: string;
    dot: 'success' | 'warning' | 'error';
    state?: string;
    description?: string;
}

export interface U11Source {
    server: string;
    container: string;
    label: string;
}

export interface U11Selection {
    deployments: U11Option[];
    services: U11Option[];
    deployment: string;
    service: string;
    sources: U11Source[];
    streamKey: string;
}

export interface U11LogsState {
    loaded: boolean;
    canReadLogs: boolean;
    canUpdate: boolean;
    hasServers: boolean;
    showTimestamps: boolean;
    serverErrors: Record<string, string>;
    selection: U11Selection;
}

export interface U11TerminalPage {
    base: string;
}

export interface U11TerminalState {
    loaded: boolean;
    servers: { uuid: string; name: string; terminalEnabled: boolean }[];
    containers: { value: string; label: string }[];
    errors: Record<string, string>;
}

export interface U11MetricsPage {
    base: string;
    availability: '' | 'compose' | 'disabled' | 'stopped';
    interval: number;
    intervals: number[];
    live: boolean;
    serverUuid: string;
}

export interface U11MetricsState {
    interval: number;
    state: 'ok' | 'compose' | 'disabled' | 'stopped' | 'unavailable';
    cpu: [number, number][];
    memory: [number, number][];
    error?: string;
}

export interface U11TrafficPage {
    base: string;
    enabled: boolean;
    range: string;
    serverUuid: string;
}

export interface U11Overview {
    requests: number;
    bytesIn: number;
    bytesOut: number;
    s2xx: number;
    s3xx: number;
    s4xx: number;
    s5xx: number;
    latencyP50: number;
    latencyP95: number;
    latencyP99: number;
    uniqueVisitors: number;
}

export interface U11Bucket {
    bucket: number;
    s2xx: number;
    s3xx: number;
    s4xx: number;
    s5xx: number;
    requests: number;
    bytesIn: number;
    bytesOut: number;
    uniqueVisitors: number;
    p95: number;
}

export interface U11PathRow {
    path: string;
    domain: string | null;
    requests: number;
    bytesOut: number;
    s4xx: number;
    s5xx: number;
    p95: number;
}

export interface U11BreakdownRow {
    value: string;
    requests: number;
    bytesOut: number;
}

export interface U11TrafficState {
    enabled: boolean;
    range: string;
    ipMode: string;
    serverUuid: string;
    overview: U11Overview | null;
    latencyApproximate: boolean;
    uniquesApproximate: boolean;
    topPaths: U11PathRow[];
    breakdowns: Record<string, U11BreakdownRow[]>;
    attribution: string | null;
    series: U11Bucket[];
    error: string;
}
