export interface ProfileIdentity {
    id: number;
    name: string;
    email: string;
    initial: string;
    avatarUrl: string;
}

export interface ProfileSso {
    enabled: boolean;
    providerLabel: string;
}

export interface ProfileEmailChange {
    pendingEmail: string;
    verifying: boolean;
    expiryMinutes: number;
    available: boolean;
}

export interface ProfileTwoFactor {
    enabled: boolean;
    pending: boolean;
    qrCodeSvg: string;
    setupKey: string;
    setupUrl: string;
    recoveryCodes: string[];
}

export interface ProfilePasskey {
    id: number;
    name: string;
    createdAt: string | null;
    lastUsedAt: string | null;
}

export interface ProfilePasskeys {
    enabled: boolean;
    available: boolean;
    addForm: boolean;
    items: ProfilePasskey[];
}

export interface ProfileDanger {
    blockers: string[];
    actions: string[];
}

export interface ProfileConfirm {
    twoFactorPassword: boolean;
    dangerPassword: boolean;
}

/** The props of GET /profile, built by handlers/profile. */
export interface ProfileProps {
    profile: ProfileIdentity;
    sso: ProfileSso;
    email: ProfileEmailChange;
    twoFactor: ProfileTwoFactor;
    passkeys: ProfilePasskeys;
    danger: ProfileDanger;
    confirm: ProfileConfirm;
}

/** A card of the profile page, in the frame of the team pages. */
export const sectionClass = 'bg-card rounded-xl border';
