import OauthSourcePage, { type OauthProps } from '@/components/sources/OauthSourcePage';

export default function Gitea(props: OauthProps) {
    return (
        <OauthSourcePage
            {...props}
            provider={{
                kind: 'gitea',
                label: 'Gitea / Forgejo',
                appName: 'coolify',
                redirectHelp: 'The Gitea or Forgejo server, its OAuth application and where it sends the browser back.',
                scopes: 'read:user, read:repository, read:organization',
                secretLabel: 'webhook secret',
            }}
        />
    );
}
