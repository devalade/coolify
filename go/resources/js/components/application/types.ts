export interface ShellBreadcrumb {
    label: string;
    href: string;
}

export interface ApplicationSummary {
    uuid: string;
    name: string;
    description: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    domains: string[];
    domainCount: number;
    server: string;
    gitRepository: string;
    gitBranch: string;
    buildPack: string;
}

export interface ApplicationScreen {
    project: { uuid: string; name: string };
    environment: { uuid: string; name: string };
    application: ApplicationSummary;
    canUpdate: boolean;
}

export interface GeneralValues {
    name: string;
    description: string;
    buildPack: string;
    staticImage: string;
    siteType: 'dynamic' | 'static' | 'spa';
    baseDirectory: string;
    publishDirectory: string;
    dockerfileLocation: string;
    dockerComposeLocation: string;
    dockerfileTargetBuild: string;
    installCommand: string;
    buildCommand: string;
    startCommand: string;
    watchPaths: string;
    portsExposes: string;
    portsMappings: string;
    customNetworkAliases: string;
    dockerfile: string;
    dockerImageName: string;
    dockerImageTag: string;
    preDeploymentCommand: string;
    preDeploymentCommandContainer: string;
    postDeploymentCommand: string;
    postDeploymentCommandContainer: string;
    customDockerRunOptions: string;
    customNginxConfiguration: string;
    dockerComposeCustomBuildCommand: string;
    dockerComposeCustomStartCommand: string;
    isBuildServerEnabled: boolean;
    isPreserveRepository: boolean;
}

export interface GeneralOptions {
    isDockerImage: boolean;
    isCompose: boolean;
    isStaticSite: boolean;
    hasDockerfile: boolean;
    canSetBuildCommands: boolean;
    supportsWatchPaths: boolean;
    canChooseBuildPack: boolean;
}

export interface PrivateKeyOption {
    id: number;
    name: string;
    selected: boolean;
}

export interface GitSourceOption {
    id: number;
    type: string;
    name: string;
    subtitle: string;
    current: boolean;
}

export interface AdvancedValues {
    disableBuildCache: boolean;
    injectBuildArgs: boolean;
    includeSourceCommit: boolean;
    includeNetworkHosts: boolean;
    isAutoDeployEnabled: boolean;
    isAutoCancelQueued: boolean;
    isAutoCancelBuilding: boolean;
    isGitSubmodulesEnabled: boolean;
    isGitLfsEnabled: boolean;
    isGitShallowCloneEnabled: boolean;
    isRawComposeDeployment: boolean;
    isConnectToDockerNetwork: boolean;
    isConsistentContainerName: boolean;
    customInternalName: string;
    customContainerNamePrefix: string;
    stopGracePeriod: string;
    rollingUpdateDrainSeconds: number;
    maxRestartCount: number;
    isLogDrainEnabled: boolean;
    isGpuEnabled: boolean;
    gpuDriver: string;
    gpuCount: string;
    gpuDeviceIds: string;
    gpuOptions: string;
    isForceHttpsEnabled: boolean;
    isGzipEnabled: boolean;
    isStripprefixEnabled: boolean;
    certificateResolverMode: 'server' | 'none' | 'custom';
    certificateResolverName: string;
    serverCertificateResolver: string;
    isTraefikProxy: boolean;
    serverSupportsLogDrain: boolean;
}
