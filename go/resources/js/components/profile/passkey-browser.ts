import { getJSON, postJSON } from '@/components/shared/u11-http';

interface CreationOptionsJSON {
    challenge: string;
    user: { id: string; name: string; displayName: string };
    excludeCredentials?: { id: string; type: string; transports?: string[] }[];
    [key: string]: unknown;
}

interface JSONCapable {
    parseCreationOptionsFromJSON?: (options: CreationOptionsJSON) => PublicKeyCredentialCreationOptions;
}

function decode(value: string): ArrayBuffer {
    const padded = value
        .replace(/-/g, '+')
        .replace(/_/g, '/')
        .padEnd(Math.ceil(value.length / 4) * 4, '=');
    const raw = atob(padded);
    const bytes = new Uint8Array(raw.length);
    for (let index = 0; index < raw.length; index += 1) {
        bytes[index] = raw.charCodeAt(index);
    }

    return bytes.buffer;
}

function encode(buffer: ArrayBuffer): string {
    let raw = '';
    for (const byte of new Uint8Array(buffer)) {
        raw += String.fromCharCode(byte);
    }

    return btoa(raw).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function creationOptions(options: CreationOptionsJSON): PublicKeyCredentialCreationOptions {
    const parse = (PublicKeyCredential as unknown as JSONCapable).parseCreationOptionsFromJSON;
    if (typeof parse === 'function') {
        return parse.call(PublicKeyCredential, options);
    }

    return {
        ...options,
        challenge: decode(options.challenge),
        user: { ...options.user, id: decode(options.user.id) },
        excludeCredentials: (options.excludeCredentials ?? []).map((credential) => ({
            ...credential,
            id: decode(credential.id),
        })) as PublicKeyCredentialDescriptor[],
    } as unknown as PublicKeyCredentialCreationOptions;
}

function serialize(credential: PublicKeyCredential): Record<string, unknown> {
    const response = credential.response as AuthenticatorAttestationResponse;

    return {
        id: credential.id,
        rawId: encode(credential.rawId),
        type: credential.type,
        authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
        clientExtensionResults: credential.getClientExtensionResults(),
        response: {
            clientDataJSON: encode(response.clientDataJSON),
            attestationObject: encode(response.attestationObject),
            transports: response.getTransports?.() ?? [],
        },
    };
}

/** A name for the passkey that says which device made it. */
export function passkeyDeviceName(): string {
    const agent = navigator.userAgent;
    const system = /Mac/.test(agent)
        ? 'Mac'
        : /Windows/.test(agent)
          ? 'Windows'
          : /Android/.test(agent)
            ? 'Android'
            : /iPhone|iPad/.test(agent)
              ? 'iOS'
              : 'Linux';
    const browser = /Firefox/.test(agent)
        ? 'Firefox'
        : /Edg/.test(agent)
          ? 'Edge'
          : /Chrome/.test(agent)
            ? 'Chrome'
            : /Safari/.test(agent)
              ? 'Safari'
              : 'Browser';

    return `${browser} on ${system}`;
}

/**
 * Registers a passkey through the ceremony routes of U0-03: the server hands out
 * the challenge, the browser asks the authenticator, the server checks the answer.
 * It throws an Error with a message to show, and returns false when the person
 * cancelled the prompt.
 */
export async function registerPasskey(name: string): Promise<boolean> {
    if (!('PublicKeyCredential' in window)) {
        throw new Error('This browser does not support passkeys.');
    }

    const issued = await getJSON<{ options: CreationOptionsJSON }>('/user/passkeys/options');
    if (!issued.ok || issued.data === null) {
        throw new Error('The instance could not start the passkey registration.');
    }

    let credential: Credential | null;
    try {
        credential = await navigator.credentials.create({ publicKey: creationOptions(issued.data.options) });
    } catch (error) {
        if (error instanceof DOMException && (error.name === 'NotAllowedError' || error.name === 'AbortError')) {
            return false;
        }
        throw error;
    }
    if (!(credential instanceof PublicKeyCredential)) {
        return false;
    }

    const stored = await postJSON<{ errors?: Record<string, string[]>; message?: string }>('/user/passkeys', {
        name,
        credential: serialize(credential),
    });
    if (!stored.ok) {
        throw new Error(
            stored.data?.errors?.credential?.[0] ?? stored.data?.message ?? 'The passkey could not be saved.',
        );
    }

    return true;
}
