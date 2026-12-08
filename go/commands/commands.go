package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&Inspire{},
	&AdminDeleteUser{},
	&ReencryptWithAppKey{},
	&RekeyOauthIdentities{},
	&RootChangeEmail{},
	&RootResetPassword{},
	&UserAllowSsoLink{},
}
