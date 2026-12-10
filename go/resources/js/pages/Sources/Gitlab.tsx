import OauthSourcePage, { type OauthProps } from '@/components/sources/OauthSourcePage';

export default function Gitlab(props: OauthProps) {
    return (
        <OauthSourcePage
            {...props}
            provider={{
                kind: 'gitlab',
                label: 'GitLab',
                appName: 'coolify',
                redirectHelp: 'The GitLab server, its OAuth application and where it sends the browser back.',
                scopes: 'api, read_user, read_repository',
                secretLabel: 'webhook secret token',
            }}
        />
    );
}
