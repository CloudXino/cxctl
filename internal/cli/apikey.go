package cli

import (
	"context"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) apiKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "api-key",
		Aliases: []string{"api-keys", "apikey"},
		Short:   "Manage API keys",
		Long: `An API key signs in as you, in this team, limited by its role (never more than your own).
The secret is shown once, by create and regenerate. The owner and admins see and revoke every key
of the team; everyone else sees their own. Keys are named by ID or by name.`,
	}
	cmd.AddCommand(a.apiKeyListCmd(), a.apiKeyCreateCmd(), a.apiKeyRegenerateCmd(), a.apiKeyDeleteCmd())
	return cmd
}

func (a *app) findAPIKey(ctx context.Context, ref string) (cloudxino.APIKey, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.APIKey{}, err
	}
	keys, err := c.APIKeys.List(ctx)
	if err != nil {
		return cloudxino.APIKey{}, err
	}
	return pick("API key", ref, keys, func(k cloudxino.APIKey) string { return k.Id }, func(k cloudxino.APIKey) string { return k.Name })
}

func (a *app) apiKeyListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List API keys",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			keys, err := c.APIKeys.List(cmd.Context())
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "PREFIX", "ROLE", "CREATED BY", "EXPIRES", "LAST USED"}, data: keys}
			for _, k := range keys {
				exp := orDash(s(k.ExpiresAt))
				if k.Expired {
					exp = "expired"
				}
				t.rows = append(t.rows, []string{k.Id, k.Name, k.KeyPrefix + "…", k.Role, orDash(s(k.CreatedBy)), exp, orDash(s(k.LastUsedAt))})
				t.ids = append(t.ids, k.Id)
			}
			return a.print(t)
		},
	}
}

func (a *app) printNewKey(k *cloudxino.NewAPIKey) error {
	a.progress("Save this key now. You won't be able to see it again.")
	return a.printObject(k.Key, [][2]string{
		{"ID", k.Id}, {"Name", k.Name}, {"Role", k.Role}, {"Expires", orDash(s(k.ExpiresAt))}, {"Key", k.Key},
	}, k)
}

func (a *app) apiKeyCreateCmd() *cobra.Command {
	var req cloudxino.CreateAPIKeyRequest
	cmd := &cobra.Command{
		Use:   "create --name NAME",
		Short: "Make an API key and print its secret once",
		Example: `  cxctl api-key create --name ci --role developer --expires-in-days 90
  cxctl api-key create --name ci -o id   # prints only the secret, for scripts`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if req.Name == "" {
				return usagef("--name is required")
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			k, err := c.APIKeys.Create(cmd.Context(), req)
			if err != nil {
				return err
			}
			return a.printNewKey(k)
		},
	}
	cmd.Flags().StringVar(&req.Name, "name", "", "key name")
	cmd.Flags().StringVar(&req.Role, "role", "viewer", "admin, developer, billing or viewer (read-only)")
	cmd.Flags().IntVar(&req.ExpiresInDays, "expires-in-days", 0, "0 (never), 30, 90 or 365")
	return cmd
}

func (a *app) apiKeyRegenerateCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "regenerate KEY",
		Short: "Give one of your keys a new secret; the old one stops working at once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			k, err := a.findAPIKey(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Regenerating API key "+k.Name+" (the old secret stops working)"); err != nil {
				return err
			}
			c, _ := a.api()
			nk, err := c.APIKeys.Regenerate(cmd.Context(), k.Id)
			if err != nil {
				return err
			}
			return a.printNewKey(nk)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) apiKeyDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete KEY",
		Aliases: []string{"rm", "revoke"},
		Short:   "Revoke an API key at once",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			k, err := a.findAPIKey(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Revoking API key "+k.Name); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.APIKeys.Delete(cmd.Context(), k.Id); err != nil {
				return err
			}
			a.done("Revoked API key %s (%s).", k.Name, k.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
