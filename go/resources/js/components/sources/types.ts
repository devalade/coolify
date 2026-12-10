export interface SourceOption {
    value: string;
    label: string;
}

export interface SourceKey {
    id: number;
    name: string;
}

export interface SourceResource {
    project: string;
    environment: string;
    name: string;
    repository: string;
    type: string;
    href: string;
}

export interface NewSecret {
    label: string;
    value: string;
}

export interface EndpointChoice {
    options: SourceOption[];
    selected: string;
    useCustom: boolean;
    custom: string;
    canChoose: boolean;
}
