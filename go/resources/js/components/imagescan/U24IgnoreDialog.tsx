import { router } from '@inertiajs/react';
import { useState } from 'react';

import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';

import U24Select from './U24Select';

export interface U24IgnoreTarget {
    target: string;
    kind: 'vulnerability' | 'package';
    owner: string;
    neverAllowed: boolean;
}

/** The modal every Ignore button opens. A refused ignore keeps it open with the message. */
export default function U24IgnoreDialog({
    base,
    target,
    canIgnoreForTeam,
    onClose,
}: {
    base: string;
    target: U24IgnoreTarget | null;
    canIgnoreForTeam: boolean;
    onClose: () => void;
}) {
    const [reason, setReason] = useState('');
    const [scope, setScope] = useState('resource');
    const [expires, setExpires] = useState('90');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');

    const close = () => {
        setReason('');
        setScope('resource');
        setExpires('90');
        setError('');
        onClose();
    };

    const submit = () => {
        if (target === null || busy || reason.trim() === '') {
            return;
        }
        setBusy(true);
        setError('');
        router.post(
            `${base}/vulnerabilities/ignore`,
            {
                target: target.target,
                kind: target.kind,
                scope,
                expires: !target.neverAllowed && expires === 'never' ? '90' : expires,
                reason,
                owner: target.owner,
            },
            {
                preserveScroll: true,
                onSuccess: close,
                onError: (errors) => setError(Object.values(errors)[0] ?? 'Could not ignore.'),
                onFinish: () => setBusy(false),
            },
        );
    };

    return (
        <Dialog open={target !== null} onOpenChange={(open) => !open && close()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{target?.kind === 'package' ? 'Ignore package' : 'Ignore finding'}</DialogTitle>
                    <DialogDescription className="font-mono break-all">{target?.target}</DialogDescription>
                </DialogHeader>
                <form
                    className="flex flex-col gap-4"
                    onSubmit={(event) => {
                        event.preventDefault();
                        submit();
                    }}
                >
                    <div className="grid gap-1.5">
                        <Label htmlFor="u24-ignore-reason">Reason</Label>
                        <textarea
                            id="u24-ignore-reason"
                            rows={3}
                            maxLength={500}
                            required
                            value={reason}
                            onChange={(event) => setReason(event.target.value)}
                            placeholder="Why this does not affect the app"
                            className="border-input rounded-md border bg-transparent px-3 py-2 text-sm"
                        />
                    </div>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u24-ignore-scope">Scope</Label>
                            <U24Select
                                id="u24-ignore-scope"
                                value={scope}
                                onChange={setScope}
                                options={[
                                    { value: 'resource', label: 'This resource' },
                                    ...(canIgnoreForTeam ? [{ value: 'team', label: 'All team resources' }] : []),
                                ]}
                            />
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u24-ignore-expires">Expires</Label>
                            <U24Select
                                id="u24-ignore-expires"
                                value={expires}
                                onChange={setExpires}
                                options={[
                                    { value: '30', label: '30 days' },
                                    { value: '90', label: '90 days' },
                                    ...(target?.neverAllowed ? [{ value: 'never', label: 'Never' }] : []),
                                ]}
                            />
                            {target !== null && !target.neverAllowed ? (
                                <p className="text-muted-foreground text-[11px]">
                                    Attackers are using or are likely to use this problem, so its ignore expires.
                                </p>
                            ) : null}
                        </div>
                    </div>
                    {error !== '' ? (
                        <p role="alert" className="text-error text-[12px]">
                            {error}
                        </p>
                    ) : null}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={close}>
                            Cancel
                        </Button>
                        <Button type="submit" disabled={busy || reason.trim() === ''}>
                            Ignore
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
