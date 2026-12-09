package commands

// J-08: shared pieces of the diagnostics, dev, and generate commands. The dev
// and generate commands only need the environment and the instance settings;
// the diagnostics also resolves the database of a backup schedule, as PHP's
// morphTo does.

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serverchecks"
	"app/models"
	"app/services"
)

// j08InstanceTimezone is config('app.timezone'). PHP hardcodes UTC, so it does
// not follow APP_TIMEZONE.
const j08InstanceTimezone = "UTC"

// j08IsCloud is isCloud(): the instance is hosted, not self-hosted.
func j08IsCloud(ctx context.Context) bool {
	return services.From(ctx).Billing.IsCloud()
}

// j08LoadServerSettings loads the settings row of a server that a backup or
// task schedule only reaches through its destination. PHP lazy-loads it.
func j08LoadServerSettings(ctx context.Context, server *models.Server) error {
	if server == nil || server.Settings != nil {
		return nil
	}
	if err := model.LoadMissing(ctx, server, "settings"); err != nil {
		return fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}

	return nil
}

// j08ServerTimezone is data_get($server->settings, 'server_timezone', config('app.timezone'))
// with validate_timezone()'s fallback: an unknown zone falls back to the
// instance timezone, then to UTC.
func j08ServerTimezone(server *models.Server) string {
	timezone := ""
	if server != nil && server.Settings != nil {
		timezone = server.Settings.ServerTimezone
	}

	return serverchecks.ServerTimezone(timezone, j08InstanceTimezone)
}

// j08DueNow is shouldRunCronNow() without a dedup key: the expression is due at
// this instant, and nothing is written.
func j08DueNow(frequency, timezone string, now time.Time) bool {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		location = time.UTC
	}
	cron, err := serverchecks.ParseCron(serverchecks.TranslateCron(frequency))
	if err != nil {
		return false
	}

	return cron.Due(now.In(location))
}

// j08Timestamp formats a time the way Carbon's __toString does, which is how
// the diagnostics print a stored timestamp.
func j08Timestamp(at *time.Time) string {
	if at == nil {
		return "never"
	}

	return at.Format("2006-01-02 15:04:05")
}

// j08MorphedDatabase resolves the database of a backup schedule, which PHP
// reaches through its morphTo relation. A missing row, or an unknown morph
// name, is nil, as blank(data_get($backup, 'database')) is true in PHP.
func j08MorphedDatabase(ctx context.Context, morphName string, id int64) (any, error) {
	switch morphName {
	case models.StandalonePostgresqlMorphName:
		value, err := model.Find[models.StandalonePostgresql](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneMysqlMorphName:
		value, err := model.Find[models.StandaloneMysql](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneMariadbMorphName:
		value, err := model.Find[models.StandaloneMariadb](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneMongodbMorphName:
		value, err := model.Find[models.StandaloneMongodb](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneRedisMorphName:
		value, err := model.Find[models.StandaloneRedis](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneKeydbMorphName:
		value, err := model.Find[models.StandaloneKeydb](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneDragonflyMorphName:
		value, err := model.Find[models.StandaloneDragonfly](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneClickhouseMorphName:
		value, err := model.Find[models.StandaloneClickhouse](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.StandaloneSqliteMorphName:
		value, err := model.Find[models.StandaloneSqlite](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	case models.ServiceDatabaseMorphName:
		value, err := model.Find[models.ServiceDatabase](ctx, id)
		if err != nil {
			return nil, j08MissingRow(err)
		}

		return &value, nil
	}

	return nil, nil
}

// j08MissingRow turns a not-found error into a nil target, so a schedule whose
// database is gone reads as blank rather than as a failure.
func j08MissingRow(err error) error {
	if db.IsNotFound(err) {
		return nil
	}

	return err
}

// j08SubscriptionPaid reports whether the team of a server pays its invoice.
// PHP reads the relation through whereRelation('team.subscription', ...), so a
// team without a subscription row is not paid.
func j08SubscriptionPaid(ctx context.Context, teamID int64) (bool, error) {
	subscription, err := model.Query[models.Subscription]().WhereEq("team_id", teamID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return false, nil
		}

		return false, err
	}

	return subscription.StripeInvoicePaid, nil
}
