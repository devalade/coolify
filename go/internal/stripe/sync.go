package stripe

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// validStripeStatuses are the statuses a paid local row may keep.
var validStripeStatuses = []string{StatusActive, StatusPastDue}

// SyncDiscrepancy is one local subscription that disagrees with Stripe.
type SyncDiscrepancy struct {
	SubscriptionID       int64  `json:"subscription_id"`
	TeamID               int64  `json:"team_id"`
	StripeSubscriptionID string `json:"stripe_subscription_id"`
	StripeStatus         string `json:"stripe_status"`
	Resolution           string `json:"resolution"`
}

// SyncResubscription is a stale row whose customer subscribed again with
// another Stripe customer.
type SyncResubscription struct {
	SubscriptionID          int64  `json:"subscription_id"`
	TeamID                  int64  `json:"team_id"`
	Email                   string `json:"email"`
	OldStripeSubscriptionID string `json:"old_stripe_subscription_id"`
	OldStripeCustomerID     string `json:"old_stripe_customer_id"`
	NewStripeSubscriptionID string `json:"new_stripe_subscription_id"`
	NewStripeCustomerID     string `json:"new_stripe_customer_id"`
	NewStatus               string `json:"new_status"`
	LinkedToTeam            bool   `json:"linked_to_team"`
}

// SyncError is one subscription that could not be read from Stripe.
type SyncError struct {
	SubscriptionID int64  `json:"subscription_id"`
	Error          string `json:"error"`
}

// SyncReport is the outcome of a reconciliation run.
type SyncReport struct {
	Error             string               `json:"error,omitempty"`
	TotalChecked      int                  `json:"total_checked"`
	Discrepancies     []SyncDiscrepancy    `json:"discrepancies"`
	Resubscribed      []SyncResubscription `json:"resubscribed"`
	Errors            []SyncError          `json:"errors"`
	Fixed             bool                 `json:"fixed"`
	FixedCount        int                  `json:"fixed_count"`
	ManualReviewCount int                  `json:"manual_review_count"`
}

// SyncSubscriptions compares every paid local row with Stripe and, with fix
// set, applies the resolution. A paid row without a subscription id is
// included, because no webhook can end it.
func (b *Billing) SyncSubscriptions(ctx context.Context, fix bool, onProgress func(phase string, done, total int)) (SyncReport, error) {
	report := SyncReport{Discrepancies: []SyncDiscrepancy{}, Resubscribed: []SyncResubscription{}, Errors: []SyncError{}, Fixed: fix}
	if !b.IsCloud() || !b.IsStripe() {
		report.Error = "Not running on Cloud or Stripe not configured"

		return report, nil
	}

	subscriptions, err := db.Table("subscriptions").WhereEq("stripe_invoice_paid", true).OrderBy("id").Get[models.Subscription](ctx)
	if err != nil {
		return report, fmt.Errorf("load the paid subscriptions: %w", err)
	}
	report.TotalChecked = len(subscriptions)

	validCustomerBySubscription, err := b.fetchValidStripeSubscriptions(ctx, onProgress)
	if err != nil {
		return report, err
	}
	validIDs := make(map[string]bool, len(validCustomerBySubscription))
	customerToSubscription := make(map[string]string, len(validCustomerBySubscription))
	for id, customer := range validCustomerBySubscription {
		validIDs[id] = true
		if customer != "" {
			if _, exists := customerToSubscription[customer]; !exists {
				customerToSubscription[customer] = id
			}
		}
	}

	var stale []models.Subscription
	for _, subscription := range subscriptions {
		if subscription.StripeSubscriptionID == nil || !validIDs[*subscription.StripeSubscriptionID] {
			stale = append(stale, subscription)
		}
	}
	if onProgress != nil {
		onProgress("checking", 0, len(stale))
	}

	for index, subscription := range stale {
		if onProgress != nil {
			onProgress("checking", index+1, len(stale))
		}

		var (
			stripeStatus string
			customerID   string
		)

		if subscription.StripeSubscriptionID == nil {
			customerID = deref(subscription.StripeCustomerID)
			stripeStatus = "missing"
			if liveID, ok := customerToSubscription[customerID]; ok && customerID != "" {
				exists, err := db.Table("subscriptions").WhereEq("stripe_subscription_id", liveID).Exists(ctx)
				if err != nil {
					return report, fmt.Errorf("check subscription %s: %w", liveID, err)
				}
				if !exists {
					report.Discrepancies = append(report.Discrepancies, SyncDiscrepancy{
						SubscriptionID:       subscription.ID,
						TeamID:               subscription.TeamID,
						StripeSubscriptionID: liveID,
						StripeStatus:         stripeStatus,
						Resolution:           "link_subscription",
					})
					if fix {
						if err := model.Update(ctx, &subscription, db.Values{"stripe_subscription_id": liveID}); err != nil {
							return report, fmt.Errorf("link subscription %s: %w", liveID, err)
						}
						report.FixedCount++
					}

					continue
				}
			}
		} else {
			var remote Subscription
			err := b.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote)
			if err != nil {
				report.Errors = append(report.Errors, SyncError{SubscriptionID: subscription.ID, Error: err.Error()})
				continue
			}
			stripeStatus = remote.Status
			customerID = remote.Customer

			if err := pause(ctx, 100*time.Millisecond); err != nil {
				return report, err
			}

			if contains(validStripeStatuses, stripeStatus) {
				continue
			}
		}

		var active *activation
		if customerID != "" {
			found, err := b.findActiveSubscriptionByEmail(ctx, customerID)
			if err != nil {
				return report, err
			}
			active = found
		}

		validReplacement, err := b.validReplacementFor(ctx, subscription, validIDs)
		if err != nil {
			return report, err
		}

		if active != nil {
			report.Resubscribed = append(report.Resubscribed, SyncResubscription{
				SubscriptionID:          subscription.ID,
				TeamID:                  subscription.TeamID,
				Email:                   active.Email,
				OldStripeSubscriptionID: deref(subscription.StripeSubscriptionID),
				OldStripeCustomerID:     customerID,
				NewStripeSubscriptionID: active.SubscriptionID,
				NewStripeCustomerID:     active.CustomerID,
				NewStatus:               active.Status,
				LinkedToTeam:            validReplacement != nil && validReplacement.StripeSubscriptionID != nil && *validReplacement.StripeSubscriptionID == active.SubscriptionID,
			})
		}

		var inactive *models.Subscription
		if validReplacement == nil && active == nil {
			found, err := db.Table("subscriptions").
				WhereEq("team_id", subscription.TeamID).
				WhereNe("id", subscription.ID).
				WhereEq("stripe_invoice_paid", false).
				OrderBy("id").
				First[models.Subscription](ctx)
			if err != nil {
				if !db.IsNotFound(err) {
					return report, fmt.Errorf("load an inactive subscription of team %d: %w", subscription.TeamID, err)
				}
			} else {
				inactive = &found
			}
		}

		resolution := "end_subscription"
		switch {
		case validReplacement != nil:
			resolution = "delete_stale"
		case active != nil:
			resolution = "manual_review"
		case inactive != nil:
			resolution = "delete_stale"
		}

		report.Discrepancies = append(report.Discrepancies, SyncDiscrepancy{
			SubscriptionID:       subscription.ID,
			TeamID:               subscription.TeamID,
			StripeSubscriptionID: deref(subscription.StripeSubscriptionID),
			StripeStatus:         stripeStatus,
			Resolution:           resolution,
		})

		if !fix {
			continue
		}

		var team *models.Team
		found, err := model.Find[models.Team](ctx, subscription.TeamID)
		if err != nil && !db.IsNotFound(err) {
			return report, fmt.Errorf("load team %d: %w", subscription.TeamID, err)
		}
		if err == nil {
			team = &found
		}

		switch resolution {
		case "manual_review":
			report.ManualReviewCount++
		case "delete_stale":
			if err := model.Delete(ctx, &subscription); err != nil && !db.IsNotFound(err) {
				return report, fmt.Errorf("delete stale subscription %d: %w", subscription.ID, err)
			}
			if validReplacement == nil && inactive != nil && team != nil {
				if err := EndTeamSubscription(ctx, inactive); err != nil {
					return report, err
				}
			}
			report.FixedCount++
		default:
			if team != nil {
				if err := EndTeamSubscription(ctx, &subscription); err != nil {
					return report, err
				}
			} else if err := updateSubscription(ctx, &subscription, db.Values{
				"stripe_invoice_paid": false,
				"stripe_past_due":     false,
			}); err != nil {
				return report, err
			}
			report.FixedCount++
		}
	}

	if fix && report.FixedCount > 0 {
		slog.InfoContext(ctx, "sync stripe subscriptions fixed discrepancies", "fixed_count", report.FixedCount, "discrepancies", report.Discrepancies)
	}

	return report, nil
}

type activation struct {
	Email          string
	CustomerID     string
	SubscriptionID string
	Status         string
}

func (b *Billing) findActiveSubscriptionByEmail(ctx context.Context, customerID string) (*activation, error) {
	var customer Customer
	if err := b.Client.Get(ctx, "/v1/customers/"+url.PathEscape(customerID), nil, &customer); err != nil {
		// A customer that Stripe cannot read falls through to a normal
		// discrepancy.
		return nil, nil
	}
	if customer.Email == "" {
		return nil, nil
	}
	if err := pause(ctx, 100*time.Millisecond); err != nil {
		return nil, err
	}

	var customers list[Customer]
	if err := b.Client.Get(ctx, "/v1/customers", url.Values{
		"email": {customer.Email},
		"limit": {"10"},
	}, &customers); err != nil {
		return nil, nil
	}
	if err := pause(ctx, 100*time.Millisecond); err != nil {
		return nil, err
	}

	for _, matching := range customers.Data {
		if matching.ID == customerID {
			continue
		}

		var subscriptions list[Subscription]
		if err := b.Client.Get(ctx, "/v1/subscriptions", url.Values{
			"customer": {matching.ID},
			"limit":    {"10"},
		}, &subscriptions); err != nil {
			return nil, nil
		}
		if err := pause(ctx, 100*time.Millisecond); err != nil {
			return nil, err
		}

		for _, subscription := range subscriptions.Data {
			if subscription.Status == StatusActive || subscription.Status == StatusPastDue {
				return &activation{
					Email:          customer.Email,
					CustomerID:     matching.ID,
					SubscriptionID: subscription.ID,
					Status:         subscription.Status,
				}, nil
			}
		}
	}

	return nil, nil
}

// fetchValidStripeSubscriptions lists every active and past_due subscription,
// keyed by subscription id with its customer id as the value.
func (b *Billing) fetchValidStripeSubscriptions(ctx context.Context, onProgress func(phase string, done, total int)) (map[string]string, error) {
	valid := map[string]string{}
	fetched := 0
	for _, status := range validStripeStatuses {
		page := 0
		after := ""
		for {
			params := url.Values{
				"status": {status},
				"limit":  {"100"},
			}
			if after != "" {
				params.Set("starting_after", after)
			}

			var response list[Subscription]
			if err := b.Client.Get(ctx, "/v1/subscriptions", params, &response); err != nil {
				return nil, fmt.Errorf("list the %s Stripe subscriptions: %w", status, err)
			}
			for _, subscription := range response.Data {
				valid[subscription.ID] = subscription.Customer
				fetched++
			}
			if onProgress != nil {
				onProgress("fetching", fetched, 0)
			}
			if !response.HasMore || len(response.Data) == 0 {
				break
			}
			after = response.Data[len(response.Data)-1].ID
			if page++; page > 1000 {
				return nil, fmt.Errorf("list the %s Stripe subscriptions: too many pages", status)
			}
		}
	}

	return valid, nil
}

func (b *Billing) validReplacementFor(ctx context.Context, subscription models.Subscription, validIDs map[string]bool) (*models.Subscription, error) {
	others, err := db.Table("subscriptions").
		WhereEq("team_id", subscription.TeamID).
		WhereNe("id", subscription.ID).
		WhereEq("stripe_invoice_paid", true).
		OrderBy("id").
		Get[models.Subscription](ctx)
	if err != nil {
		return nil, fmt.Errorf("load the replacement subscription of team %d: %w", subscription.TeamID, err)
	}

	for i := range others {
		other := others[i]
		if other.StripeSubscriptionID != nil && validIDs[*other.StripeSubscriptionID] {
			return &other, nil
		}
	}

	return nil, nil
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
