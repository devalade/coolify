import { Form } from '@inertiajs/react';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';

import AuthShell, { FormErrors } from '../auth/AuthShell';

interface InvitationAcceptProps {
    status?: string | null;
    error?: string | null;
    teamName: string;
    role: string;
    alreadyMember: boolean;
    formAction: string;
    token?: string;
}

export default function InvitationAccept({
    status,
    error,
    teamName,
    role,
    alreadyMember,
    formAction,
    token,
}: InvitationAcceptProps) {
    return (
        <AuthShell title="Coolify" description="Review your invitation to join a team." status={status} error={error}>
            <p className="text-muted-foreground text-sm">You have been invited to collaborate on Coolify.</p>

            <dl className="divide-border border-border divide-y rounded-lg border text-sm">
                <div className="flex items-center justify-between gap-4 px-3 py-2.5">
                    <dt className="text-muted-foreground">Team</dt>
                    <dd className="min-w-0 truncate font-medium">{teamName}</dd>
                </div>
                <div className="flex items-center justify-between gap-4 px-3 py-2.5">
                    <dt className="text-muted-foreground">Role</dt>
                    <dd className="font-medium">{role}</dd>
                </div>
            </dl>

            {alreadyMember ? (
                <Alert>
                    <AlertDescription>
                        You are already a member of this team. Dismiss the invitation to continue.
                    </AlertDescription>
                </Alert>
            ) : null}

            <Form action={formAction} method="post" className="flex flex-col gap-4">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        {token ? <input type="hidden" name="token" value={token} /> : null}
                        <Button type="submit" className="w-full" disabled={processing}>
                            {alreadyMember ? 'Dismiss invitation' : 'Accept invitation'}
                        </Button>
                    </>
                )}
            </Form>
        </AuthShell>
    );
}
