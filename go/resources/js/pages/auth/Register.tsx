import { Form, Link } from '@inertiajs/react';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface RegisterProps {
    status?: string | null;
    error?: string | null;
    firstUser: boolean;
    rootSetup: 'predefined' | 'pending' | 'open' | 'closed';
    setupMinutes: number;
}

export default function Register({ status, error, firstUser, rootSetup, setupMinutes }: RegisterProps) {
    return (
        <AuthShell
            title="Coolify"
            description={firstUser ? 'Create the root account for this instance.' : 'Create your account to get started.'}
            status={status}
            error={error}
            footer={
                firstUser ? null : (
                    <>
                        Already have an account?{' '}
                        <Link href="/login" className="text-primary underline underline-offset-4">
                            Sign in
                        </Link>
                    </>
                )
            }
        >
            <SetupNotice rootSetup={rootSetup} firstUser={firstUser} setupMinutes={setupMinutes} />
            {firstUser && rootSetup === 'closed' ? null : (
                <Form action="/register" method="post" className="flex flex-col gap-4">
                    {({ errors, processing }) => (
                        <>
                            <FormErrors errors={errors} />
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="name">Name</Label>
                                <Input id="name" name="name" type="text" autoComplete="name" autoFocus required />
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="email">Email</Label>
                                <Input id="email" name="email" type="email" autoComplete="email" required />
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="password">Password</Label>
                                <Input
                                    id="password"
                                    name="password"
                                    type="password"
                                    autoComplete="new-password"
                                    required
                                />
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="password_confirmation">Password again</Label>
                                <Input
                                    id="password_confirmation"
                                    name="password_confirmation"
                                    type="password"
                                    autoComplete="new-password"
                                    required
                                />
                            </div>
                            <p className="text-muted-foreground text-xs">
                                Use at least 8 characters with uppercase, lowercase, number, and symbol.
                            </p>
                            <Button type="submit" className="w-full" disabled={processing}>
                                Create account
                            </Button>
                        </>
                    )}
                </Form>
            )}
        </AuthShell>
    );
}

function SetupNotice({
    rootSetup,
    firstUser,
    setupMinutes,
}: {
    rootSetup: RegisterProps['rootSetup'];
    firstUser: boolean;
    setupMinutes: number;
}) {
    if (!firstUser) {
        return null;
    }
    if (rootSetup === 'predefined') {
        return (
            <Alert>
                <AlertTitle>Root user not created</AlertTitle>
                <AlertDescription>
                    Coolify creates the root account from the ROOT_USER_* values in /data/coolify/source/.env, but it
                    rejected them. Read the reason in the logs, then run the installer again with corrected values.
                </AlertDescription>
            </Alert>
        );
    }
    if (rootSetup === 'pending') {
        return (
            <Alert>
                <AlertTitle>Coolify is starting</AlertTitle>
                <AlertDescription>Coolify has not finished its start-up tasks. Wait a few seconds, then reload.</AlertDescription>
            </Alert>
        );
    }
    if (rootSetup === 'closed') {
        return (
            <Alert>
                <AlertTitle>Setup window closed</AlertTitle>
                <AlertDescription>
                    You can create the root account only in the first {setupMinutes} minutes after Coolify starts. Run
                    docker restart coolify on the server, then reload this page.
                </AlertDescription>
            </Alert>
        );
    }
    if (firstUser) {
        return (
            <Alert>
                <AlertTitle>Full instance access</AlertTitle>
                <AlertDescription>
                    This first account becomes the root user. Create it within {setupMinutes} minutes after Coolify
                    starts.
                </AlertDescription>
            </Alert>
        );
    }

    return null;
}
