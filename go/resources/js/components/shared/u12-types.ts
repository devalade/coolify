import type { Shell } from '@/components/app-shell/types';
import type { ApplicationScreen } from '@/components/application/types';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';

/** The heading facts of a resource, shared by the three kinds. */
export interface U12ResourceView {
    uuid: string;
    name: string;
    kind: 'application' | 'service' | 'database';
    type: string;
    typeLabel: string;
    status: string;
    statusType: string;
    serverName: string;
    buildPack: string;
    isCompose: boolean;
}

/** The frame of every U-12 page: which shell to use and what it shows. */
export interface U12FrameProps {
    kind: 'application' | 'service' | 'database';
    base: string;
    project: U08Project;
    environment: U08Environment;
    resource: U12ResourceView;
    screen?: ApplicationScreen;
    service?: U08Service;
    canUpdate: boolean;
    canDelete: boolean;
    canDeploy: boolean;
}

export interface U12PageProps {
    shell: Shell;
    frame: U12FrameProps;
}

export interface U12Tag {
    id: number;
    name: string;
}

export interface U12TagsProps {
    assigned: U12Tag[];
    available: U12Tag[];
    canUpdate: boolean;
}

export interface U12LimitsProps {
    limitsCpus: string;
    limitsCpuset: string;
    limitsCpuShares: string;
    limitsMemory: string;
    limitsMemorySwap: string;
    limitsMemorySwappiness: string;
    limitsMemoryReservation: string;
    canUpdate: boolean;
}

export interface U12HealthProps {
    healthCheckEnabled: boolean;
    healthCheckType: string;
    healthCheckCommand: string;
    healthCheckMethod: string;
    healthCheckScheme: string;
    healthCheckHost: string;
    healthCheckPort: string;
    healthCheckPath: string;
    healthCheckReturnCode: number;
    healthCheckResponseText: string;
    healthCheckInterval: number;
    healthCheckTimeout: number;
    healthCheckRetries: number;
    healthCheckStartPeriod: number;
    customHealthcheckFound: boolean;
    canUpdate: boolean;
    isRunning: boolean;
}

export interface U12WebhookProvider {
    key: string;
    name: string;
    url: string;
    description: string;
    secret: string;
}

export interface U12WebhooksProps {
    deployUrl: string;
    apiEnabled: boolean;
    isApplication: boolean;
    mode: 'none' | 'manual' | 'gitlab-app' | 'managed';
    providers: U12WebhookProvider[];
    gitlabAppUrl: string;
    canUpdate: boolean;
}

export interface U12Task {
    uuid: string;
    name: string;
    command: string;
    frequency: string;
    container: string;
    timeout: number;
    useShell: boolean;
    enabled: boolean;
    consecutiveFailures: number;
    disabledReason: string;
    lastStatus: string;
    lastRunAt: string;
}

export interface U12Execution {
    uuid: string;
    status: string;
    startedAt: string;
    finishedAt: string;
    duration: number | null;
    errorDetails: string;
}

export interface U12ExecutionLog {
    uuid: string;
    lines: string[];
    hasMore: boolean;
    page: number;
    hidden: boolean;
}

export interface U12TasksProps {
    tasks: U12Task[];
    containerNames: string[];
    serverTimezone: string;
    canUpdate: boolean;
    canDelete: boolean;
    selected: U12Task | null;
    executions: U12Execution[];
    log: U12ExecutionLog | null;
}

export interface U12DangerProps {
    resourceName: string;
    resourceLabel: string;
    canDelete: boolean;
    serverUnreachable: boolean;
    needsPassword: boolean;
}

export interface U12ServerCard {
    networkId: number;
    networkUuid: string;
    network: string;
    serverId: number;
    serverUuid: string;
    serverName: string;
    status: string;
    statusLabel: string;
    statusType: string;
}

export interface U12AvailableNetwork {
    networkId: number;
    networkUuid: string;
    name: string;
    network: string;
    serverId: number;
    serverName: string;
}

export interface U12ServersProps {
    isApplication: boolean;
    isCompose: boolean;
    canUpdate: boolean;
    primary: U12ServerCard;
    additional: U12ServerCard[];
    available: U12AvailableNetwork[];
    unavailableReason: string;
}

export interface U12CloneTarget {
    networkUuid: string;
    name: string;
    network: string;
    serverName: string;
}

export interface U12EnvironmentChoice {
    uuid: string;
    name: string;
    projectName: string;
    current: boolean;
}

export interface U12OperationsProps {
    name: string;
    label: string;
    targets: U12CloneTarget[];
    environments: U12EnvironmentChoice[];
    canClone: boolean;
    canMove: boolean;
}
