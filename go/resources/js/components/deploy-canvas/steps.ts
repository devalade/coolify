/** What each step does when the canvas runs: one call of the canvas API per step. */

import { api, isRecord, text } from './api';
import { domainList, parseEnvVars, splitImage, type NodeData, type NodeType, type RunContext } from './flow';

/** A step runner changes the run context and returns the message of its status line. */
export type Runner = (ctx: RunContext, data: NodeData) => Promise<string>;

/** UTF-8 safe base64, as the create endpoints take the Dockerfile and the compose file. */
function base64(value: string): string {
    const bytes = new TextEncoder().encode(value);
    let binary = '';
    for (const byte of bytes) {
        binary += String.fromCharCode(byte);
    }

    return btoa(binary);
}

/**
 * Fields common to every create call. Domains from a Domains step later in
 * the chain go in at creation (with no generated domain), as Coolify's create
 * endpoints accept them.
 */
function common(ctx: RunContext, data: NodeData): Record<string, unknown> {
    const body: Record<string, unknown> = {
        project_uuid: ctx.project,
        environment_uuid: ctx.environment,
        server_uuid: ctx.server,
        instant_deploy: false,
    };
    if (ctx.destination !== undefined) {
        body.destination_uuid = ctx.destination;
    }
    if (data.name !== undefined && data.name !== '') {
        body.name = data.name;
    }
    if (ctx.domains !== undefined && ctx.domains !== '' && ctx.applicationSource === true) {
        body.domains = ctx.domains;
        body.autogenerate_domain = false;
    }

    return body;
}

const portOf = (data: NodeData): string | undefined =>
    data.ports === undefined || data.ports === '' ? undefined : data.ports;

function created(response: unknown): { uuid: string; domains: string | undefined } {
    const record = isRecord(response) ? response : {};
    const domains = text(record.domains);

    return { uuid: text(record.uuid), domains: domains === '' ? undefined : domainList(domains) };
}

const runStart: Runner = (ctx, data) => {
    ctx.project = data.project;
    ctx.environment = data.environment;

    return Promise.resolve('Project and environment set.');
};

export const runServer = (ctx: RunContext, data: NodeData): void => {
    ctx.server = data.server;
    ctx.destination = data.destination === undefined || data.destination === '' ? undefined : data.destination;
};

const runGit: Runner = async (ctx, data) => {
    ctx.applicationSource = true;
    const base = { ...common(ctx, data), build_pack: data.buildPack, ports_exposes: portOf(data) };
    let response: unknown;
    if (data.mode === 'github') {
        response = await api('POST', '/applications/private-github-app', {
            ...base,
            github_app_uuid: (data.ghApp ?? '').split('|')[1],
            git_repository: data.ghRepo,
            git_branch: data.ghBranch,
        });
    } else if (data.mode === 'key') {
        response = await api('POST', '/applications/private-deploy-key', {
            ...base,
            private_key_uuid: data.key,
            git_repository: data.repository,
            git_branch: data.branch,
        });
    } else {
        response = await api('POST', '/applications/public', {
            ...base,
            git_repository: data.repository,
            git_branch: data.branch,
        });
    }
    const result = created(response);
    ctx.resource = { kind: 'application', uuid: result.uuid };
    ctx.createdDomains = result.domains;

    return 'Application created.';
};

const runImage: Runner = async (ctx, data) => {
    ctx.applicationSource = true;
    const { name, tag } = splitImage(data.image ?? '', data.tag);
    const response = await api('POST', '/applications/dockerimage', {
        ...common(ctx, data),
        docker_registry_image_name: name,
        docker_registry_image_tag: tag,
        ports_exposes: portOf(data),
    });
    const result = created(response);
    ctx.resource = { kind: 'application', uuid: result.uuid };
    ctx.createdDomains = result.domains;

    return 'Application created.';
};

const runDockerfile: Runner = async (ctx, data) => {
    ctx.applicationSource = true;
    const response = await api('POST', '/applications/dockerfile', {
        ...common(ctx, data),
        dockerfile: base64(data.dockerfile ?? ''),
        ports_exposes: portOf(data),
    });
    const result = created(response);
    ctx.resource = { kind: 'application', uuid: result.uuid };
    ctx.createdDomains = result.domains;

    return 'Application created.';
};

const runService: Runner = async (ctx, data) => {
    const body = common(ctx, data);
    if (data.mode === 'compose') {
        body.docker_compose_raw = base64(data.compose ?? '');
    } else {
        body.type = (data.type ?? '').trim();
    }
    ctx.resource = { kind: 'service', uuid: created(await api('POST', '/services', body)).uuid };

    return 'Service created.';
};

const runDatabase: Runner = async (ctx, data) => {
    const body = common(ctx, data);
    if (data.image !== undefined && data.image !== '') {
        body.image = data.image;
    }
    ctx.resource = { kind: 'database', uuid: created(await api('POST', `/databases/${data.engine ?? ''}`, body)).uuid };

    return 'Database created.';
};

const BUILD_KEYS = ['base_directory', 'publish_directory', 'install_command', 'build_command', 'start_command'];

const runBuild: Runner = async (ctx, data) => {
    const body = Object.fromEntries(
        BUILD_KEYS.filter((key) => (data[key] ?? '') !== '').map((key) => [key, data[key]]),
    );
    if (Object.keys(body).length === 0) {
        return 'Nothing to change.';
    }
    await api('PATCH', `/applications/${ctx.resource?.uuid ?? ''}`, body);

    return 'Build settings saved.';
};

/** Creates the variables one by one: the bulk endpoint of the PHP canvas answers 400 to a JSON body. */
const runEnv: Runner = async (ctx, data) => {
    const vars = parseEnvVars(data.vars ?? '');
    if (vars.length === 0) {
        return 'No variables.';
    }
    const kind = ctx.resource?.kind === 'service' ? 'services' : 'applications';
    for (const variable of vars) {
        try {
            await api('POST', `/${kind}/${ctx.resource?.uuid ?? ''}/envs`, variable);
        } catch (error) {
            throw new Error(`${variable.key}: ${error instanceof Error ? error.message : 'It could not be saved.'}`);
        }
    }

    return `${vars.length} variable${vars.length === 1 ? '' : 's'} saved.`;
};

const runDomain: Runner = async (ctx, data) => {
    const domains = domainList(data.domains ?? '');
    if (ctx.createdDomains === domains) {
        return `Set at creation: ${domains.replace(/,/g, ', ')}.`;
    }
    await api('PATCH', `/applications/${ctx.resource?.uuid ?? ''}`, { domains });

    return `Domains saved: ${domains.replace(/,/g, ', ')}.`;
};

export const RUNNERS: Partial<Record<NodeType, Runner>> = {
    start: runStart,
    git: runGit,
    image: runImage,
    dockerfile: runDockerfile,
    service: runService,
    database: runDatabase,
    build: runBuild,
    env: runEnv,
    domain: runDomain,
};
