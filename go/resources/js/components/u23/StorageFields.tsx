import { CheckField, SelectField, TextField } from '@/components/settings/fields';

export interface StorageFormData {
    type: string;
    name: string;
    description: string;
    scheme: string;
    host: string;
    port: string;
    path: string;
    endpointChanged: boolean;
    bucket: string;
    region: string;
    key: string;
    secret: string;
    usePathStyleEndpoint: boolean;
    skipTlsVerification: boolean;
    sftpAuth: string;
    privateKeyUuid: string;
}

export interface StoragePrivateKey {
    uuid: string;
    name: string;
    publicKey: string;
}

type Errors = Partial<Record<string, string>>;

const VIRTUAL_HOSTED_SUFFIXES = ['aliyuncs.com', 'myqcloud.com', 'volces.com', 'bytepluses.com'];

/** The URL style for an endpoint: virtual-hosted only for providers that reject path-style URLs. */
export function detectPathStyle(host: string): boolean {
    const lower = host.trim().toLowerCase();
    return !VIRTUAL_HOSTED_SUFFIXES.some((suffix) => lower === suffix || lower.endsWith(`.${suffix}`));
}

interface Props {
    data: StorageFormData;
    errors: Errors;
    setData: <K extends keyof StorageFormData>(key: K, value: StorageFormData[K]) => void;
    privateKeys: StoragePrivateKey[];
    /** The saved secret is never sent to the browser; an edit only learns that one exists. */
    hasSavedSecret?: boolean;
    disabled?: boolean;
    idPrefix: string;
    /** The user chose the URL style by hand, so a new host does not change it. */
    onPathStyleTouched?: () => void;
    pathStyleTouched?: boolean;
}

/** The fields of a backup storage for its type: S3, SFTP, FTPS, or WebDAV. */
export default function StorageFields({
    data,
    errors,
    setData,
    privateKeys,
    hasSavedSecret = false,
    disabled = false,
    idPrefix,
    onPathStyleTouched,
    pathStyleTouched = false,
}: Props) {
    const isS3 = data.type === 's3';
    const isSftp = data.type === 'sftp';
    const isServer = isSftp || data.type === 'ftps';
    const usesKey = isSftp && data.sftpAuth === 'key';
    const selectedKey = privateKeys.find((key) => key.uuid === data.privateKeyUuid);
    const savedSecretHint = hasSavedSecret ? 'Saved. Leave empty to keep it.' : undefined;

    const setEndpoint = (field: 'scheme' | 'host' | 'port' | 'path', value: string) => {
        setData(field, value);
        setData('endpointChanged', true);
        if (field === 'host' && isS3 && !pathStyleTouched) {
            setData('usePathStyleEndpoint', detectPathStyle(value));
        }
    };

    return (
        <div className="grid gap-4 sm:grid-cols-2">
            <TextField
                id={`${idPrefix}-name`}
                label="Name"
                value={data.name}
                error={errors.name}
                disabled={disabled}
                onChange={(value) => setData('name', value)}
            />
            <TextField
                id={`${idPrefix}-description`}
                label="Description"
                value={data.description}
                error={errors.description}
                disabled={disabled}
                onChange={(value) => setData('description', value)}
            />

            {isServer ? (
                <>
                    <TextField
                        id={`${idPrefix}-host`}
                        label="Host"
                        value={data.host}
                        error={errors.endpoint}
                        disabled={disabled}
                        placeholder="backup.example.com or 192.168.1.50"
                        onChange={(value) => setEndpoint('host', value)}
                    />
                    <TextField
                        id={`${idPrefix}-port`}
                        label="Port"
                        value={data.port}
                        disabled={disabled}
                        placeholder={isSftp ? '22' : '21'}
                        onChange={(value) => setEndpoint('port', value)}
                    />
                    <TextField
                        id={`${idPrefix}-path`}
                        label="Directory"
                        className="sm:col-span-2"
                        value={data.path}
                        disabled={disabled}
                        placeholder="backups/coolify"
                        helper="Absolute path from the root of the server, also without a leading slash. For example, home/backups on a Hetzner Storage Box, where only home is writable. Leave it empty to use the login directory."
                        onChange={(value) => setEndpoint('path', value)}
                    />
                </>
            ) : (
                <>
                    <SelectField
                        id={`${idPrefix}-scheme`}
                        label="Scheme"
                        value={data.scheme}
                        disabled={disabled}
                        options={[
                            { value: 'https', label: 'https://' },
                            { value: 'http', label: 'http://' },
                        ]}
                        onChange={(value) => setEndpoint('scheme', value)}
                    />
                    <TextField
                        id={`${idPrefix}-host`}
                        label="Host"
                        value={data.host}
                        error={errors.endpoint}
                        disabled={disabled}
                        placeholder={isS3 ? 'minio.internal or 192.168.1.50' : 'cloud.example.com'}
                        onChange={(value) => setEndpoint('host', value)}
                    />
                    <TextField
                        id={`${idPrefix}-port`}
                        label="Port"
                        value={data.port}
                        disabled={disabled}
                        placeholder="443"
                        onChange={(value) => setEndpoint('port', value)}
                    />
                    <TextField
                        id={`${idPrefix}-path`}
                        label="Path"
                        value={data.path}
                        disabled={disabled}
                        placeholder={isS3 ? '' : '/remote.php/dav/files/USER/backups'}
                        helper={
                            isS3
                                ? undefined
                                : 'The path of the backup directory on the WebDAV server, for example /remote.php/dav/files/USER/backups for Nextcloud.'
                        }
                        onChange={(value) => setEndpoint('path', value)}
                    />
                </>
            )}

            {isS3 ? (
                <>
                    <TextField
                        id={`${idPrefix}-bucket`}
                        label="Bucket"
                        value={data.bucket}
                        error={errors.bucket}
                        disabled={disabled}
                        onChange={(value) => setData('bucket', value)}
                    />
                    <TextField
                        id={`${idPrefix}-region`}
                        label="Region"
                        value={data.region}
                        error={errors.region}
                        disabled={disabled}
                        helper="Region only required for AWS. Leave it as-is for other providers."
                        onChange={(value) => setData('region', value)}
                    />
                    <TextField
                        id={`${idPrefix}-key`}
                        label="Access Key"
                        type="password"
                        autoComplete="off"
                        value={data.key}
                        error={errors.key}
                        disabled={disabled}
                        onChange={(value) => setData('key', value)}
                    />
                    <TextField
                        id={`${idPrefix}-secret`}
                        label="Secret Key"
                        type="password"
                        autoComplete="new-password"
                        value={data.secret}
                        error={errors.secret}
                        disabled={disabled}
                        placeholder={savedSecretHint}
                        onChange={(value) => setData('secret', value)}
                    />
                    <div className="grid content-start gap-3 sm:col-span-2">
                        <CheckField
                            id={`${idPrefix}-path-style`}
                            label="Use path-style URLs"
                            helper="Turn this off for providers that only accept virtual-hosted-style URLs (bucket.endpoint). Coolify turns it off for Alibaba Cloud OSS, Tencent Cloud COS, and Volcengine TOS."
                            checked={data.usePathStyleEndpoint}
                            onChange={(value) => {
                                onPathStyleTouched?.();
                                setData('usePathStyleEndpoint', value);
                            }}
                        />
                        <CheckField
                            id={`${idPrefix}-skip-tls`}
                            label="Skip TLS certificate verification"
                            helper="Turn this on only for an endpoint with a self-signed or private CA certificate. Coolify and the backup helper then accept any certificate, so an attacker on the network path can read or change your backups."
                            checked={data.skipTlsVerification}
                            onChange={(value) => setData('skipTlsVerification', value)}
                        />
                    </div>
                </>
            ) : (
                <>
                    <TextField
                        id={`${idPrefix}-key`}
                        label="Username"
                        autoComplete="off"
                        value={data.key}
                        error={errors.key}
                        disabled={disabled}
                        onChange={(value) => setData('key', value)}
                    />
                    {isSftp ? (
                        <SelectField
                            id={`${idPrefix}-auth`}
                            label="Authentication"
                            value={data.sftpAuth}
                            error={errors.sftpAuth}
                            disabled={disabled}
                            options={[
                                { value: 'key', label: 'Private key' },
                                { value: 'password', label: 'Password' },
                            ]}
                            onChange={(value) => setData('sftpAuth', value)}
                        />
                    ) : null}
                    {usesKey ? (
                        <>
                            <SelectField
                                id={`${idPrefix}-private-key`}
                                label="Private key"
                                value={data.privateKeyUuid}
                                error={errors.privateKeyUuid}
                                disabled={disabled}
                                helper={
                                    privateKeys.length === 0
                                        ? 'No private keys yet. Add one under Keys & Tokens.'
                                        : undefined
                                }
                                options={[
                                    { value: '', label: 'Select a private key' },
                                    ...privateKeys.map((key) => ({ value: key.uuid, label: key.name })),
                                ]}
                                onChange={(value) => setData('privateKeyUuid', value)}
                            />
                            {selectedKey ? (
                                <div className="grid gap-1.5 sm:col-span-2">
                                    <label className="text-sm font-medium" htmlFor={`${idPrefix}-public-key`}>
                                        Public key
                                    </label>
                                    <input
                                        id={`${idPrefix}-public-key`}
                                        readOnly
                                        value={selectedKey.publicKey}
                                        className="border-input h-9 rounded-md border bg-transparent px-3 font-mono text-xs"
                                    />
                                    <p className="text-muted-foreground text-[11px]">
                                        Add this line to ~/.ssh/authorized_keys of the user on the SFTP server.
                                    </p>
                                </div>
                            ) : null}
                        </>
                    ) : (
                        <TextField
                            id={`${idPrefix}-secret`}
                            label="Password"
                            type="password"
                            autoComplete="new-password"
                            value={data.secret}
                            error={errors.secret}
                            disabled={disabled}
                            placeholder={savedSecretHint}
                            onChange={(value) => setData('secret', value)}
                        />
                    )}
                    <p className="text-muted-foreground text-[11px] sm:col-span-2">
                        Backups keep their full path on the server (for example data/coolify/backups/...) below this
                        directory. Coolify connects from its own container to check, restore, download, and delete
                        backups, and from each server to upload them.
                    </p>
                </>
            )}
        </div>
    );
}
