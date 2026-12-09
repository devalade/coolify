import { Form } from '@inertiajs/react';
import { type FormEvent, useState } from 'react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface TwoFactorChallengeProps {
    status?: string | null;
    error?: string | null;
}

/** The page that asks for the second factor of a sign-in. */
export default function TwoFactorChallenge({ status, error }: TwoFactorChallengeProps) {
    const [showRecovery, setShowRecovery] = useState(false);
    const [code, setCode] = useState('');

    function setAuthenticatorCode(event: FormEvent<HTMLInputElement>) {
        setCode(event.currentTarget.value.replace(/\D/g, '').slice(0, 6));
    }

    return (
        <AuthShell
            title="Coolify"
            description="Verify your identity to finish signing in."
            status={status}
            error={error}
            footer={
                <>
                    Not your account?{' '}
                    <a href="/login" className="text-primary underline underline-offset-4">
                        Back to login
                    </a>
                </>
            }
        >
            <Form action="/two-factor-challenge" method="post" className="flex flex-col gap-4">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        <p className="text-muted-foreground text-sm">
                            {showRecovery
                                ? 'Enter one of the recovery codes you saved when setting up two-factor authentication.'
                                : 'Enter the 6-digit code from your authenticator app.'}
                        </p>

                        {showRecovery ? (
                            <div className="flex flex-col gap-3">
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="recovery_code">Recovery code</Label>
                                    <Input
                                        id="recovery_code"
                                        name="recovery_code"
                                        autoComplete="one-time-code"
                                        autoFocus
                                    />
                                </div>
                                <button
                                    type="button"
                                    className="text-primary self-center text-sm underline underline-offset-4"
                                    onClick={() => setShowRecovery(false)}
                                >
                                    Use an authenticator code
                                </button>
                            </div>
                        ) : (
                            <div className="flex flex-col gap-3">
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="code">Authentication code</Label>
                                    <Input
                                        id="code"
                                        name="code"
                                        inputMode="numeric"
                                        pattern="[0-9]*"
                                        maxLength={6}
                                        autoComplete="one-time-code"
                                        autoFocus
                                        value={code}
                                        onChange={setAuthenticatorCode}
                                    />
                                </div>
                                <button
                                    type="button"
                                    className="text-primary self-center text-sm underline underline-offset-4"
                                    onClick={() => setShowRecovery(true)}
                                >
                                    Use a recovery code
                                </button>
                            </div>
                        )}

                        <Button type="submit" className="w-full" disabled={processing}>
                            Verify and continue
                        </Button>
                    </>
                )}
            </Form>
        </AuthShell>
    );
}
