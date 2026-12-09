import { Form } from '@inertiajs/react';
import { useState } from 'react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface TeamOption {
    id: number;
    name: string;
}

interface TwoFactorRequiredProps {
    status?: string | null;
    error?: string | null;
    teamName?: string | null;
    confirmed: boolean;
    hasSecret: boolean;
    qrCodeSvg?: string;
    qrCodeUrl?: string;
    secretKey?: string;
    recoveryCodes?: string[];
    teamsWithoutTwoFactor: TeamOption[];
}

/** The page a team that requires two-factor authentication sends its members to. */
export default function TwoFactorRequired({
    status,
    error,
    teamName,
    confirmed,
    hasSecret,
    qrCodeSvg,
    qrCodeUrl,
    secretKey,
    recoveryCodes,
    teamsWithoutTwoFactor,
}: TwoFactorRequiredProps) {
    const [showManualSetup, setShowManualSetup] = useState(false);

    return (
        <AuthShell
            title="Two-factor authentication required"
            description={`${teamName ?? 'Your team'} requires two-factor authentication. Configure it to continue.`}
            status={status}
            error={error}
            footer={
                confirmed ? null : (
                    <>
                        Not now?{' '}
                        <Form action="/logout" method="post" className="inline">
                            <button type="submit" className="text-primary underline underline-offset-4">
                                Log out
                            </button>
                        </Form>
                    </>
                )
            }
        >
            <div className="flex flex-col gap-4">
                {confirmed ? (
                    <>
                        <p className="text-muted-foreground text-sm">
                            Two-factor authentication is on. Save these recovery codes in a safe place.
                        </p>
                        <div className="bg-muted grid gap-2 rounded-lg border p-4 font-mono text-xs sm:grid-cols-2">
                            {(recoveryCodes ?? []).map((code) => (
                                <div key={code}>{code}</div>
                            ))}
                        </div>
                        <a href="/" className="text-primary text-center text-sm underline underline-offset-4">
                            Continue
                        </a>
                    </>
                ) : hasSecret ? (
                    <>
                        {qrCodeSvg ? (
                            <div
                                className="flex items-center justify-center rounded-lg border bg-white p-5"
                                dangerouslySetInnerHTML={{ __html: qrCodeSvg }}
                            />
                        ) : null}
                        <p className="text-muted-foreground text-sm">
                            Scan the QR code, then enter the current code from your authenticator.
                        </p>
                        <Form action="/user/confirmed-two-factor-authentication" method="post" className="flex flex-col gap-4">
                            {({ errors, processing }) => (
                                <>
                                    <FormErrors errors={errors} />
                                    <div className="flex flex-col gap-2">
                                        <Label htmlFor="code">One-time code</Label>
                                        <Input
                                            id="code"
                                            name="code"
                                            inputMode="numeric"
                                            pattern="[0-9]*"
                                            autoComplete="one-time-code"
                                            autoFocus
                                            required
                                        />
                                    </div>
                                    <Button type="submit" className="w-full" disabled={processing}>
                                        Validate 2FA
                                    </Button>
                                </>
                            )}
                        </Form>
                        <div className="flex flex-col gap-2">
                            {showManualSetup ? (
                                <div className="flex flex-col gap-2 text-xs">
                                    <p className="font-mono break-all">{secretKey}</p>
                                    <p className="font-mono break-all">{qrCodeUrl}</p>
                                </div>
                            ) : null}
                            <Button type="button" variant="outline" onClick={() => setShowManualSetup(!showManualSetup)}>
                                {showManualSetup ? 'Hide manual setup' : 'Show manual setup'}
                            </Button>
                        </div>
                    </>
                ) : (
                    <Form action="/user/two-factor-authentication" method="post">
                        {({ processing }) => (
                            <Button type="submit" className="w-full" disabled={processing}>
                                Configure 2FA
                            </Button>
                        )}
                    </Form>
                )}

                {!confirmed && teamsWithoutTwoFactor.length > 0 ? (
                    <div className="flex flex-col gap-2 border-t pt-4">
                        <p className="text-muted-foreground text-sm">Or switch to a team that does not require 2FA:</p>
                        {teamsWithoutTwoFactor.map((team) => (
                            <Form key={team.id} action="/two-factor-required/switch-team" method="post">
                                {({ processing }) => (
                                    <>
                                        <input type="hidden" name="team_id" value={team.id} />
                                        <Button type="submit" variant="outline" className="w-full" disabled={processing}>
                                            {team.name}
                                        </Button>
                                    </>
                                )}
                            </Form>
                        ))}
                    </div>
                ) : null}
            </div>
        </AuthShell>
    );
}
