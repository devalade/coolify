import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import DangerSection from '@/components/profile/DangerSection';
import PasskeysSection from '@/components/profile/PasskeysSection';
import PasswordSection from '@/components/profile/PasswordSection';
import ProfileDetails from '@/components/profile/ProfileDetails';
import ProfileTabs from '@/components/profile/ProfileTabs';
import TwoFactorSection from '@/components/profile/TwoFactorSection';
import type { ProfileProps } from '@/components/profile/types';

interface Props extends ProfileProps {
    shell: Shell;
}

/** The profile of the signed-in user, ported from App\Livewire\Profile\Index. */
export default function Show({ shell, profile, sso, email, twoFactor, passkeys, danger, confirm }: Props) {
    return (
        <AppShell shell={shell} title="Profile">
            <div className="flex flex-col gap-5">
                <ProfileTabs active="profile" />

                <ProfileDetails profile={profile} sso={sso} email={email} />
                <PasswordSection />
                <TwoFactorSection twoFactor={twoFactor} asksPassword={confirm.twoFactorPassword} />
                <PasskeysSection
                    passkeys={passkeys}
                    asksPasswordForAdd={confirm.twoFactorPassword}
                    asksPasswordForDelete={confirm.dangerPassword}
                />
                <DangerSection danger={danger} email={profile.email} asksPassword={confirm.dangerPassword} />
            </div>
        </AppShell>
    );
}
