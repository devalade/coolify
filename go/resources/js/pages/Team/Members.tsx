import { router } from '@inertiajs/react';
import { ChevronDown, Copy, KeyRound, Link2, Mail, Search, Trash2 } from 'lucide-react';
import { useMemo, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import AccessEditor, { summarizeRows, type AccessConfig, type AccessRow } from '@/components/team/AccessEditor';
import TeamTabs, { type TeamNav } from '@/components/team/TeamTabs';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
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

interface Member {
    id: number;
    name: string;
    email: string;
    initial: string;
    role: string;
    roleRank: number;
    twoFactor: boolean | null;
    isSelf: boolean;
    accessSummary: string | null;
    accessRows: AccessRow[] | null;
    actions: string[];
}

interface Invitation {
    id: number;
    email: string;
    via: string;
    role: string;
    accessSummary: string | null;
    link: string;
}

interface Props {
    shell: Shell;
    nav: TeamNav;
    members: Member[];
    membersWithoutTwoFactor: number;
    canManage: boolean;
    canInvite: boolean;
    currentRole: string;
    invitations: Invitation[];
    access: AccessConfig | null;
    inviteRoles?: string[];
    transactionalEmailEnabled: boolean;
    transactionalEmailWarnable: boolean;
}

type SortKey = 'name' | 'email' | 'role' | 'twofa';

const PAGE_SIZE = 10;

export default function Members(props: Props) {
    const { shell, nav, members, canManage, canInvite, invitations } = props;

    const [search, setSearch] = useState('');
    const [roleFilter, setRoleFilter] = useState('all');
    const [sort, setSort] = useState<{ key: SortKey; direction: 1 | -1 }>({ key: 'name', direction: 1 });
    const [page, setPage] = useState(1);
    const [removing, setRemoving] = useState<Member | null>(null);
    const [editing, setEditing] = useState<Member | null>(null);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [processing, setProcessing] = useState(false);

    const filtered = useMemo(() => {
        const query = search.trim().toLowerCase();
        const matches = members.filter((member) => {
            const text = [member.name, member.email, member.role].join(' ').toLowerCase();

            return (!query || text.includes(query)) && (roleFilter === 'all' || member.role === roleFilter);
        });
        const compare = (left: Member, right: Member): number => {
            switch (sort.key) {
                case 'email':
                    return left.email.localeCompare(right.email);
                case 'role':
                    return left.roleRank - right.roleRank;
                case 'twofa':
                    return Number(left.twoFactor) - Number(right.twoFactor);
                default:
                    return left.name.localeCompare(right.name);
            }
        };

        return [...matches].sort(
            (left, right) => sort.direction * compare(left, right) || left.name.localeCompare(right.name),
        );
    }, [members, search, roleFilter, sort]);

    const lastPage = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
    const current = Math.min(page, lastPage);
    const visible = filtered.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE);

    const sortBy = (key: SortKey) => {
        setSort((previous) => ({ key, direction: previous.key === key && previous.direction === 1 ? -1 : 1 }));
        setPage(1);
    };

    const changeRole = (member: Member, role: string) =>
        router.post(`/team/members/${member.id}/role`, { role }, { preserveScroll: true });

    const removeMember = () => {
        if (!removing) {
            return;
        }
        router.delete(`/team/members/${removing.id}`, {
            preserveScroll: true,
            onSuccess: () => setRemoving(null),
        });
    };

    const saveAccess = (rows: AccessRow[]) => {
        if (!editing) {
            return;
        }
        router.put(
            `/team/members/${editing.id}/access`,
            { grants: rows },
            {
                preserveScroll: true,
                onStart: () => setProcessing(true),
                onFinish: () => setProcessing(false),
                onError: (bag) => setErrors(bag as Record<string, string>),
                onSuccess: () => setEditing(null),
            },
        );
    };

    return (
        <AppShell shell={shell} title="Team members">
            <div className="flex flex-col gap-5">
                <TeamTabs active="members" nav={nav} />

                <section className="bg-card rounded-xl border">
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Members</h2>
                    </header>

                    <div className="flex flex-col gap-2 border-b p-3 sm:flex-row sm:items-center sm:justify-between">
                        <div className="relative w-full max-w-sm">
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                            />
                            <Input
                                type="search"
                                aria-label="Search members"
                                placeholder="Search members"
                                className="h-8 pl-8 text-[12px]"
                                value={search}
                                onChange={(event) => {
                                    setSearch(event.target.value);
                                    setPage(1);
                                }}
                            />
                        </div>
                        <select
                            aria-label="Filter by role"
                            value={roleFilter}
                            onChange={(event) => {
                                setRoleFilter(event.target.value);
                                setPage(1);
                            }}
                            className="border-input h-8 rounded-md border bg-transparent px-2 text-[12px]"
                        >
                            <option value="all">All roles</option>
                            <option value="owner">Owner</option>
                            <option value="admin">Admin</option>
                            <option value="member">Member</option>
                        </select>
                    </div>

                    {canManage ? (
                        <p className="border-b px-4 py-2.5 text-[12px]">
                            {props.membersWithoutTwoFactor > 0 ? (
                                <span className="text-warning">
                                    {props.membersWithoutTwoFactor} of {members.length}{' '}
                                    {members.length === 1 ? 'member does' : 'members do'} not have two-factor
                                    authentication enabled.
                                </span>
                            ) : (
                                <span className="text-muted-foreground">
                                    All members have two-factor authentication enabled.
                                </span>
                            )}
                        </p>
                    ) : null}

                    {visible.length === 0 ? (
                        <p className="text-muted-foreground p-6 text-center text-[13px]">
                            No matching members. Try a different name, email address, or role.
                        </p>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full min-w-[640px] text-left text-[13px]">
                                <thead className="text-muted-foreground text-[11px] uppercase">
                                    <tr className="border-b">
                                        <SortHeader
                                            label="Name"
                                            active={sort.key === 'name'}
                                            onClick={() => sortBy('name')}
                                        />
                                        <SortHeader
                                            label="Email"
                                            active={sort.key === 'email'}
                                            onClick={() => sortBy('email')}
                                        />
                                        <SortHeader
                                            label="Role"
                                            active={sort.key === 'role'}
                                            onClick={() => sortBy('role')}
                                        />
                                        {canManage ? (
                                            <SortHeader
                                                label="2FA"
                                                active={sort.key === 'twofa'}
                                                onClick={() => sortBy('twofa')}
                                            />
                                        ) : null}
                                        <th className="px-4 py-2 text-right font-medium">Actions</th>
                                    </tr>
                                </thead>
                                <tbody className="divide-y">
                                    {visible.map((member) => (
                                        <tr key={member.id}>
                                            <td className="px-4 py-2.5">
                                                <div className="flex items-center gap-2">
                                                    <span className="bg-muted flex size-7 shrink-0 items-center justify-center rounded-lg text-[11px] font-semibold">
                                                        {member.initial}
                                                    </span>
                                                    <span className="truncate font-medium">{member.name}</span>
                                                    {member.isSelf ? <Badge variant="outline">You</Badge> : null}
                                                </div>
                                            </td>
                                            <td className="px-4 py-2.5">
                                                <div className="text-muted-foreground truncate text-[12px]">
                                                    {member.email}
                                                </div>
                                                {member.accessSummary ? (
                                                    <div className="text-muted-foreground truncate text-[11px]">
                                                        Access: {member.accessSummary}
                                                    </div>
                                                ) : null}
                                            </td>
                                            <td className="px-4 py-2.5">
                                                <button
                                                    type="button"
                                                    title={`Filter by ${member.role}`}
                                                    onClick={() => {
                                                        setRoleFilter(roleFilter === member.role ? 'all' : member.role);
                                                        setPage(1);
                                                    }}
                                                >
                                                    <Badge variant="outline" className="capitalize">
                                                        {member.role}
                                                    </Badge>
                                                </button>
                                            </td>
                                            {canManage ? (
                                                <td className="px-4 py-2.5 text-[12px]">
                                                    {member.twoFactor ? (
                                                        'Enabled'
                                                    ) : (
                                                        <span className="text-warning">Not set up</span>
                                                    )}
                                                </td>
                                            ) : null}
                                            <td className="px-4 py-2.5 text-right">
                                                {member.actions.length > 0 ? (
                                                    <MemberActions
                                                        member={member}
                                                        onRole={(role) => changeRole(member, role)}
                                                        onAccess={() => {
                                                            setErrors({});
                                                            setEditing(member);
                                                        }}
                                                        onRemove={() => setRemoving(member)}
                                                    />
                                                ) : null}
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}

                    {filtered.length > PAGE_SIZE ? (
                        <footer className="text-muted-foreground flex items-center justify-between gap-3 border-t px-4 py-2 text-[11px]">
                            <span>
                                {(current - 1) * PAGE_SIZE + 1}-{Math.min(current * PAGE_SIZE, filtered.length)} of{' '}
                                {filtered.length}
                            </span>
                            <div className="flex gap-1">
                                <Button
                                    variant="outline"
                                    size="sm"
                                    disabled={current <= 1}
                                    onClick={() => setPage(current - 1)}
                                >
                                    Previous
                                </Button>
                                <Button
                                    variant="outline"
                                    size="sm"
                                    disabled={current >= lastPage}
                                    onClick={() => setPage(current + 1)}
                                >
                                    Next
                                </Button>
                            </div>
                        </footer>
                    ) : null}
                </section>

                {canInvite && props.access ? <InviteForm {...props} access={props.access} /> : null}
                {canInvite && invitations.length > 0 ? <PendingInvitations invitations={invitations} /> : null}
            </div>

            <Dialog open={removing !== null} onOpenChange={(open) => !open && setRemoving(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Remove team member?</DialogTitle>
                        <DialogDescription>
                            {removing?.name} loses access to all resources of this team.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRemoving(null)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={removeMember}>
                            Remove member
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {editing && props.access ? (
                <AccessEditor
                    key={editing.id}
                    open
                    title={`Access for ${editing.name}`}
                    subtitle={`Current access: ${editing.accessSummary ?? ''}`}
                    config={props.access}
                    initial={editing.accessRows ?? props.access.defaultRows}
                    errors={errors}
                    processing={processing}
                    onSave={saveAccess}
                    onClose={() => setEditing(null)}
                />
            ) : null}
        </AppShell>
    );
}

function SortHeader({ label, active, onClick }: { label: string; active: boolean; onClick: () => void }) {
    return (
        <th className="px-4 py-2 font-medium">
            <button
                type="button"
                onClick={onClick}
                className={active ? 'text-foreground uppercase' : 'hover:text-foreground uppercase'}
            >
                {label}
            </button>
        </th>
    );
}

function MemberActions({
    member,
    onRole,
    onAccess,
    onRemove,
}: {
    member: Member;
    onRole: (role: string) => void;
    onAccess: () => void;
    onRemove: () => void;
}) {
    const has = (action: string) => member.actions.includes(action);

    return (
        <DropdownMenu>
            <DropdownMenuTrigger
                aria-label={`Actions for ${member.name}`}
                className="hover:bg-accent inline-flex size-7 items-center justify-center rounded-md"
            >
                <ChevronDown aria-hidden="true" className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                {has('make-owner') ? (
                    <DropdownMenuItem onClick={() => onRole('owner')}>Make owner</DropdownMenuItem>
                ) : null}
                {has('make-admin') ? (
                    <DropdownMenuItem onClick={() => onRole('admin')}>Make admin</DropdownMenuItem>
                ) : null}
                {has('make-member') ? (
                    <DropdownMenuItem onClick={() => onRole('member')}>Make member</DropdownMenuItem>
                ) : null}
                {has('edit-access') ? <DropdownMenuItem onClick={onAccess}>Edit access</DropdownMenuItem> : null}
                <DropdownMenuSeparator />
                {has('remove') ? (
                    <DropdownMenuItem variant="destructive" onClick={onRemove}>
                        Remove member
                    </DropdownMenuItem>
                ) : null}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}

function InviteForm({
    access,
    inviteRoles = [],
    transactionalEmailEnabled,
    transactionalEmailWarnable,
}: Props & { access: AccessConfig }) {
    const [email, setEmail] = useState('');
    const [role, setRole] = useState('member');
    const [grants, setGrants] = useState<AccessRow[] | null>(null);
    const [choosing, setChoosing] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [processing, setProcessing] = useState(false);

    const rows = grants ?? access.defaultRows;
    const summary = summarizeRows(rows, access.levels);

    const send = (via: 'link' | 'email') => {
        router.post(
            '/team/invitations',
            { email, role, via, grants: role === 'member' ? grants : null },
            {
                preserveScroll: true,
                onStart: () => setProcessing(true),
                onFinish: () => setProcessing(false),
                onError: (bag) => setErrors(bag as Record<string, string>),
                onSuccess: () => {
                    setEmail('');
                    setErrors({});
                },
            },
        );
    };

    return (
        <section className="bg-card rounded-xl border">
            <header className="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3">
                <div>
                    <h2 className="text-[13px] font-semibold">Invite a member</h2>
                    <p className="text-muted-foreground text-[11px]">
                        Create a reusable invitation link or deliver it by email.
                    </p>
                </div>
                <div className="flex gap-2">
                    {transactionalEmailEnabled ? (
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={processing}
                            onClick={() => send('email')}
                        >
                            <Mail aria-hidden="true" className="size-3.5" />
                            Send email
                        </Button>
                    ) : null}
                    <Button type="button" size="sm" disabled={processing} onClick={() => send('link')}>
                        <Link2 aria-hidden="true" className="size-3.5" />
                        Generate link
                    </Button>
                </div>
            </header>

            {transactionalEmailWarnable ? (
                <p className="text-warning border-b px-4 py-2.5 text-[12px]">
                    Email delivery is not configured. Configure transactional email in instance settings to send
                    invitations directly.
                </p>
            ) : null}

            <div className="grid gap-4 p-4 lg:grid-cols-2">
                <div className="grid gap-1.5">
                    <Label htmlFor="u18-invite-email">Email address</Label>
                    <Input
                        id="u18-invite-email"
                        type="email"
                        placeholder="teammate@example.com"
                        value={email}
                        onChange={(event) => setEmail(event.target.value)}
                    />
                    {errors.email ? <p className="text-destructive-foreground text-[11px]">{errors.email}</p> : null}
                </div>
                <div className="flex items-end gap-2">
                    <div className="grid min-w-0 flex-1 gap-1.5">
                        <Label htmlFor="u18-invite-role">Role</Label>
                        <select
                            id="u18-invite-role"
                            value={role}
                            onChange={(event) => setRole(event.target.value)}
                            className="border-input h-9 rounded-md border bg-transparent px-3 text-sm capitalize"
                        >
                            {inviteRoles.map((option) => (
                                <option key={option} value={option}>
                                    {option}
                                </option>
                            ))}
                        </select>
                    </div>
                    {role === 'member' ? (
                        <Button type="button" variant="outline" onClick={() => setChoosing(true)}>
                            <KeyRound aria-hidden="true" className="size-3.5" />
                            Scopes
                        </Button>
                    ) : null}
                </div>
                {role === 'member' ? (
                    <p className="text-muted-foreground text-[12px] lg:col-span-2">
                        Scopes: <span className="text-foreground">{summary}</span>
                    </p>
                ) : null}
            </div>

            {choosing ? (
                <AccessEditor
                    open
                    title="Access for the invited member"
                    subtitle="The member gets these scopes when they accept the invitation."
                    config={access}
                    initial={rows}
                    errors={errors}
                    processing={false}
                    onSave={(chosen) => {
                        setGrants(chosen);
                        setChoosing(false);
                    }}
                    onClose={() => setChoosing(false)}
                />
            ) : null}
        </section>
    );
}

function PendingInvitations({ invitations }: { invitations: Invitation[] }) {
    const [revoking, setRevoking] = useState<Invitation | null>(null);
    const [copied, setCopied] = useState<number | null>(null);

    const copy = async (invitation: Invitation) => {
        await navigator.clipboard.writeText(invitation.link);
        setCopied(invitation.id);
    };

    const revoke = () => {
        if (!revoking) {
            return;
        }
        router.delete(`/team/invitations/${revoking.id}`, {
            preserveScroll: true,
            onSuccess: () => setRevoking(null),
        });
    };

    return (
        <section className="bg-card rounded-xl border">
            <header className="border-b px-4 py-3">
                <h2 className="text-[13px] font-semibold">Pending invitations</h2>
                <p className="text-muted-foreground text-[11px]">Invitation links that have not been accepted yet.</p>
            </header>
            <div className="overflow-x-auto">
                <table className="w-full min-w-[600px] text-left text-[13px]">
                    <thead className="text-muted-foreground text-[11px] uppercase">
                        <tr className="border-b">
                            <th className="px-4 py-2 font-medium">Email</th>
                            <th className="px-4 py-2 font-medium">Method</th>
                            <th className="px-4 py-2 font-medium">Role</th>
                            <th className="px-4 py-2 font-medium">Link</th>
                            <th className="px-4 py-2 text-right font-medium">Actions</th>
                        </tr>
                    </thead>
                    <tbody className="divide-y">
                        {invitations.map((invitation) => (
                            <tr key={invitation.id}>
                                <td className="px-4 py-2.5 font-medium">{invitation.email}</td>
                                <td className="text-muted-foreground px-4 py-2.5 text-[12px] capitalize">
                                    {invitation.via}
                                </td>
                                <td className="px-4 py-2.5 text-[12px]">
                                    <div className="capitalize">{invitation.role}</div>
                                    {invitation.accessSummary ? (
                                        <div className="text-muted-foreground text-[11px]">
                                            {invitation.accessSummary}
                                        </div>
                                    ) : null}
                                </td>
                                <td className="px-4 py-2.5">
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        aria-label={`Copy invitation link for ${invitation.email}`}
                                        onClick={() => void copy(invitation)}
                                    >
                                        <Copy aria-hidden="true" className="size-3.5" />
                                        {copied === invitation.id ? 'Copied' : null}
                                    </Button>
                                </td>
                                <td className="px-4 py-2.5 text-right">
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        aria-label={`Revoke invitation for ${invitation.email}`}
                                        onClick={() => setRevoking(invitation)}
                                    >
                                        <Trash2 aria-hidden="true" className="text-destructive-foreground size-3.5" />
                                    </Button>
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>

            <Dialog open={revoking !== null} onOpenChange={(open) => !open && setRevoking(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Revoke invitation?</DialogTitle>
                        <DialogDescription>The invitation link for {revoking?.email} stops working.</DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setRevoking(null)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={revoke}>
                            Revoke invitation
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </section>
    );
}
