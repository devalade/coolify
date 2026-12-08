package commands

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"app/models"
)

// RootChangeEmail changes the email address of the instance's root account.
type RootChangeEmail struct{}

func (*RootChangeEmail) Name() string        { return "root:change-email" }
func (*RootChangeEmail) Description() string { return "Change Root Email" }

func (*RootChangeEmail) Run(ctx context.Context, c *console.Console) error {
	user, err := j05RootUser(ctx, c)
	if err != nil {
		return err
	}
	if user == nil {
		return console.Exit(1)
	}

	c.Info("You are about to change the root user's email.")

	email, err := c.Ask(ctx, "Give me a new email for root user")
	if err != nil {
		return err
	}

	form := struct {
		Email string `json:"email"`
	}{Email: strings.ToLower(strings.TrimSpace(email))}

	failures, err := validation.Validate(ctx, &form,
		rule.Field(&form.Email,
			rule.Required,
			rule.Email,
			rule.Max(255),
			rule.Unique("users", "email").Ignore(user.ID),
		),
	)
	if err != nil {
		return fmt.Errorf("validate the root email: %w", err)
	}
	if messages := failures.Messages("email"); len(messages) > 0 {
		c.Error(messages[0])

		return console.Exit(1)
	}

	c.Info("Updating root email...")

	if _, err := db.Table("users").WhereEq("id", user.ID).Update(ctx, db.Values{"email": form.Email}); err != nil {
		return fmt.Errorf("update the root email: %w", err)
	}

	c.Info("Root user's email updated successfully.")

	return nil
}

// RootResetPassword sets a new password for the instance's root account.
type RootResetPassword struct{}

func (*RootResetPassword) Name() string        { return "root:reset-password" }
func (*RootResetPassword) Description() string { return "Reset Root Password" }

func (*RootResetPassword) Run(ctx context.Context, c *console.Console) error {
	user, err := j05RootUser(ctx, c)
	if err != nil {
		return err
	}
	if user == nil {
		return console.Exit(1)
	}

	c.Info("You are about to reset the root password.")

	password, err := c.Secret(ctx, "Give me a new password for root user: ")
	if err != nil {
		return err
	}
	again, err := c.Secret(ctx, "Again")
	if err != nil {
		return err
	}
	if password != again {
		c.Error("Passwords do not match.")

		return console.Exit(1)
	}

	c.Info("Updating root password...")

	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return fmt.Errorf("hash the root password: %w", err)
	}

	if _, err := db.Table("users").WhereEq("id", user.ID).Update(ctx, db.Values{"password": hashed}); err != nil {
		return fmt.Errorf("update the root password: %w", err)
	}

	// The PHP user model signs the account out of every device when its
	// password changes.
	if _, err := db.Table("sessions").WhereEq("user_id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("delete the root sessions: %w", err)
	}

	c.Info("Root password updated successfully.")

	return nil
}

// j05RootUser returns the root account, or nil after reporting that it does
// not exist.
func j05RootUser(ctx context.Context, c *console.Console) (*models.User, error) {
	user, err := model.Find[models.User](ctx, int64(0))
	if err != nil {
		if db.IsNotFound(err) {
			c.Error("Root user not found. Create the root account in the browser first.")

			return nil, nil
		}

		return nil, fmt.Errorf("load the root user: %w", err)
	}

	return &user, nil
}
