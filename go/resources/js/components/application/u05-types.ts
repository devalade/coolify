import type { ApplicationScreen } from './types';

export type { ApplicationScreen };

export interface DeploymentOption {
    value: string;
    label: string;
}

export interface DeploymentRow {
    uuid: string;
    status: string;
    statusLabel: string;
    statusType: string;
    isImageScanBlocked: boolean;
    sourceLabel: string;
    sourceKey: string;
    commit: string;
    commitShort: string;
    commitMessage: string;
    commitUrl: string | null;
    serverId: number | null;
    serverName: string;
    pullRequestId: number;
    createdAt: string | null;
    finishedAt: string | null;
    duration: string;
    isWebhook: boolean;
    isApi: boolean;
    isMcp: boolean;
    rollback: boolean;
}

export interface DeploymentList {
    rows: DeploymentRow[];
    count: number;
    page: number;
    lastPage: number;
    perPage: number;
    firstRow: number;
    lastRow: number;
    hasPrev: boolean;
    search: string;
    filters: string[];
    pullRequestId: number | null;
    sort: 'newest' | 'oldest';
    statuses: DeploymentOption[];
    sources: DeploymentOption[];
    servers: DeploymentOption[];
    pullRequests: DeploymentOption[];
}

export interface DeploymentLogLine {
    line: string;
    timestamp: string;
    stderr: boolean;
    hidden: boolean;
    command: boolean;
}

export interface ImageScanGate {
    result: Record<string, unknown>;
    blocked: boolean;
    action: string | null;
}

export interface DeploymentView {
    uuid: string;
    status: string;
    statusLabel: string;
    statusType: string;
    isImageScanBlocked: boolean;
    sourceLabel: string;
    commit: string;
    commitShort: string;
    commitMessage: string;
    commitUrl: string | null;
    serverName: string;
    createdAt: string | null;
    finishedAt: string | null;
    duration: string;
    pullRequestId: number;
    isDone: boolean;
    isQueued: boolean;
    lines: DeploymentLogLine[];
    imageScanGate: ImageScanGate | null;
    canCancel: boolean;
    canForceStart: boolean;
    canDeployAnyway: boolean;
    canDownloadAllLogs: boolean;
    debugEnabled: boolean;
    canToggleDebug: boolean;
}

export interface PreviewSettings {
    isPreviewDeploymentsEnabled: boolean;
    isPrDeploymentsPublic: boolean;
}

export interface PreviewRow {
    id: number;
    pullRequestId: number;
    pullRequestUrl: string;
    domains: string[];
    status: string;
    statusLabel: string;
    statusType: string;
    dockerTag: string;
    isStopped: boolean;
    deploymentsHref: string;
    dockerTagEditable: boolean;
}

export interface PreviewsView {
    isGitBased: boolean;
    isDockerImage: boolean;
    isCompose: boolean;
    hasAdditionalServer: boolean;
    serverName: string;
    previewTemplate: string;
    generatedTemplate: string;
    previews: PreviewRow[];
    canUpdate: boolean;
    canDeploy: boolean;
    canDelete: boolean;
}

export interface RollbackImage {
    tag: string;
    createdAt: string | null;
    isCurrent: boolean;
    source: 'local' | 'registry';
    rollbackable: boolean;
    isPullRequest: boolean;
    isCommit: boolean;
}

export interface RollbackView {
    images: RollbackImage[];
    current: string | null;
    imagesToKeep: number;
    retentionDisabled: boolean;
    canUpdate: boolean;
    canDeploy: boolean;
    loadError: string;
}
