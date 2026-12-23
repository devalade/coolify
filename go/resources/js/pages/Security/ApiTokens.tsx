import { router, useForm, usePage } from '@inertiajs/react';
import { ChevronDown, Check, Plus, Search, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import SecurityTabs from '@/components/security/SecurityTabs';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

type Ability = 'read' | 'read:sensitive' | 'write' | 'write:sensitive' | 'deploy' | 'delete' | 'root';

interface TokenScope {
    value: string;
    type: string;
    label: string;
}

interface Token {
    id: number;
    name: string;
    abilities: string[];
    paused: boolean;
    scopes: TokenScope[];
    scopesSummary: string;
    scopeCounts: Record<string, number>;
    lastUsedAt: string | null;
    createdAt: string | null;
    expiresAt: string | null;
    expired: boolean;
    canManage: boolean;
}

interface ScopeOption {
    value: string;
    label: string;
    parents?: string[];
}

interface Props {
    shell: Shell;
    tokens: Token[];
    scopeOptions: ScopeOption[];
    expirationOptions: { value: string; label: string }[];
    canUseRoot: boolean;
    canUseWrite: boolean;
    canUseDeploy: boolean;
    canUseSensitive: boolean;
    canUseDelete: boolean;
    canUseTeamScope: boolean;
    apiEnabled: boolean;
}

const ABILITIES: { value: Ability; label: string; helper: string; available: keyof Props }[] = [
    { value: 'root', label: 'Root', helper: 'Full access to every API operation.', available: 'canUseRoot' },
    { value: 'write', label: 'Write', helper: 'Create and update resources.', available: 'canUseWrite' },
    { value: 'delete', label: 'Delete', helper: 'Delete resources and their settings (every DELETE request).', available: 'canUseDelete' },
    {
        value: 'deploy',
        label: 'Deploy',
        helper: 'Deploy, start, stop, and restart resources. With Write, also apply changes that run on servers immediately.',
        available: 'canUseDeploy',
    },
    { value: 'read', label: 'Read', helper: 'Read non-sensitive resource data.', available: 'canUseRoot' },
    {
        value: 'read:sensitive',
        label: 'Read sensitive data',
        helper: 'Include secrets, logs, passwords, and Compose content.',
        available: 'canUseSensitive',
    },
];

const abilityName = (ability: string) =>
    ability
        .split(':')
        .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
        .join(' ');

const summary = (permissions: string[]) =>
    [...permissions].sort().map(abilityName).join(', ');

interface TokenFormData {
    description: string;
    expiresInDays: string;
    permissions: string[];
    scopeMode: string;
    selectedScopes: string[];
}

const emptyForm = (scopeMode: string): TokenFormData => ({
    description: '',
    expiresInDays: '30',
    permissions: ['read'],
    scopeMode,
    selectedScopes: [],
});

export default function ApiTokens(props: Props) {
    const { shell, tokens, scopeOptions, expirationOptions } = props;
    const page = usePage();
    const flash = page.flash as { issuedToken?: string } | undefined;

    const [search, setSearch] = useState('');
    const [pageNumber, setPageNumber] = useState(1);
    const [creating, setCreating] = useState(false);
    const [editing, setEditing] = useState<Token | null>(null);
    const [issued, setIssued] = useState<string | null>(null);
    const [revoking, setRevoking] = useState<Token | null>(null);
    const [rolling, setRolling] = useState<Token | null>(null);
    const [confirmation, setConfirmation] = useState('');

    const form = useForm<TokenFormData>(emptyForm(props.canUseTeamScope ? 'team' : 'selected'));

    useEffect(() => {
        if (flash?.issuedToken) {
            setIssued(String(flash.issuedToken));
        }
    }, [flash?.issuedToken]);

    const labels = useMemo(() => {
        const map: Record<string, string> = {};

        for (const option of scopeOptions) {
            map[option.value] = option.label;
        }

        return map;
    }, [scopeOptions]);

    const filtered = useMemo(() => {
        const query = search.trim().toLowerCase();
        if (!query) {
            return tokens;
        }

        return tokens.filter((token) =>
            [token.name, ...token.abilities, token.scopesSummary].join(' ').toLowerCase().includes(query),
        );
    }, [search, tokens]);

    const perPage = 10;
    const lastPage = Math.max(1, Math.ceil(filtered.length / perPage));
    const currentPage = Math.min(pageNumber, lastPage);
    const visible = filtered.slice((currentPage - 1) * perPage, currentPage * perPage);
    const firstVisible = filtered.length === 0 ? 0 : (currentPage - 1) * perPage + 1;
    const lastVisible = Math.min(currentPage * perPage, filtered.length);

    const openCreate = () => {
        form.reset();
        form.setData(emptyForm(props.canUseTeamScope ? 'team' : 'selected'));
        form.clearErrors();
        setCreating(true);
    };

    const openEdit = (token: Token) => {
        form.setData({
            description: token.name,
            expiresInDays: 'keep',
            permissions: [...token.abilities].sort(),
            scopeMode: token.scopes.length === 0 ? 'team' : 'selected',
            selectedScopes: token.scopes
                .map((scope) => scope.value ?? '')
                .filter(Boolean),
        });
        form.clearErrors();
        setEditing(token);
    };

    const submitCreate = (event: FormEvent) => {
        event.preventDefault();
        form.post('/security/api-tokens', {
            preserveScroll: true,
            onSuccess: () => setCreating(false),
        });
    };

    const submitEdit = (event: FormEvent) => {
        event.preventDefault();
        if (!editing) {
            return;
        }
        form.patch(`/security/api-tokens/${editing.id}`, {
            preserveScroll: true,
            onSuccess: () => setEditing(null),
        });
    };

    const setPaused = (token: Token, paused: boolean) => {
        router.post(`/security/api-tokens/${token.id}/${paused ? 'pause' : 'resume'}`, {}, { preserveScroll: true });
    };

    const confirmRevoke = () => {
        if (!revoking || confirmation !== revoking.name) {
            return;
        }
        router.delete(`/security/api-tokens/${revoking.id}`, {
            preserveScroll: true,
            onSuccess: () => {
                setRevoking(null);
                setConfirmation('');
            },
        });
    };

    const confirmRoll = () => {
        if (!rolling || confirmation !== rolling.name) {
            return;
        }
        router.post(
            `/security/api-tokens/${rolling.id}/roll`,
            {},
            {
                preserveScroll: true,
                onSuccess: () => {
                    setRolling(null);
                    setConfirmation('');
                },
            },
        );
    };

    return (
        <AppShell shell={shell} title="API Tokens">
            <div className="flex flex-col gap-5">
                <SecurityTabs active="api-tokens" />

                {!props.apiEnabled ? (
                    <p className="bg-card text-muted-foreground rounded-lg border px-3 py-2 text-[12px]">
                        REST API requests are rejected. Tokens still authenticate the MCP endpoint when the MCP server
                        is enabled.
                    </p>
                ) : null}

                <section className="bg-card rounded-xl border">
                    <header className="flex items-center justify-between gap-3 border-b px-4 py-3">
                        <div>
                            <h2 className="text-[13px] font-semibold">Issued tokens</h2>
                            <p className="text-muted-foreground text-[11px]">
                                Tokens let external clients call the REST API.
                            </p>
                        </div>
                        <Button size="sm" onClick={openCreate}>
                            <Plus aria-hidden="true" className="size-3.5" />
                            New token
                        </Button>
                    </header>

                    {tokens.length > 0 ? (
                        <div className="border-b p-3">
                            <div className="relative max-w-sm">
                                <Search
                                    aria-hidden="true"
                                    className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                                />
                                <Input
                                    aria-label="Search tokens"
                                    placeholder="Search tokens"
                                    value={search}
                                    onChange={(event) => {
                                        setSearch(event.target.value);
                                        setPageNumber(1);
                                    }}
                                    className="h-8 pl-8 text-[12px]"
                                />
                            </div>
                        </div>
                    ) : null}

                    {tokens.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No API tokens. Create a token when an external client needs access.
                        </p>
                    ) : visible.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No matching tokens. Try a different description or permission.
                        </p>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full text-left text-[12px]">
                                <thead className="text-muted-foreground border-b text-[11px] font-medium">
                                    <tr>
                                        <th className="px-4 py-2">Description</th>
                                        <th className="px-4 py-2">Permissions</th>
                                        <th className="px-4 py-2">Last used</th>
                                        <th className="px-4 py-2">Created</th>
                                        <th className="px-4 py-2">Expires</th>
                                        <th className="px-4 py-2 text-right">Actions</th>
                                    </tr>
                                </thead>
                                <tbody>
                                    {visible.map((token) => (
                                        <tr key={token.id} className="border-b last:border-b-0">
                                            <td className="max-w-64 px-4 py-2.5">
                                                <div className="flex items-center gap-1.5">
                                                    <span className="truncate font-medium">{token.name}</span>
                                                    {token.paused ? <Badge variant="outline">Paused</Badge> : null}
                                                </div>
                                                <p className="text-muted-foreground truncate text-[11px]">
                                                    {token.scopesSummary}
                                                </p>
                                            </td>
                                            <td className="px-4 py-2.5">
                                                <div className="flex flex-wrap gap-1">
                                                    {token.abilities.map((ability) => (
                                                        <Badge key={ability} variant="outline" className="font-mono text-[10px]">
                                                            {ability}
                                                        </Badge>
                                                    ))}
                                                </div>
                                            </td>
                                            <td className="text-muted-foreground px-4 py-2.5 text-[11px]">
                                                {token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : 'Never'}
                                            </td>
                                            <td className="text-muted-foreground px-4 py-2.5 text-[11px]">
                                                {token.createdAt ? new Date(token.createdAt).toLocaleDateString() : '-'}
                                            </td>
                                            <td className="text-muted-foreground px-4 py-2.5 text-[11px]">
                                                {!token.expiresAt ? (
                                                    'Never'
                                                ) : token.expired ? (
                                                    <Badge variant="destructive">Expired</Badge>
                                                ) : (
                                                    new Date(token.expiresAt).toLocaleDateString()
                                                )}
                                            </td>
                                            <td className="px-4 py-2.5 text-right">
                                                {token.canManage ? (
                                                    <DropdownMenu>
                                                        <DropdownMenuTrigger
                                                            aria-label={`Actions for ${token.name}`}
                                                            className="hover:bg-accent inline-flex size-7 items-center justify-center rounded-md"
                                                        >
                                                            <ChevronDown aria-hidden="true" className="size-3.5" />
                                                        </DropdownMenuTrigger>
                                                        <DropdownMenuContent align="end">
                                                            <DropdownMenuItem onClick={() => openEdit(token)}>
                                                                Edit
                                                            </DropdownMenuItem>
                                                            <DropdownMenuItem
                                                                onClick={() => setPaused(token, !token.paused)}
                                                            >
                                                                {token.paused ? 'Resume' : 'Pause'}
                                                            </DropdownMenuItem>
                                                            <DropdownMenuItem
                                                                onClick={() => {
                                                                    setConfirmation('');
                                                                    setRolling(token);
                                                                }}
                                                            >
                                                                Roll
                                                            </DropdownMenuItem>
                                                            <DropdownMenuSeparator />
                                                            <DropdownMenuItem
                                                                variant="destructive"
                                                                onClick={() => {
                                                                    setConfirmation('');
                                                                    setRevoking(token);
                                                                }}
                                                            >
                                                                Revoke
                                                            </DropdownMenuItem>
                                                        </DropdownMenuContent>
                                                    </DropdownMenu>
                                                ) : null}
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}

                    {filtered.length > 0 ? (
                        <footer className="text-muted-foreground flex items-center justify-between gap-3 px-4 py-2 text-[11px]">
                            <span>
                                {firstVisible}-{lastVisible} of {filtered.length}
                            </span>
                            <div className="flex items-center gap-1">
                                <Button
                                    variant="outline"
                                    size="sm"
                                    disabled={currentPage <= 1}
                                    onClick={() => setPageNumber(currentPage - 1)}
                                >
                                    Previous
                                </Button>
                                <Button
                                    variant="outline"
                                    size="sm"
                                    disabled={currentPage >= lastPage}
                                    onClick={() => setPageNumber(currentPage + 1)}
                                >
                                    Next
                                </Button>
                            </div>
                        </footer>
                    ) : null}
                </section>
            </div>

            <Dialog open={creating} onOpenChange={setCreating}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>New API token</DialogTitle>
                        <DialogDescription>Create a token when an external client needs access.</DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitCreate} className="flex flex-col gap-4">
                        <TokenFields
                            {...props}
                            form={form}
                            labels={labels}
                            expirationOptions={expirationOptions}
                            editing={false}
                        />
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setCreating(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={form.processing}>
                                Create token
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={editing !== null} onOpenChange={(open) => !open && setEditing(null)}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>Edit API token</DialogTitle>
                        <DialogDescription>
                            The token value does not change. Clients that use it get the new access on their next
                            request.
                        </DialogDescription>
                    </DialogHeader>
                    <form onSubmit={submitEdit} className="flex flex-col gap-4">
                        <TokenFields
                            {...props}
                            form={form}
                            labels={labels}
                            expirationOptions={[{ value: 'keep', label: 'Keep current' }, ...expirationOptions]}
                            editing
                        />
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => setEditing(null)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={form.processing}>
                                Save changes
                            </Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>

            <Dialog open={issued !== null} onOpenChange={(open) => !open && setIssued(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Copy your token</DialogTitle>
                        <DialogDescription>
                            Copy the token now. It is not shown again after you close this window.
                        </DialogDescription>
                    </DialogHeader>
                    <Input readOnly value={issued ?? ''} className="font-mono text-[12px]" />
                    <DialogFooter>
                        <Button onClick={() => setIssued(null)}>Done</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog
                open={revoking !== null}
                onOpenChange={(open) => {
                    if (!open) {
                        setRevoking(null);
                        setConfirmation('');
                    }
                }}
            >
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Confirm API Token Revocation?</DialogTitle>
                        <DialogDescription>This API token will be permanently revoked.</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-revoke-confirmation">Token description</Label>
                        <Input
                            id="u17-revoke-confirmation"
                            value={confirmation}
                            onChange={(event) => setConfirmation(event.target.value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRevoking(null)}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            disabled={!revoking || confirmation !== revoking.name}
                            onClick={confirmRevoke}
                        >
                            Revoke token
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog
                open={rolling !== null}
                onOpenChange={(open) => {
                    if (!open) {
                        setRolling(null);
                        setConfirmation('');
                    }
                }}
            >
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Roll API Token?</DialogTitle>
                        <DialogDescription>
                            A new secret replaces this token. The current secret stops working at once. The
                            description, permissions, scopes, and expiry do not change.
                        </DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-roll-confirmation">Token description</Label>
                        <Input
                            id="u17-roll-confirmation"
                            value={confirmation}
                            onChange={(event) => setConfirmation(event.target.value)}
                        />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRolling(null)}>
                            Cancel
                        </Button>
                        <Button disabled={!rolling || confirmation !== rolling.name} onClick={confirmRoll}>
                            Roll token
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </AppShell>
    );
}

function TokenFields({
    form,
    labels,
    expirationOptions,
    editing,
    canUseRoot,
    canUseWrite,
    canUseDeploy,
    canUseSensitive,
    canUseDelete,
    canUseTeamScope,
    scopeOptions,
}: Props & {
    form: ReturnType<typeof useForm<TokenFormData>>;
    labels: Record<string, string>;
    editing: boolean;
}) {
    const permissions = form.data.permissions;
    const rootSelected = permissions.includes('root');
    const available: Record<string, boolean> = {
        root: canUseRoot,
        write: canUseWrite,
        delete: canUseDelete,
        deploy: canUseDeploy,
        read: true,
        'read:sensitive': canUseSensitive,
    };

    const togglePermission = (ability: Ability) => {
        if (rootSelected && ability !== 'root') {
            return;
        }
        if (ability === 'root') {
            form.setData('permissions', ['root']);

            return;
        }

        let next = [...permissions];
        if (next.includes(ability)) {
            next = next.filter((value) => value !== ability);
        } else {
            next.push(ability);
        }
        if (ability === 'read:sensitive' && next.includes('read:sensitive') && !next.includes('read')) {
            next.push('read');
        }
        if (next.length === 0) {
            next = ['read'];
        }
        form.setData('permissions', next);
    };

    const sortedScopes = [...form.data.selectedScopes].sort((a, b) => {
        const order = ['project', 'environment', 'resource'];

        return (
            order.indexOf(a.split(':')[0]) - order.indexOf(b.split(':')[0]) ||
            (labels[a] ?? a).localeCompare(labels[b] ?? b)
        );
    });

    return (
        <>
            <div className="grid gap-4 sm:grid-cols-2">
                <div className="grid gap-1.5">
                    <Label htmlFor="u17-token-description">Description</Label>
                    <Input
                        id="u17-token-description"
                        placeholder="CI deployment token"
                        value={form.data.description}
                        onChange={(event) => form.setData('description', event.target.value)}
                    />
                    {form.errors.description ? (
                        <p className="text-destructive-foreground text-[11px]">{form.errors.description}</p>
                    ) : null}
                </div>
                <div className="grid gap-1.5">
                    <Label htmlFor="u17-token-expiry">Expires in</Label>
                    <Picker
                        id="u17-token-expiry"
                        label="Expires in"
                        value={form.data.expiresInDays}
                        options={expirationOptions}
                        onChange={(value) => form.setData('expiresInDays', value)}
                    />
                </div>
            </div>

            <div className="border-t pt-3">
                <h4 className="mb-2 text-[12px] font-semibold">Permissions</h4>
                <PermissionsPicker
                    permissions={permissions}
                    available={available}
                    rootSelected={rootSelected}
                    onToggle={togglePermission}
                />
                {form.errors.permissions ? (
                    <p className="text-destructive-foreground mt-1 text-[11px]">{form.errors.permissions}</p>
                ) : null}
            </div>

            <div className="border-t pt-3">
                <h4 className="mb-2 text-[12px] font-semibold">Access</h4>
                <div className="grid gap-4 sm:grid-cols-2">
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-token-scope-mode">Resources</Label>
                        <Picker
                            id="u17-token-scope-mode"
                            label="Resources"
                            value={form.data.scopeMode}
                            options={[
                                { value: 'team', label: 'All resources in the team', disabled: !canUseTeamScope },
                                {
                                    value: 'selected',
                                    label: 'Selected projects, environments, or resources',
                                },
                            ]}
                            onChange={(value) => form.setData('scopeMode', value)}
                        />
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u17-token-scopes">Selected</Label>
                        <MultiPicker
                            id="u17-token-scopes"
                            disabled={form.data.scopeMode !== 'selected'}
                            selected={form.data.selectedScopes}
                            options={scopeOptions}
                            onChange={(selected) => form.setData('selectedScopes', selected)}
                        />
                    </div>
                </div>
                {form.errors.selectedScopes ? (
                    <p className="text-destructive-foreground mt-1 text-[11px]">{form.errors.selectedScopes}</p>
                ) : null}
                {form.data.scopeMode === 'selected' && sortedScopes.length > 0 ? (
                    <ul className="mt-3 divide-y rounded-md border">
                        {sortedScopes.map((scope) => (
                            <li key={scope} className="flex items-center gap-3 py-1.5 pr-1.5 pl-3 text-[12px]">
                                <span className="text-muted-foreground w-20 shrink-0 text-[11px] capitalize">
                                    {scope.split(':')[0]}
                                </span>
                                <span className="min-w-0 flex-1 truncate">{labels[scope] ?? scope}</span>
                                <button
                                    type="button"
                                    aria-label={`Remove ${labels[scope] ?? scope}`}
                                    className="hover:bg-accent inline-flex size-6 items-center justify-center rounded"
                                    onClick={() =>
                                        form.setData(
                                            'selectedScopes',
                                            form.data.selectedScopes.filter((value) => value !== scope),
                                        )
                                    }
                                >
                                    <X aria-hidden="true" className="size-3.5" />
                                </button>
                            </li>
                        ))}
                    </ul>
                ) : null}
            </div>
        </>
    );
}

function PermissionsPicker({
    permissions,
    available,
    rootSelected,
    onToggle,
}: {
    permissions: string[];
    available: Record<string, boolean>;
    rootSelected: boolean;
    onToggle: (ability: Ability) => void;
}) {
    const [open, setOpen] = useState(false);
    const ref = useRef<HTMLDivElement>(null);

    useEffect(() => {
        if (!open) {
            return;
        }
        const close = (event: MouseEvent) => {
            if (!ref.current?.contains(event.target as Node)) {
                setOpen(false);
            }
        };
        document.addEventListener('mousedown', close);

        return () => document.removeEventListener('mousedown', close);
    }, [open]);

    return (
        <div className="relative" ref={ref}>
            <button
                type="button"
                onClick={() => setOpen(!open)}
                aria-haspopup="listbox"
                aria-expanded={open}
                className="border-input flex h-9 w-full items-center justify-between gap-2 rounded-md border bg-transparent px-3 text-left text-sm"
            >
                <span className="truncate">Selected permissions: {summary(permissions)}</span>
                <ChevronDown aria-hidden="true" className="size-3.5 shrink-0 opacity-60" />
            </button>
            {open ? (
                <div role="listbox" className="bg-popover absolute z-50 mt-1 w-full rounded-md border p-1 shadow-md">
                    {ABILITIES.map((ability) => {
                        const disabled = ability.value === 'root' ? !available.root : rootSelected || !available[ability.value];
                        return (
                            <div key={ability.value} className="rounded px-2 py-1.5 hover:bg-accent">
                                <div className="flex items-center gap-2">
                                    <Checkbox
                                        id={`u17-permission-${ability.value}`}
                                        checked={permissions.includes(ability.value)}
                                        disabled={disabled}
                                        onCheckedChange={() => onToggle(ability.value)}
                                    />
                                    <Label htmlFor={`u17-permission-${ability.value}`}>{ability.label}</Label>
                                </div>
                                <p className="text-muted-foreground pl-6 text-[11px]">{ability.helper}</p>
                            </div>
                        );
                    })}
                </div>
            ) : null}
        </div>
    );
}

interface PickerOption {
    value: string;
    label: string;
    disabled?: boolean;
}

function Picker({
    id,
    label,
    value,
    options,
    onChange,
}: {
    id: string;
    label: string;
    value: string;
    options: PickerOption[];
    onChange: (value: string) => void;
}) {
    const [open, setOpen] = useState(false);
    const current = options.find((option) => option.value === value);

    return (
        <div className="relative">
            <button
                id={id}
                type="button"
                aria-label={label}
                aria-haspopup="listbox"
                aria-expanded={open}
                onClick={() => setOpen(!open)}
                className="border-input flex h-9 w-full items-center justify-between gap-2 rounded-md border bg-transparent px-3 text-left text-sm"
            >
                <span className="truncate">{current?.label ?? value}</span>
                <ChevronDown aria-hidden="true" className="size-3.5 shrink-0 opacity-60" />
            </button>
            {open ? (
                <>
                    <button
                        type="button"
                        tabIndex={-1}
                        aria-hidden="true"
                        className="fixed inset-0 z-40 cursor-default"
                        onClick={() => setOpen(false)}
                    />
                    <div role="listbox" className="bg-popover absolute z-50 mt-1 w-full rounded-md border p-1 shadow-md">
                        {options.map((option) => (
                            <button
                                key={option.value}
                                type="button"
                                role="option"
                                aria-selected={option.value === value}
                                disabled={option.disabled}
                                onClick={() => {
                                    onChange(option.value);
                                    setOpen(false);
                                }}
                                className="hover:bg-accent flex w-full items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-sm disabled:opacity-50"
                            >
                                <span>{option.label}</span>
                                {option.value === value ? <Check aria-hidden="true" className="size-3.5" /> : null}
                            </button>
                        ))}
                    </div>
                </>
            ) : null}
        </div>
    );
}

function MultiPicker({
    id,
    disabled,
    selected,
    options,
    onChange,
}: {
    id: string;
    disabled: boolean;
    selected: string[];
    options: ScopeOption[];
    onChange: (selected: string[]) => void;
}) {
    const [open, setOpen] = useState(false);
    const [search, setSearch] = useState('');
    const ref = useRef<HTMLDivElement>(null);

    // A click outside closes the picker without a backdrop that would cover the rest of the form.
    useEffect(() => {
        if (!open) {
            return;
        }
        const close = (event: MouseEvent) => {
            if (!ref.current?.contains(event.target as Node)) {
                setOpen(false);
            }
        };
        document.addEventListener('mousedown', close);

        return () => document.removeEventListener('mousedown', close);
    }, [open]);

    const filtered = options.filter((option) => option.label.toLowerCase().includes(search.trim().toLowerCase()));

    const toggle = (value: string) => {
        if (selected.includes(value)) {
            onChange(selected.filter((item) => item !== value));
        } else {
            onChange([...selected, value]);
        }
    };

    return (
        <div className="relative" ref={ref}>
            <button
                id={id}
                type="button"
                aria-label="Selected"
                aria-haspopup="listbox"
                aria-expanded={open}
                disabled={disabled}
                onClick={() => setOpen(!open)}
                className="border-input flex h-9 w-full items-center justify-between gap-2 rounded-md border bg-transparent px-3 text-left text-sm disabled:opacity-50"
            >
                <span className="truncate">
                    {selected.length === 0 ? 'Choose projects, environments, or resources' : `${selected.length} selected`}
                </span>
                <ChevronDown aria-hidden="true" className="size-3.5 shrink-0 opacity-60" />
            </button>
            {open && !disabled ? (
                <>
                    <div className="bg-popover absolute z-50 mt-1 w-full rounded-md border p-1 shadow-md">
                        <div className="p-1">
                            <Input
                                aria-label="Search resources"
                                placeholder="Search"
                                value={search}
                                onChange={(event) => setSearch(event.target.value)}
                                className="h-8 text-[12px]"
                            />
                        </div>
                        <div role="listbox" className="max-h-64 overflow-y-auto">
                            {filtered.length === 0 ? (
                                <p className="text-muted-foreground px-2 py-1.5 text-[12px]">
                                    No projects or resources available.
                                </p>
                            ) : (
                                filtered.map((option) => (
                                    <button
                                        key={option.value}
                                        type="button"
                                        role="option"
                                        aria-selected={selected.includes(option.value)}
                                        disabled={Boolean(option.parents?.some((parent) => selected.includes(parent)))}
                                        onClick={() => toggle(option.value)}
                                        className="hover:bg-accent flex w-full items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-sm disabled:opacity-50"
                                    >
                                        <span className="truncate">{option.label}</span>
                                        {selected.includes(option.value) ? (
                                            <Check aria-hidden="true" className="size-3.5 shrink-0" />
                                        ) : null}
                                    </button>
                                ))
                            )}
                        </div>
                    </div>
                </>
            ) : null}
        </div>
    );
}
