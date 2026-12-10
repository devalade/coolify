import { router, useForm } from '@inertiajs/react';
import { useRef, useState, type FormEvent } from 'react';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import { sectionClass, type ProfileEmailChange, type ProfileIdentity, type ProfileSso } from './types';

interface ProfileDetailsProps {
    profile: ProfileIdentity;
    sso: ProfileSso;
    email: ProfileEmailChange;
}

/** The avatar JPEG the browser sends: a centered square at 256 pixels, as the PHP page makes it. */
async function squareJpeg(file: File): Promise<File> {
    const bitmap = await createImageBitmap(file);
    const crop = Math.min(bitmap.width, bitmap.height);
    const canvas = document.createElement('canvas');
    canvas.width = 256;
    canvas.height = 256;
    const context = canvas.getContext('2d');
    if (context === null) {
        throw new Error('The canvas is not available.');
    }
    context.fillStyle = '#ffffff';
    context.fillRect(0, 0, 256, 256);
    context.drawImage(bitmap, (bitmap.width - crop) / 2, (bitmap.height - crop) / 2, crop, crop, 0, 0, 256, 256);
    bitmap.close();

    const blob = await new Promise<Blob>((resolve, reject) => {
        canvas.toBlob(
            (value) => (value ? resolve(value) : reject(new Error('JPEG compression failed'))),
            'image/jpeg',
            0.8,
        );
    });

    return new File([blob], 'avatar.jpg', { type: 'image/jpeg' });
}

function Avatar({ profile }: { profile: ProfileIdentity }) {
    return (
        <div className="bg-muted text-muted-foreground flex size-16 shrink-0 items-center justify-center overflow-hidden rounded-xl text-2xl font-semibold">
            {profile.avatarUrl ? (
                <img src={profile.avatarUrl} alt={profile.name} className="size-full object-cover" />
            ) : (
                <span aria-hidden="true">{profile.initial}</span>
            )}
        </div>
    );
}

function AvatarField({ profile }: { profile: ProfileIdentity }) {
    const input = useRef<HTMLInputElement>(null);
    const [processing, setProcessing] = useState(false);
    const [error, setError] = useState('');

    const choose = async (file: File | undefined) => {
        if (file === undefined) {
            return;
        }
        setProcessing(true);
        setError('');
        try {
            const jpeg = await squareJpeg(file);
            router.post(
                '/profile/avatar',
                { avatar: jpeg },
                {
                    forceFormData: true,
                    preserveScroll: true,
                    onError: (errors) => setError(errors.avatar ?? 'The image could not be uploaded.'),
                    onFinish: () => setProcessing(false),
                },
            );
        } catch {
            setProcessing(false);
            setError('The image could not be processed in this browser.');
        }
        if (input.current) {
            input.current.value = '';
        }
    };

    return (
        <div className="grid gap-1.5 sm:col-span-2">
            <Label>Avatar</Label>
            <div className="flex items-center gap-4">
                <Avatar profile={profile} />
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                    <div className="flex flex-wrap gap-2">
                        <input
                            ref={input}
                            type="file"
                            accept="image/jpeg,image/png,image/webp"
                            className="hidden"
                            aria-label="Choose a profile picture"
                            onChange={(event) => void choose(event.target.files?.[0])}
                        />
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={processing}
                            onClick={() => input.current?.click()}
                        >
                            {processing ? 'Uploading…' : 'Browse…'}
                        </Button>
                        {profile.avatarUrl ? (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                disabled={processing}
                                onClick={() => router.delete('/profile/avatar', { preserveScroll: true })}
                            >
                                Remove
                            </Button>
                        ) : null}
                    </div>
                    <p className="text-muted-foreground text-[11px]">
                        JPG, PNG, or WebP. Shown in the user menu and team member lists.
                    </p>
                    {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
                </div>
            </div>
        </div>
    );
}

function EmailDialog({
    email,
    open,
    onOpenChange,
}: {
    email: ProfileEmailChange;
    open: boolean;
    onOpenChange: (open: boolean) => void;
}) {
    const request = useForm({ newEmail: '' });
    const verify = useForm({ code: '' });

    const send = (event: FormEvent) => {
        event.preventDefault();
        request.post('/profile/email', { preserveScroll: true, onSuccess: () => request.reset() });
    };
    const confirm = (event: FormEvent) => {
        event.preventDefault();
        verify.post('/profile/email/verify', {
            preserveScroll: true,
            onSuccess: () => {
                verify.reset();
                onOpenChange(false);
            },
        });
    };
    const cancel = () => {
        router.delete('/profile/email', { preserveScroll: true, onSuccess: () => onOpenChange(false) });
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                {email.verifying ? (
                    <form onSubmit={confirm} className="grid gap-4">
                        <DialogHeader>
                            <DialogTitle>Verify new email</DialogTitle>
                            <DialogDescription>Code sent to {email.pendingEmail}.</DialogDescription>
                        </DialogHeader>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u19-email-code">Verification code</Label>
                            <Input
                                id="u19-email-code"
                                inputMode="numeric"
                                maxLength={6}
                                value={verify.data.code}
                                onChange={(event) => verify.setData('code', event.target.value)}
                            />
                            {verify.errors.code ? (
                                <p className="text-destructive-foreground text-[11px]">{verify.errors.code}</p>
                            ) : null}
                            <p className="text-muted-foreground text-[11px]">
                                The code expires after {email.expiryMinutes} minutes.
                            </p>
                        </div>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={cancel}>
                                Cancel request
                            </Button>
                            <Button
                                type="button"
                                variant="outline"
                                onClick={() => router.post('/profile/email/resend', {}, { preserveScroll: true })}
                            >
                                Resend code
                            </Button>
                            <Button type="submit" disabled={verify.processing || verify.data.code.length !== 6}>
                                Verify email
                            </Button>
                        </DialogFooter>
                    </form>
                ) : (
                    <form onSubmit={send} className="grid gap-4">
                        <DialogHeader>
                            <DialogTitle>Change email</DialogTitle>
                            <DialogDescription>
                                A six-digit verification code will be sent to the new address.
                            </DialogDescription>
                        </DialogHeader>
                        {email.available ? null : (
                            <Alert>
                                <AlertTitle>Email is not configured</AlertTitle>
                                <AlertDescription>
                                    The instance cannot send the code. Ask an administrator to set up email.
                                </AlertDescription>
                            </Alert>
                        )}
                        <div className="grid gap-1.5">
                            <Label htmlFor="u19-new-email">New email address</Label>
                            <Input
                                id="u19-new-email"
                                type="email"
                                value={request.data.newEmail}
                                onChange={(event) => request.setData('newEmail', event.target.value)}
                            />
                            {request.errors.newEmail ? (
                                <p className="text-destructive-foreground text-[11px]">{request.errors.newEmail}</p>
                            ) : null}
                        </div>
                        <DialogFooter>
                            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                                Close
                            </Button>
                            <Button type="submit" disabled={request.processing || request.data.newEmail === ''}>
                                Send code
                            </Button>
                        </DialogFooter>
                    </form>
                )}
            </DialogContent>
        </Dialog>
    );
}

/** The profile details card: avatar, name, and the verified sign-in address. */
export default function ProfileDetails({ profile, sso, email }: ProfileDetailsProps) {
    const form = useForm({ name: profile.name });
    const [emailOpen, setEmailOpen] = useState(email.verifying);

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch('/profile', { preserveScroll: true });
    };

    return (
        <>
            <form onSubmit={submit} className={sectionClass}>
                <header className="flex items-start justify-between gap-3 border-b px-4 py-3">
                    <div>
                        <h2 className="text-[13px] font-semibold">Profile details</h2>
                        <p className="text-muted-foreground text-[11px]">
                            Your avatar, display name, and verified sign-in address.
                        </p>
                    </div>
                    <Button type="submit" size="sm" disabled={form.processing || !form.isDirty}>
                        Save
                    </Button>
                </header>

                <div className="grid gap-4 p-4 sm:grid-cols-2">
                    <AvatarField profile={profile} />
                    <div className="grid gap-1.5">
                        <Label htmlFor="u19-name">Name</Label>
                        <Input
                            id="u19-name"
                            value={form.data.name}
                            onChange={(event) => form.setData('name', event.target.value)}
                        />
                        {form.errors.name ? (
                            <p className="text-destructive-foreground text-[11px]">{form.errors.name}</p>
                        ) : null}
                    </div>
                    <div className="grid gap-1.5">
                        <Label htmlFor="u19-email">Email</Label>
                        <div className="flex gap-2">
                            <Input id="u19-email" value={profile.email} readOnly />
                            <Button
                                type="button"
                                variant="outline"
                                disabled={sso.enabled}
                                onClick={() => setEmailOpen(true)}
                            >
                                {email.verifying ? 'Verify' : 'Change'}
                            </Button>
                        </div>
                        {email.verifying ? (
                            <p className="text-muted-foreground text-[11px]">
                                Waiting for the code sent to {email.pendingEmail}.
                            </p>
                        ) : null}
                    </div>
                </div>
            </form>

            {sso.enabled ? (
                <Alert>
                    <AlertTitle>Email managed by SSO</AlertTitle>
                    <AlertDescription>
                        Signed in with SSO{sso.providerLabel ? ` (${sso.providerLabel})` : ''}. Email is managed by your
                        SSO provider.
                    </AlertDescription>
                </Alert>
            ) : (
                <EmailDialog email={email} open={emailOpen} onOpenChange={setEmailOpen} />
            )}
        </>
    );
}
