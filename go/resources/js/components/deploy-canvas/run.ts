/**
 * The run of a flow: create the resources line by line, then save or deploy
 * them all and follow the deployments. The engine reports to a host (the
 * React state of the canvas) and stops writing when the host is not live.
 */

import { api, isRecord, text } from './api';
import {
    domainList,
    LOG_POLL_MS,
    resourceHref,
    resourceLabel,
    sleep,
    TYPES,
    uniqueLabels,
    type FlowNode,
    type Plan,
    type RunContext,
} from './flow';
import { RUNNERS, runServer, type Runner } from './steps';

export type StepState = '' | 'running' | 'done' | 'failed';
export type LogClass = '' | 'dim' | 'err';
export type RunAction = 'save' | 'deploy';

export interface RunHost {
    /** False once the canvas page was left: the run stops writing. */
    live: () => boolean;
    step: (id: string, state: StepState, message: string) => void;
    log: (text: string, cls: LogClass, pane: string) => void;
    openPane: (key: string, label: string, href?: string) => void;
    paneState: (key: string, state: StepState, status: string) => void;
    paneHref: (key: string, href: string) => void;
    showPane: (key: string) => void;
    /** The panel header and footer: title, subtitle, the Open link. */
    summary: (patch: {
        title?: string;
        sub?: string;
        showOpen?: boolean;
        openHref?: string;
        defaultHref?: string;
    }) => void;
}

export interface RunResult {
    ok: boolean;
    /** The addresses of the deployed applications, for the pill after Deploy. */
    urls: string[];
    href: string;
}

interface Shipped {
    source: FlowNode;
    ctx: RunContext;
    label: string;
}

/** Problems that stop a run before it starts; marks the cards that miss a field. */
export function validatePlan(plan: Plan): { problems: string[]; invalid: string[] } {
    const problems: string[] = [];
    const invalid: string[] = [];
    if (plan.servers.length === 0) {
        problems.push('Connect a Server right after Start.');
    } else if (plan.lines.length === 0) {
        problems.push(
            'Connect a source step (Git repository, Docker image, Dockerfile, Service or Database) to a Server.',
        );
    }
    const nodes = new Set<FlowNode>();
    if (plan.start !== null) {
        nodes.add(plan.start);
    }
    for (const line of plan.lines) {
        nodes.add(line.server);
        nodes.add(line.source);
        for (const setting of line.settings) {
            nodes.add(setting);
        }
    }
    for (const node of nodes) {
        const missing = TYPES[node.type].fields
            .filter(
                (field) =>
                    field.kind !== 'note' &&
                    field.required === true &&
                    (field.show === undefined || field.show(node.data)) &&
                    (node.data[field.key] ?? '').trim() === '',
            )
            .map((field) => field.label);
        if (missing.length > 0) {
            problems.push(`${TYPES[node.type].title}: fill in ${missing.join(', ')}.`);
            invalid.push(node.id);
        }
    }

    return { problems, invalid };
}

export async function runPlan(plan: Plan, action: RunAction, host: RunHost): Promise<RunResult> {
    const live = host.live;
    const start = plan.start;
    const deploy = plan.deploy;
    if (start === null || deploy === null) {
        return { ok: false, urls: [], href: '' };
    }
    const servers = [...new Set(plan.lines.map((line) => line.server))];
    const names = uniqueLabels(plan.lines.map((line) => line.source));
    const labelOf = (node: FlowNode): string => names.get(node.id) ?? TYPES[node.type].title;

    // Run one step; false when it failed.
    const step = async (node: FlowNode, work: () => Promise<string>): Promise<boolean> => {
        host.step(node.id, 'running', 'Running…');
        try {
            const message = await work();
            if (!live()) {
                return false;
            }
            host.step(node.id, 'done', message);
            host.log(`✓ ${labelOf(node)}: ${message}`, 'dim', 'all');

            return true;
        } catch (error) {
            if (!live()) {
                return false;
            }
            const message = error instanceof Error ? error.message : 'The step failed.';
            host.step(node.id, 'failed', message);
            host.log(`✗ ${labelOf(node)}: ${message}`, 'err', 'all');

            return false;
        }
    };

    const base: RunContext = {};
    let ok = await step(start, () => runnerOf(start)(base, start.data));
    for (const server of servers) {
        if (!ok) {
            break;
        }
        ok = await step(server, () => Promise.resolve('Server picked.'));
    }
    const shipped: Shipped[] = [];
    for (const line of plan.lines) {
        if (!ok) {
            break;
        }
        const ctx: RunContext = { ...base };
        runServer(ctx, line.server.data);
        const domainNode = line.settings.find((node) => node.type === 'domain');
        if (domainNode !== undefined) {
            ctx.domains = domainList(domainNode.data.domains ?? '');
        }
        for (const node of [line.source, ...line.settings]) {
            ok = await step(node, () => runnerOf(node)(ctx, node.data));
            if (!ok) {
                break;
            }
        }
        if (ctx.resource !== undefined) {
            shipped.push({ source: line.source, ctx, label: names.get(line.source.id) ?? resourceLabel(line.source) });
        }
    }
    if (!live()) {
        return { ok: false, urls: [], href: '' };
    }

    const href = (): string => {
        const only = shipped.length === 1 ? shipped[0] : undefined;

        return only !== undefined
            ? resourceHref(only.ctx)
            : `/project/${base.project ?? ''}/environment/${base.environment ?? ''}`;
    };
    if (shipped.length > 0) {
        host.summary({ showOpen: true, openHref: href(), defaultHref: href() });
    }
    if (ok) {
        ok = await step(deploy, async () =>
            action === 'save'
                ? `Saved ${shipped.length} resource${shipped.length === 1 ? '' : 's'}. Not deployed.`
                : deployAll(shipped, host),
        );
    }
    if (!live()) {
        return { ok: false, urls: [], href: '' };
    }
    if (shipped.length > 0) {
        host.summary({ defaultHref: href() });
    }

    const urls: string[] = [];
    if (ok && action === 'deploy') {
        for (const { ctx } of shipped) {
            urls.push(...(await addressesOf(ctx)));
        }
    }
    host.summary({
        title: ok ? 'Done' : 'Stopped',
        sub: ok
            ? action === 'save'
                ? 'Saved in Coolify. Deploy them from there or from here.'
                : 'Every step finished.'
            : 'A step failed. Fix it and try again.',
    });

    return { ok, urls, href: href() };
}

/** The runner of a step type; every type that creates or changes something has one. */
function runnerOf(node: FlowNode): Runner {
    const found = RUNNERS[node.type];
    if (found === undefined) {
        throw new Error(`${TYPES[node.type].title} does not run.`);
    }

    return found;
}

const splitAddresses = (value: string): string[] =>
    value
        .split(',')
        .map((item) => item.trim())
        .filter((item) => item !== '');

async function addressesOf(ctx: RunContext): Promise<string[]> {
    const known = splitAddresses(ctx.domains ?? ctx.createdDomains ?? '');
    if (known.length > 0 || ctx.resource?.kind !== 'application') {
        return known;
    }
    try {
        const app = await api('GET', `/applications/${ctx.resource.uuid}`);

        return isRecord(app) ? splitAddresses(text(app.fqdn)) : [];
    } catch {
        return [];
    }
}

/** Deploy every resource at once and follow them. */
async function deployAll(shipped: Shipped[], host: RunHost): Promise<string> {
    // A tab per resource, in order; the first one opens.
    for (const { source, ctx, label } of shipped) {
        host.openPane(source.id, label, resourceHref(ctx));
    }
    const first = shipped[0];
    if (first !== undefined) {
        host.showPane(first.source.id);
    }
    const results = await Promise.allSettled(
        shipped.map(async ({ source, ctx, label }) => {
            const key = source.id;
            host.paneState(key, 'running', 'Starting');
            try {
                const response = await api('POST', '/deploy', { uuid: ctx.resource?.uuid });
                if (!host.live()) {
                    return 'Left the canvas.';
                }
                const deployments =
                    isRecord(response) && Array.isArray(response.deployments) ? response.deployments : [];
                const item = isRecord(deployments[0]) ? deployments[0] : {};
                const deploymentUuid = text(item.deployment_uuid);
                let message = text(item.message) || 'Started.';
                if (deploymentUuid !== '') {
                    ctx.deployment = deploymentUuid;
                    host.paneHref(key, resourceHref(ctx));
                    message = await followDeployment(label, deploymentUuid, key, host);
                    if (!host.live()) {
                        return message;
                    }
                } else {
                    host.log(message, '', key);
                }
                host.paneState(key, 'done', message);
                host.log(`✓ ${label}: ${message}`, 'dim', 'all');

                return `${label}: ${message}`;
            } catch (error) {
                const message = error instanceof Error ? error.message : 'The deployment failed.';
                if (host.live()) {
                    host.paneState(key, 'failed', message.replace(`${label}: `, ''));
                    host.log(message, 'err', key);
                }
                throw error;
            }
        }),
    );
    const failed = results
        .filter((result): result is PromiseRejectedResult => result.status === 'rejected')
        .map((result) => (result.reason instanceof Error ? result.reason.message : 'The deployment failed.'));
    if (failed.length > 0) {
        throw new Error(failed.join(' · '));
    }
    const values = results.flatMap((result) => (result.status === 'fulfilled' ? [result.value] : []));

    return shipped.length > 1 ? `${results.length} resources deployed.` : (values[0] ?? 'Started.');
}

interface LogEntry {
    output?: unknown;
    type?: unknown;
    hidden?: unknown;
}

function logEntries(logs: unknown): LogEntry[] {
    if (typeof logs !== 'string') {
        return [];
    }
    try {
        const parsed: unknown = JSON.parse(logs);

        return Array.isArray(parsed) ? parsed.filter(isRecord) : [];
    } catch {
        return [];
    }
}

/** Poll the deployment (Coolify's own log view also polls every 2 s); its logs go to the pane of the resource. */
async function followDeployment(label: string, deploymentUuid: string, key: string, host: RunHost): Promise<string> {
    host.log(`Deployment ${deploymentUuid}`, 'dim', key);
    let shown = 0;
    let warned = false;
    for (;;) {
        if (!host.live()) {
            return 'Left the canvas.';
        }
        let deployment: Record<string, unknown>;
        try {
            const body = await api('GET', `/deployments/${deploymentUuid}`);
            deployment = isRecord(body) ? body : {};
        } catch (error) {
            if (!host.live()) {
                return 'Left the canvas.';
            }
            host.log(
                `(could not read the deployment: ${error instanceof Error ? error.message : 'unknown error'})`,
                'err',
                key,
            );
            await sleep(LOG_POLL_MS * 2);
            continue;
        }
        if (!host.live()) {
            return 'Left the canvas.';
        }
        if (deployment.logs === undefined && !warned) {
            warned = true;
            host.log('Logs are hidden: only team admins can see deployment logs.', 'err', key);
        }
        const visible = logEntries(deployment.logs).filter((entry) => entry.hidden !== true);
        for (const entry of visible.slice(shown)) {
            for (const line of text(entry.output).split('\n')) {
                if (line.trim() !== '') {
                    host.log(line, entry.type === 'stderr' ? 'err' : '', key);
                }
            }
        }
        shown = visible.length;
        const status = text(deployment.status);
        host.paneState(key, 'running', status.replace(/_/g, ' '));
        if (status === 'finished') {
            return 'Deployed.';
        }
        if (status === 'failed') {
            throw new Error(`${label}: deployment failed. See the logs.`);
        }
        if (status === 'cancelled-by-user') {
            throw new Error(`${label}: deployment cancelled.`);
        }
        await sleep(LOG_POLL_MS);
    }
}
