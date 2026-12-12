/**
 * The deploy canvas model, free of the DOM: step types, flow rules, storage.
 * A flow is a tree: Start, then Servers, then one line per resource (a source
 * step and the settings after it), and every line ends in the one Deploy step.
 */

import { isRecord } from './api';
import type { View } from './geometry';
import {
    listBranches,
    listDestinations,
    listEnvironments,
    listGithubApps,
    listKeys,
    createEnvironment,
    createProject,
    listProjects,
    listRepositories,
    listServers,
    type ListRef,
    type Option,
} from './lists';

// ── Settings ───────────────────────────────────────────────────────────
export const LOG_POLL_MS = 2000;
export const STORE = 'coolify-canvas';

export type NodeType =
    | 'start'
    | 'server'
    | 'git'
    | 'image'
    | 'dockerfile'
    | 'service'
    | 'database'
    | 'build'
    | 'env'
    | 'domain'
    | 'deploy';

export type Stage = 'start' | 'infra' | 'source' | 'config' | 'ship';
export type ResourceKind = 'application' | 'service' | 'database';
export type NodeData = Record<string, string>;

export interface FlowNode {
    id: string;
    type: NodeType;
    x: number;
    y: number;
    data: NodeData;
}

export interface FlowEdge {
    from: string;
    to: string;
}

export interface Flow {
    nodes: FlowNode[];
    edges: FlowEdge[];
}

interface FieldBase {
    key: string;
    label: string;
    required?: boolean;
    show?: (data: NodeData) => boolean;
    /** A change empties the fields after it that load from this one. */
    rerender?: boolean;
    after?: (data: NodeData) => void;
    value?: string;
    /** Never written to localStorage: always, or when the test says the value is one. */
    secret?: boolean | ((value: string) => boolean);
}

export interface NoteField {
    kind: 'note';
    key: string;
    label: string;
    text: string;
    show?: undefined;
}
export interface SegmentedField extends FieldBase {
    kind: 'segmented';
    options: Option[];
}
export interface SelectField extends FieldBase {
    kind: 'select';
    options?: Option[];
    /** The list the select loads from; null while the field above it is empty. */
    load?: (data: NodeData) => ListRef | null;
    /** The default entry ("Default"), a real choice rather than a placeholder. */
    optional?: string;
    /** Takes its option when it has exactly one. */
    only?: boolean;
    /** A "New …" row that creates one and selects it. */
    add?: AddRow;
}
export interface TextField extends FieldBase {
    kind: 'text';
    placeholder?: string;
    mono?: boolean;
}
export interface TextareaField extends FieldBase {
    kind: 'textarea';
    placeholder?: string;
    mono?: boolean;
    rows?: number;
}
export type Field = NoteField | SegmentedField | SelectField | TextField | TextareaField;

export interface AddRow {
    label: string;
    placeholder: string;
    /** The cache key of the list that holds the new entry. */
    list: (data: NodeData) => string;
    create: (name: string, data: NodeData) => Promise<string>;
}

export interface StepType {
    title: string;
    sub: string;
    stage: Stage;
    kind?: ResourceKind;
    /** The source steps a settings step can follow, by kind or by type. */
    for?: string[];
    fields: Field[];
}

// ── Option lists ───────────────────────────────────────────────────────
export const BUILD_PACKS: Option[] = [
    ['railpack', 'Railpack'],
    ['nixpacks', 'Nixpacks', 'Deprecated'],
    ['static', 'Static'],
    ['dockerfile', 'Dockerfile'],
    ['dockercompose', 'Docker Compose'],
];

/** The PostgreSQL images of the New resource page. */
export const POSTGRES_IMAGES: Option[] = [
    ['postgres:18-alpine', 'PostgreSQL 18'],
    ['postgres:17-alpine', 'PostgreSQL 17'],
    ['postgres:16-alpine', 'PostgreSQL 16'],
    ['supabase/postgres:17.4.1.032', 'Supabase PostgreSQL'],
    ['postgis/postgis:17-3.5-alpine', 'PostGIS'],
    ['pgvector/pgvector:pg18', 'PGVector 18'],
    ['pgvector/pgvector:pg17', 'PGVector 17'],
];

export const DATABASES: Option[] = [
    ['postgresql', 'PostgreSQL'],
    ['mysql', 'MySQL'],
    ['mariadb', 'MariaDB'],
    ['mongodb', 'MongoDB'],
    ['redis', 'Redis'],
    ['keydb', 'KeyDB'],
    ['dragonfly', 'Dragonfly'],
    ['clickhouse', 'ClickHouse'],
    ['sqlite', 'SQLite'],
];

// ── What the page gives the canvas ─────────────────────────────────────
export interface CanvasConfig {
    /** One-click service templates: [key, name]. */
    serviceTemplates: Array<[string, string]>;
    /** Logos of public/svgs/resources, by name. */
    resourceLogos: Record<string, string>;
    /** Service template logos: key -> [logo URL, CDN fallback URL]. */
    serviceLogos: Record<string, [string, string]>;
}

let config: CanvasConfig = { serviceTemplates: [], resourceLogos: {}, serviceLogos: {} };

export function configureCanvas(next: CanvasConfig): void {
    config = next;
}

export interface Logo {
    src: string;
    dark: string | null;
    fallback: string | null;
    padded: boolean;
}

const resourceLogoUrl = (name: string): string => config.resourceLogos[name] ?? `/svgs/resources/${name}.svg`;
const resourceLogo = (name: string, hasDark = false): Logo => ({
    src: resourceLogoUrl(name),
    dark: hasDark ? resourceLogoUrl(`${name}-dark`) : null,
    fallback: null,
    padded: false,
});
const DATABASE_LOGOS: Record<string, string> = { postgresql: 'postgres' };

function serviceLogo(key: string): Logo | null {
    const logo = config.serviceLogos[key];

    return logo === undefined ? null : { src: logo[0], dark: null, fallback: logo[1], padded: true };
}

/** The logo of a source step: the one the New resource page shows for what it creates, or null for the glyph. */
export function logoOf(node: FlowNode): Logo | null {
    const d = node.data;
    switch (node.type) {
        case 'git':
            if (d.buildPack === 'dockerfile') {
                return resourceLogo('dockerfile');
            }
            if (d.buildPack === 'dockercompose') {
                return resourceLogo('docker-compose');
            }
            if (d.mode === 'github') {
                return resourceLogo('github-app', true);
            }

            return resourceLogo(d.mode === 'key' ? 'deploy-key' : 'public-repo');
        case 'image':
            return resourceLogo('docker-image');
        case 'dockerfile':
            return resourceLogo('dockerfile');
        case 'service':
            if (d.mode === 'compose') {
                return resourceLogo('docker-compose');
            }

            return d.type === undefined || d.type === '' ? null : serviceLogo(d.type);
        case 'database': {
            const engine = d.engine;
            if (engine === undefined || engine === '') {
                return null;
            }

            return resourceLogo(DATABASE_LOGOS[engine] ?? engine, engine === 'keydb' || engine === 'dragonfly');
        }
        default:
            return null;
    }
}

const templateOptions = (): Option[] => config.serviceTemplates.map(([key, name]) => [key, name] as const);

// ── Step types ─────────────────────────────────────────────────────────
const notDeployKey = (d: NodeData) => d.mode !== 'github';

export const TYPES: Record<NodeType, StepType> = {
    start: {
        title: 'Start',
        sub: 'Which project and environment',
        stage: 'start',
        fields: [
            {
                key: 'project',
                label: 'Project',
                kind: 'select',
                load: () => listProjects(),
                rerender: true,
                required: true,
                add: {
                    label: 'New project',
                    placeholder: 'Project name',
                    list: () => 'projects',
                    create: createProject,
                },
            },
            {
                key: 'environment',
                label: 'Environment',
                kind: 'select',
                load: (d) => listEnvironments(d.project),
                required: true,
                only: true,
                add: {
                    label: 'New environment',
                    placeholder: 'Environment name',
                    list: (d) => `envs:${d.project ?? ''}`,
                    create: (name, d) => createEnvironment(d.project ?? '', name),
                },
            },
        ],
    },
    server: {
        title: 'Server',
        sub: 'Where it runs',
        stage: 'infra',
        fields: [
            {
                key: 'server',
                label: 'Server',
                kind: 'select',
                load: () => listServers(),
                rerender: true,
                required: true,
                only: true,
            },
            {
                key: 'destination',
                label: 'Network',
                kind: 'select',
                load: (d) => listDestinations(d.server),
                optional: 'Default',
            },
        ],
    },
    git: {
        title: 'Git repository',
        sub: 'Build from source',
        stage: 'source',
        kind: 'application',
        fields: [
            {
                key: 'mode',
                label: 'Access',
                kind: 'segmented',
                options: [
                    ['public', 'Public'],
                    ['github', 'GitHub app'],
                    ['key', 'Deploy key'],
                ],
                rerender: true,
                value: 'public',
            },
            {
                key: 'repository',
                label: 'Repository URL',
                kind: 'text',
                placeholder: 'https://github.com/coollabsio/coolify-examples',
                show: notDeployKey,
                required: true,
                secret: (value) => /^\w+:\/\/[^/]*@/.test(value),
            },
            {
                key: 'ghApp',
                label: 'GitHub app',
                kind: 'select',
                load: () => listGithubApps(),
                show: (d) => d.mode === 'github',
                rerender: true,
                required: true,
            },
            {
                key: 'ghRepo',
                label: 'Repository',
                kind: 'select',
                load: (d) => listRepositories(d.ghApp),
                show: (d) => d.mode === 'github',
                rerender: true,
                required: true,
            },
            {
                key: 'key',
                label: 'Deploy key',
                kind: 'select',
                load: () => listKeys(),
                show: (d) => d.mode === 'key',
                required: true,
            },
            {
                key: 'branch',
                label: 'Branch',
                kind: 'text',
                placeholder: 'main',
                value: 'main',
                show: notDeployKey,
                required: true,
            },
            {
                key: 'ghBranch',
                label: 'Branch',
                kind: 'select',
                load: (d) => listBranches(d.ghApp, d.ghRepo),
                show: (d) => d.mode === 'github',
                required: true,
            },
            {
                key: 'buildPack',
                label: 'Build pack',
                kind: 'select',
                options: BUILD_PACKS,
                value: 'railpack',
                required: true,
            },
            { key: 'ports', label: 'Port', kind: 'text', placeholder: '3000', value: '3000' },
            { key: 'name', label: 'Name', kind: 'text', placeholder: 'Optional' },
        ],
    },
    image: {
        title: 'Docker image',
        sub: 'Run a prebuilt image',
        stage: 'source',
        kind: 'application',
        fields: [
            { key: 'image', label: 'Image', kind: 'text', placeholder: 'nginx', required: true },
            { key: 'tag', label: 'Tag', kind: 'text', placeholder: 'latest, or the tag in the image' },
            { key: 'ports', label: 'Port', kind: 'text', placeholder: '80', value: '80' },
            { key: 'name', label: 'Name', kind: 'text', placeholder: 'Optional' },
        ],
    },
    dockerfile: {
        title: 'Dockerfile',
        sub: 'Build from a Dockerfile',
        stage: 'source',
        kind: 'application',
        fields: [
            {
                key: 'dockerfile',
                label: 'Dockerfile',
                kind: 'textarea',
                placeholder: 'FROM nginx:alpine\nCOPY . /usr/share/nginx/html',
                required: true,
            },
            { key: 'ports', label: 'Port', kind: 'text', placeholder: '80', value: '80' },
            { key: 'name', label: 'Name', kind: 'text', placeholder: 'Optional' },
        ],
    },
    service: {
        title: 'Service',
        sub: 'One-click template or compose',
        stage: 'source',
        kind: 'service',
        fields: [
            {
                key: 'mode',
                label: 'From',
                kind: 'segmented',
                options: [
                    ['template', 'Template'],
                    ['compose', 'Compose'],
                ],
                rerender: true,
                value: 'template',
            },
            {
                key: 'type',
                label: 'Template',
                kind: 'select',
                load: () => ({ key: 'templates', fetch: () => Promise.resolve(templateOptions()) }),
                show: (d) => d.mode !== 'compose',
                required: true,
            },
            {
                key: 'compose',
                label: 'docker-compose.yml',
                kind: 'textarea',
                placeholder: 'services:\n  app:\n    image: nginx',
                show: (d) => d.mode === 'compose',
                required: true,
                secret: true,
            },
            { key: 'name', label: 'Name', kind: 'text', placeholder: 'Optional' },
        ],
    },
    database: {
        title: 'Database',
        sub: 'A managed database',
        stage: 'source',
        kind: 'database',
        fields: [
            {
                key: 'engine',
                label: 'Engine',
                kind: 'select',
                options: DATABASES,
                value: 'postgresql',
                required: true,
                // A new engine starts with its default image (PostgreSQL: PostgreSQL 18).
                after: (d) => {
                    d.image = d.engine === 'postgresql' ? (POSTGRES_IMAGES[0]?.[0] ?? '') : '';
                },
            },
            {
                key: 'image',
                label: 'Image',
                kind: 'select',
                options: POSTGRES_IMAGES,
                value: POSTGRES_IMAGES[0]?.[0] ?? '',
                show: (d) => d.engine === 'postgresql',
                required: true,
            },
            {
                key: 'image',
                label: 'Image',
                kind: 'text',
                placeholder: 'Default for the engine',
                show: (d) => d.engine !== 'postgresql',
            },
            { key: 'name', label: 'Name', kind: 'text', placeholder: 'Optional' },
        ],
    },
    build: {
        title: 'Build settings',
        sub: 'Directories and commands',
        stage: 'config',
        for: ['git'],
        fields: [
            { key: 'base_directory', label: 'Base directory', kind: 'text', placeholder: '/' },
            { key: 'publish_directory', label: 'Publish directory', kind: 'text', placeholder: '/dist' },
            { key: 'install_command', label: 'Install command', kind: 'text', placeholder: 'Detected' },
            { key: 'build_command', label: 'Build command', kind: 'text', placeholder: 'Detected' },
            { key: 'start_command', label: 'Start command', kind: 'text', placeholder: 'Detected' },
        ],
    },
    env: {
        title: 'Environment variables',
        sub: 'KEY=value, one per line',
        stage: 'config',
        for: ['application', 'service'],
        fields: [
            {
                key: 'vars',
                label: 'Variables',
                kind: 'textarea',
                placeholder: 'NODE_ENV=production\nAPI_URL=https://api.example.com',
                required: true,
                mono: true,
                secret: true,
            },
        ],
    },
    domain: {
        title: 'Domains',
        sub: 'Your own public addresses',
        stage: 'config',
        for: ['git', 'image', 'dockerfile'],
        fields: [
            {
                key: 'domains',
                label: 'Domains',
                kind: 'textarea',
                placeholder: 'https://app.example.com',
                required: true,
                mono: true,
                rows: 2,
            },
            {
                key: 'note',
                label: '',
                kind: 'note',
                text: 'Without this step, Coolify makes an address from the server’s wildcard domain (or sslip.io).',
            },
        ],
    },
    deploy: {
        title: 'Deploy',
        sub: 'Save or deploy every resource',
        stage: 'ship',
        fields: [],
    },
};

export const PALETTE: Array<[string, NodeType[]]> = [
    ['Infrastructure', ['server']],
    ['Source', ['git', 'image', 'dockerfile', 'service', 'database']],
    ['Configure', ['build', 'env', 'domain']],
];

// ── Small helpers ──────────────────────────────────────────────────────
export function uid(): string {
    return Math.random().toString(36).slice(2, 10);
}

/** A value read from localStorage; callers narrow it. */
export function load(key: string): unknown {
    try {
        const raw = localStorage.getItem(`${STORE}:${key}`);

        return raw === null ? null : (JSON.parse(raw) as unknown);
    } catch {
        return null;
    }
}

export function save(key: string, value: unknown): void {
    try {
        localStorage.setItem(`${STORE}:${key}`, JSON.stringify(value));
    } catch {
        // A full or blocked storage keeps the canvas working.
    }
}

export const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));

/** "KEY=value" lines to [{ key, value }]: skips blanks and # comments, strips quotes. */
export function parseEnvVars(input: string): Array<{ key: string; value: string }> {
    return input
        .split('\n')
        .map((line) => line.trim())
        .filter((line) => line !== '' && !line.startsWith('#') && line.includes('='))
        .map((line) => {
            const i = line.indexOf('=');

            return {
                key: line.slice(0, i).trim(),
                value: line
                    .slice(i + 1)
                    .trim()
                    .replace(/^(['"])(.*)\1$/, '$2'),
            };
        });
}

export const domainList = (input: string): string =>
    input
        .split(/[\n,]/)
        .map((value) => value.trim())
        .filter((value) => value !== '')
        .join(',');

/** "nginx:alpine" to nginx + alpine; "ghcr.io:443/a/b@sha256:..." to the digest tag (Coolify's "sha256-..." form). A tag in the image wins over the Tag field. */
export function splitImage(image: string, tagField: string | undefined): { name: string; tag: string } {
    let name = image.trim();
    let tag = '';
    const at = name.indexOf('@sha256:');
    if (at >= 0) {
        tag = `sha256-${name.slice(at + 8)}`;
        name = name.slice(0, at);
    } else {
        const colon = name.lastIndexOf(':');
        if (colon > name.lastIndexOf('/')) {
            tag = name.slice(colon + 1);
            name = name.slice(0, colon);
        }
    }

    const field = (tagField ?? '').trim();

    return { name, tag: tag !== '' ? tag : field !== '' ? field : 'latest' };
}

// ── Flow state ─────────────────────────────────────────────────────────
/** Every flow ends in one Deploy step. Resource lines reach it on their own, so edges into it are dropped. */
export function withDeploy(flow: Flow): Flow {
    const nodes = flow.nodes.some((n) => n.type === 'deploy')
        ? flow.nodes
        : [...flow.nodes, { id: 'deploy', type: 'deploy' as const, x: 1240, y: 160, data: {} }];
    const deployIds = new Set(nodes.filter((n) => n.type === 'deploy').map((n) => n.id));

    return { nodes, edges: flow.edges.filter((e) => !deployIds.has(e.to) && !deployIds.has(e.from)) };
}

/** Every deploy needs a server, so a new canvas has one, already connected (id 'server': it cannot be removed). */
export const fresh = (): Flow =>
    withDeploy({
        nodes: [
            { id: 'start', type: 'start', x: 80, y: 160, data: {} },
            { id: 'server', type: 'server', x: 456, y: 160, data: {} },
        ],
        edges: [{ from: 'start', to: 'server' }],
    });

export interface Target {
    project: string;
    environment: string;
}

/** The environment that opened the canvas (?project=...&environment=...), or null. Both values must look like UUIDs. */
export function targetFrom(search: string): Target | null {
    const params = new URLSearchParams(search);
    const project = params.get('project');
    const environment = params.get('environment');
    const valid = (value: string | null): value is string => value !== null && /^[A-Za-z0-9_-]+$/.test(value);

    return valid(project) && valid(environment) ? { project, environment } : null;
}

/** The Start step targets that environment, also in a flow restored from an earlier visit. */
export function withTarget(flow: Flow, target: Target | null): Flow {
    if (target === null) {
        return flow;
    }

    return {
        ...flow,
        nodes: flow.nodes.map((n) =>
            n.type === 'start' ? { ...n, data: { project: target.project, environment: target.environment } } : n,
        ),
    };
}

/** Secret fields stay in memory only; they are never written to localStorage. */
export function withoutSecrets(flow: Flow): Flow {
    return {
        ...flow,
        nodes: flow.nodes.map((n) => {
            const data = { ...n.data };
            for (const field of TYPES[n.type]?.fields ?? []) {
                if (field.kind === 'note' || field.secret === undefined) {
                    continue;
                }
                const value = data[field.key];
                if (
                    field.secret === true ||
                    (typeof field.secret === 'function' && value !== undefined && value !== '' && field.secret(value))
                ) {
                    delete data[field.key];
                }
            }

            return { ...n, data };
        }),
    };
}

const isNodeType = (value: unknown): value is NodeType => typeof value === 'string' && value in TYPES;

function readNode(value: unknown): FlowNode | null {
    if (!isRecord(value) || typeof value.id !== 'string' || !isNodeType(value.type)) {
        return null;
    }
    const data: NodeData = {};
    if (isRecord(value.data)) {
        for (const [key, entry] of Object.entries(value.data)) {
            if (typeof entry === 'string') {
                data[key] = entry;
            }
        }
    }

    return {
        id: value.id,
        type: value.type,
        x: typeof value.x === 'number' ? value.x : 0,
        y: typeof value.y === 'number' ? value.y : 0,
        data,
    };
}

/** A flow read from storage, with the nodes and edges it must have; anything else is a fresh canvas. */
export function readFlow(value: unknown): Flow {
    if (!isRecord(value) || !Array.isArray(value.nodes) || !Array.isArray(value.edges)) {
        return fresh();
    }
    const nodes = value.nodes.map(readNode).filter((n): n is FlowNode => n !== null);
    const edges: FlowEdge[] = [];
    for (const edge of value.edges) {
        if (isRecord(edge) && typeof edge.from === 'string' && typeof edge.to === 'string') {
            edges.push({ from: edge.from, to: edge.to });
        }
    }

    return withDeploy({ nodes, edges });
}

/** A stored view, or the default one. */
export function readView(value: unknown): View | null {
    return isRecord(value) && typeof value.x === 'number' && typeof value.y === 'number' && typeof value.z === 'number'
        ? { x: value.x, y: value.y, z: value.z }
        : null;
}

export const nodeById = (id: string, flow: Flow): FlowNode | undefined => flow.nodes.find((n) => n.id === id);
export const outsOf = (id: string, flow: Flow): string[] => flow.edges.filter((e) => e.from === id).map((e) => e.to);
export const nextOf = (id: string, flow: Flow): string | undefined => outsOf(id, flow)[0];
export const prevOf = (id: string, flow: Flow): string | undefined => flow.edges.find((e) => e.to === id)?.from;

/** Start and Server fan out; only Deploy takes more than one line in. */
export const multiOut = (node: FlowNode): boolean =>
    TYPES[node.type].stage === 'start' || TYPES[node.type].stage === 'infra';

/** The source node above a node in its line (what the settings apply to). */
export function sourceAbove(id: string, flow: Flow): FlowNode | null {
    const seen = new Set<string>();
    for (
        let current: string | undefined = id;
        current !== undefined && !seen.has(current);
        current = prevOf(current, flow)
    ) {
        seen.add(current);
        const node = nodeById(current, flow);
        if (node !== undefined && TYPES[node.type].stage === 'source') {
            return node;
        }
    }

    return null;
}

/** Can a `type` step come after `prev`? With `target`, also: the link makes no loop. */
export function canFollow(prev: FlowNode, type: NodeType, target: FlowNode | null, flow: Flow): boolean {
    const t = TYPES[type];
    const p = TYPES[prev.type];
    if (type === 'start' || type === 'deploy' || prev.type === 'deploy') {
        return false;
    }
    if (target !== null) {
        const seen = new Set<string>();
        for (
            let current: string | undefined = prev.id;
            current !== undefined && !seen.has(current);
            current = prevOf(current, flow)
        ) {
            if (current === target.id) {
                return false;
            }
            seen.add(current);
        }
    }
    if (p.stage === 'start') {
        return type === 'server';
    }
    if (p.stage === 'infra') {
        return t.stage === 'source';
    }
    const source = sourceAbove(prev.id, flow);
    if (source === null) {
        return false;
    }
    if (t.stage === 'ship') {
        return true;
    }
    if (t.stage !== 'config') {
        return false;
    }
    const sub = source.type === 'git' || source.type === 'image' || source.type === 'dockerfile' ? source.type : null;
    const kind = TYPES[source.type].kind;
    const allowed = t.for ?? [];

    return (kind !== undefined && allowed.includes(kind)) || (sub !== null && allowed.includes(sub));
}

export interface Line {
    server: FlowNode;
    source: FlowNode;
    settings: FlowNode[];
    end: FlowNode;
}

export interface Plan {
    start: FlowNode | null;
    servers: FlowNode[];
    lines: Line[];
    deploy: FlowNode | null;
}

/** What a run does: each resource line under each Server under Start. */
export function planOf(flow: Flow): Plan {
    const servers = outsOf('start', flow)
        .map((id) => nodeById(id, flow))
        .filter((n): n is FlowNode => n !== undefined && n.type === 'server');
    const lines: Line[] = [];
    for (const server of servers) {
        for (const id of outsOf(server.id, flow)) {
            const source = nodeById(id, flow);
            if (source === undefined || TYPES[source.type].stage !== 'source') {
                continue;
            }
            const settings: FlowNode[] = [];
            const seen = new Set([source.id]);
            for (
                let current = nextOf(source.id, flow);
                current !== undefined && !seen.has(current);
                current = nextOf(current, flow)
            ) {
                seen.add(current);
                const node = nodeById(current, flow);
                if (node === undefined) {
                    break;
                }
                settings.push(node);
            }
            lines.push({ server, source, settings, end: settings.at(-1) ?? source });
        }
    }

    return {
        start: nodeById('start', flow) ?? null,
        servers,
        lines,
        deploy: flow.nodes.find((n) => n.type === 'deploy') ?? null,
    };
}

/** "Docker image · nginx": what a source step makes, for lists and logs. */
export function resourceLabel(source: FlowNode): string {
    const d = source.data;
    const named = (d.name ?? '').trim();
    let detail = named;
    if (detail === '') {
        switch (source.type) {
            case 'git':
                detail = (d.mode === 'github' ? d.ghRepo : d.repository) ?? '';
                break;
            case 'image':
                detail = d.image ?? '';
                break;
            case 'service':
                detail = d.mode === 'compose' ? 'compose' : (d.type ?? '');
                break;
            case 'database':
                detail = d.engine ?? '';
                break;
            default:
                break;
        }
    }

    return detail === '' ? TYPES[source.type].title : `${TYPES[source.type].title} · ${detail}`;
}

/** Source id to label; the same labels get a number ("Docker image · nginx #2"). */
export function uniqueLabels(sources: FlowNode[]): Map<string, string> {
    const labels = sources.map(resourceLabel);
    const seen: Record<string, number> = {};

    return new Map(
        sources.map((source, i) => {
            const label = labels[i] ?? '';
            if (labels.filter((l) => l === label).length < 2) {
                return [source.id, label] as const;
            }
            seen[label] = (seen[label] ?? 0) + 1;

            return [source.id, `${label} #${seen[label]}`] as const;
        }),
    );
}

export function defaults(type: NodeType): NodeData {
    const data: NodeData = {};
    for (const field of TYPES[type].fields) {
        if (field.kind !== 'note' && field.value !== undefined) {
            data[field.key] = field.value;
        }
    }

    return data;
}

export interface Created {
    kind: ResourceKind;
    uuid: string;
}

/** What a run knows while it creates one resource line. */
export interface RunContext {
    project?: string;
    environment?: string;
    server?: string;
    destination?: string;
    domains?: string;
    createdDomains?: string;
    applicationSource?: boolean;
    resource?: Created;
    deployment?: string;
}

/** The Coolify page of a created resource (its deployment, while one runs). */
export function resourceHref(ctx: RunContext): string {
    const base = `/project/${ctx.project ?? ''}/environment/${ctx.environment ?? ''}`;
    const kind = ctx.resource?.kind ?? 'application';
    const uuid = ctx.resource?.uuid ?? '';

    return ctx.deployment !== undefined && kind === 'application'
        ? `${base}/application/${uuid}/deployment/${ctx.deployment}`
        : `${base}/${kind}/${uuid}`;
}
