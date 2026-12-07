package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/internal/stripe"
)

// Services holds the application's shared dependencies.
type Services struct {
	Billing *stripe.Billing
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{
		Billing: stripe.NewBilling(stripe.Settings{
			Provider:       env.String("SUBSCRIPTION_PROVIDER", ""),
			APIKey:         env.String("STRIPE_API_KEY", ""),
			WebhookSecret:  env.String("STRIPE_WEBHOOK_SECRET", ""),
			ExcludedPlans:  env.String("STRIPE_EXCLUDED_PLANS", ""),
			PriceIDMonthly: env.String("STRIPE_PRICE_ID_DYNAMIC_MONTHLY", ""),
			PriceIDYearly:  env.String("STRIPE_PRICE_ID_DYNAMIC_YEARLY", ""),
			SelfHosted:     env.Bool("SELF_HOSTED", true),
		}),
	}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
