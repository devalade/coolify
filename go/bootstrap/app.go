package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/inertia"
	laravelmiddleware "go.laravel.com/middleware"
	"go.laravel.com/session"
	"go.laravel.com/web"

	"app/commands"
	"app/config/routing"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/handlers/appshell"
	"app/internal/phpsession"
	"app/internal/queuefail"
	"app/jobs"
	"app/listeners"
	"app/middleware"
	"app/models"
	"app/notifications"
	"app/resources"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	var split routing.Config

	u007InstallGates()

	return laravel.Options{
		// Inertia pages keep form values in the browser, so nothing reads
		// old input. Flashing it would copy every failed form into the
		// sessions table in clear text, secrets included (SMTP passwords,
		// OAuth client secrets, private keys). Validation errors still flash.
		Errors: web.Errors{DontFlash: []string{"*"}},
		Routes: laravel.Routes{
			Web:      routes.Web,
			API:      routes.API,
			Bare:     routes.U27Bare,
			Channels: routes.Channels,
			Health:   "/up",
		},
		Configure: func(cfg *config.Config, env *config.Env) {
			split = routing.FromEnv(env)
			middleware.Configure(env)
			middleware.U007Configure(env)

			// J-09: the framework's failed-job store writes job_id and error,
			// which the PHP failed_jobs table does not have. The queuefail
			// driver records a permanent failure in the PHP columns instead, so
			// the framework store stays off and queue:retry does not try to
			// delete a row it cannot name.
			cfg.Queue.Failed.Discard = true

			// J-10: DATABASE_URL and REDIS_URL from the PHP variables.
			j10ApplyConnectionURLs(cfg, env)

			// J-10: a job, queued notification or queued mail that names no
			// queue goes to the connection's queue. The framework default
			// ("default", or REDIS_QUEUE) has no Go worker, so it is fixed to
			// the queue the default worker pool reads.
			redisQueue := cfg.Queue.Connections["redis"]
			redisQueue.Queue = commands.J10DefaultQueue
			cfg.Queue.Connections["redis"] = redisQueue
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			// U0-07: the PHP application trusts every proxy, so a request
			// arrives with the visitor's address and scheme.
			m.Proxies = []string{"*"}

			// U0-07: the web group protects forms except webhooks, and leaves
			// passwords and environment variable values untrimmed.
			m.Replace(laravelmiddleware.ValidateCSRFToken{Except: []string{"webhooks/*"}})
			m.Replace(laravelmiddleware.TrimStrings{Except: []string{
				"current_password",
				"password",
				"password_confirmation",
				"value",
				"data.*.value",
			}})

			// U0-07: Coolify keeps the down flag in its cache store, and a
			// plain HTTP visit gets its own session cookie names.
			middleware.U007ReplaceMaintenance(&m.Global)
			middleware.U007InsertPlainHTTPCookies(&m.Web)

			m.Web.Append(auth.Session[models.User]{})
			m.Web.Append(middleware.U001ForcePasswordReset{})
			m.Web.Append(middleware.U006KeepConcurrentTeamSwitch{})
			m.Web.Append(middleware.U006SwitchToResourceTeam{})
			m.Web.Append(middleware.U006DecideWhatToDoWithUser{})
			m.Web.Append(middleware.U25SubscriptionGate{})
			m.Web.Append(middleware.U002RequireTeamTwoFactor{})

			m.Web.Append(inertia.Middleware{
				Share:     share,
				ErrorPage: "Error",
			})

			// U0-07: Server-Timing measures everything below the proxy split.
			m.Global.Prepend(middleware.U007ServerTiming{})

			// Counts failed API requests before routing, so a request to an
			// endpoint that does not exist counts too.
			m.Global.Append(middleware.ThrottleFailedAPIRequests{})

			// Outermost, so a request that belongs to the PHP application
			// never enters the Go middleware stack.
			if proxy := split.Middleware(); proxy != nil {
				m.Global.Prepend(proxy)
			}
		},
		Views: resources.Views,

		// The PHP application keeps its sessions in the shared table, so the
		// Go process reads and writes that format too during the move.
		SessionStores: map[string]session.Store{
			"database": phpsession.New(),
		},

		// F-14: Coolify seeds its root user at id 0, so the password rehash of
		// auth.Validate must write that row by key instead of model.Update.
		Users: []laravel.UserProvider{laravel.Users[models.User](models.F14Users{})},
		// J-09: a permanently failed job goes to the PHP failed_jobs table
		// (uuid and exception), which the framework store does not match until
		// the schema moves to Go. Register wraps the Redis queue connections so
		// their failed jobs are recorded there.
		Register: queuefail.Register,

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		// U0-07: the Server-Timing middleware reads the database cost of its
		// own request from the queries this listener sees.
		QueryListener: middleware.U007QueryListener,

		Commands: commands.All,
		// J-10: the only tick is the worker heartbeat, which runs in queue
		// workers alone. A tick runs in every web replica and every worker, so
		// work that must run once belongs to the J-01 schedule, which the
		// scheduler leader runs. The hourly U-27 upload cleanup moved there:
		// uploads:clear and cleanup:database-import-uploads are J-01 tasks.
		Ticks:     commands.J10Ticks(),
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		// The PHP app registers no morph map, so a type column holds a
		// model's class name. M16Morphs lists every model such a column may
		// name, and each model reports the class name as its MorphName.
		Morphs: models.M16Morphs(),

		NotificationChannels: notifications.AllChannels(),

		Services: laravel.BuildServices(services.New),
	}
}

func share(r *web.Request) (inertia.Props, error) {
	props, err := appshell.U00Share(r)
	if err != nil {
		return nil, err
	}
	if props == nil {
		props = inertia.Props{}
	}
	props["name"] = config.From(r).App.Name
	props["status"] = r.Session().Get("status")
	props["error"] = r.Session().Get("error")

	return props, nil
}
