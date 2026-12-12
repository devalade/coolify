import { useEffect, useSyncExternalStore } from 'react';

import { api, asList, isRecord, text } from './api';

/** One entry of a select: [value, label, badge?]. */
export type Option = readonly [value: string, label: string, badge?: string];

/** A list a select loads from the canvas API: its cache key and how to fetch it. */
export interface ListRef {
    key: string;
    fetch: () => Promise<Option[]>;
}

const cache = new Map<string, Option[]>();
const pending = new Set<string>();
const errors = new Map<string, string>();
const listeners = new Set<() => void>();
let version = 0;

function bump(): void {
    version += 1;
    for (const listener of listeners) {
        listener();
    }
}

function subscribe(listener: () => void): () => void {
    listeners.add(listener);

    return () => {
        listeners.delete(listener);
    };
}

function ensure(ref: ListRef): void {
    if (cache.has(ref.key) || pending.has(ref.key)) {
        return;
    }
    pending.add(ref.key);
    void ref
        .fetch()
        .then((list) => {
            cache.set(ref.key, list);
            errors.delete(ref.key);
        })
        .catch((error: unknown) => {
            errors.set(ref.key, error instanceof Error ? error.message : 'The list could not be loaded.');
        })
        .finally(() => {
            pending.delete(ref.key);
            bump();
        });
}

/** The options of a list: null while it loads, with the error when the load failed. */
export function useList(ref: ListRef | null): { options: Option[] | null; error: string | undefined } {
    useSyncExternalStore(subscribe, () => version);
    useEffect(() => {
        if (ref !== null) {
            ensure(ref);
        }
    });

    return {
        options: ref === null ? null : (cache.get(ref.key) ?? null),
        error: ref === null ? undefined : errors.get(ref.key),
    };
}

/** The cached options of a list, without starting a load. */
export function cachedList(key: string): Option[] | undefined {
    return cache.get(key);
}

/** Forget a list, so the next reader loads it again (it has a new entry). */
export function invalidateList(key: string): void {
    cache.delete(key);
    errors.delete(key);
    bump();
}

/** Read lists again from a clean state (a new canvas page). */
export function resetLists(): void {
    cache.clear();
    errors.clear();
    pending.clear();
    bump();
}

// ── The lists of the node fields ───────────────────────────────────────

const pairs = (
    rows: Record<string, unknown>[],
    value: (row: Record<string, unknown>) => string,
    label: (row: Record<string, unknown>) => string,
): Option[] => rows.map((row) => [value(row), label(row)] as const);

export const listProjects = (): ListRef => ({
    key: 'projects',
    fetch: async () =>
        pairs(
            asList(await api('GET', '/projects')),
            (p) => text(p.uuid),
            (p) => text(p.name),
        ),
});

export const listEnvironments = (project: string | undefined): ListRef | null =>
    project === undefined || project === ''
        ? null
        : {
              key: `envs:${project}`,
              fetch: async () =>
                  pairs(
                      asList(await api('GET', `/projects/${project}/environments`)),
                      (e) => text(e.uuid),
                      (e) => text(e.name),
                  ),
          };

/** Build-only servers cannot run resources, as on the New resource page. */
export const listServers = (): ListRef => ({
    key: 'servers',
    fetch: async () =>
        asList(await api('GET', '/servers'))
            .filter((server) => !(isRecord(server.settings) && server.settings.server_role === 'build'))
            .map(
                (server) =>
                    [
                        text(server.uuid),
                        `${text(server.name)}${server.is_reachable === false ? ' (unreachable)' : ''}`,
                    ] as const,
            ),
});

export const listDestinations = (server: string | undefined): ListRef | null =>
    server === undefined || server === ''
        ? null
        : {
              key: `dest:${server}`,
              fetch: async () =>
                  pairs(
                      asList(await api('GET', `/servers/${server}/destinations`)),
                      (d) => text(d.uuid),
                      (d) => `${text(d.name)} · ${text(d.network)}`,
                  ),
          };

export const listGithubApps = (): ListRef => ({
    key: 'gh',
    fetch: async () =>
        asList(await api('GET', '/github-apps'))
            .filter(
                (app) => app.is_public !== true && app.app_id !== null && app.app_id !== undefined && app.app_id !== '',
            )
            .map((app) => [`${String(app.id)}|${text(app.uuid)}`, text(app.name)] as const),
});

export const listRepositories = (app: string | undefined): ListRef | null =>
    app === undefined || app === ''
        ? null
        : {
              key: `repos:${app}`,
              fetch: async () => {
                  const body = await api('GET', `/github-apps/${app.split('|')[0]}/repositories`);

                  return isRecord(body)
                      ? pairs(
                            asList(body.repositories),
                            (r) => text(r.full_name),
                            (r) => text(r.full_name),
                        )
                      : [];
              },
          };

export const listBranches = (app: string | undefined, repository: string | undefined): ListRef | null =>
    app === undefined || app === '' || repository === undefined || repository === ''
        ? null
        : {
              key: `br:${app}:${repository}`,
              fetch: async () => {
                  const body = await api(
                      'GET',
                      `/github-apps/${app.split('|')[0]}/repositories/${repository}/branches`,
                  );

                  return isRecord(body)
                      ? pairs(
                            asList(body.branches),
                            (b) => text(b.name),
                            (b) => text(b.name),
                        )
                      : [];
              },
          };

export const listKeys = (): ListRef => ({
    key: 'keys',
    fetch: async () =>
        pairs(
            asList(await api('GET', '/security/keys')),
            (k) => text(k.uuid),
            (k) => text(k.name),
        ),
});

// ── The "New …" rows of the Start step ─────────────────────────────────

/** Create a project; its uuid. */
export async function createProject(name: string): Promise<string> {
    const body = await api('POST', '/projects', { name });

    return isRecord(body) ? text(body.uuid) : '';
}

/** Create an environment in a project; its uuid. */
export async function createEnvironment(project: string, name: string): Promise<string> {
    const body = await api('POST', `/projects/${project}/environments`, { name });

    return isRecord(body) ? text(body.uuid) : '';
}
