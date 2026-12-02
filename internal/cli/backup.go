package cli

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) backupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "backup",
		Aliases: []string{"backups"},
		Short:   "Manage server backups and snapshots",
		Long: `Backups of CC2 servers: snapshots taken with "cxctl server snapshot" and daily backups
turned on with "cxctl server backup-policy". Backups are named by ID or by name.`,
	}
	cmd.AddCommand(a.backupListCmd(), a.backupGetCmd(), a.backupRestoreCmd(), a.backupDeleteCmd())
	return cmd
}

func (a *app) findBackup(ctx context.Context, ref string) (cloudxino.Backup, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.Backup{}, err
	}
	all, err := c.Backups.List(ctx)
	if err != nil {
		return cloudxino.Backup{}, err
	}
	return pick("backup", ref, all, func(v cloudxino.Backup) string { return v.Id }, func(v cloudxino.Backup) string { return v.Name })
}

func size(b *int64) string {
	if b == nil || *b == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f GB", float64(*b)/(1<<30))
}

func (a *app) printBackup(b *cloudxino.Backup) error {
	return a.printObject(b.Id, [][2]string{
		{"ID", b.Id}, {"Name", b.Name}, {"Status", b.Status}, {"Kind", orDash(s(b.Kind))},
		{"Server", orDash(s(b.ResourceName)) + " (" + b.ResourceId + ")"}, {"Size", size(b.SizeBytes)},
		{"Restorable", strconv.FormatBool(b.Restorable)}, {"Error", orDash(s(b.ErrorMessage))},
		{"Created", s(b.CreatedAt)}, {"Expires", orDash(s(b.ExpiresAt))},
	}, b)
}

func (a *app) backupListCmd() *cobra.Command {
	var server string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List backups",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			serverID := ""
			if server != "" {
				v, err := a.findServer(ctx, server)
				if err != nil {
					return err
				}
				serverID = v.Id
			}
			all, err := c.Backups.List(ctx)
			if err != nil {
				return err
			}
			list := []cloudxino.Backup{}
			for _, b := range all {
				if serverID == "" || b.ResourceId == serverID {
					list = append(list, b)
				}
			}
			t := table{header: []string{"ID", "NAME", "SERVER", "KIND", "STATUS", "SIZE", "CREATED"}, data: list}
			for _, b := range list {
				t.rows = append(t.rows, []string{b.Id, b.Name, orDash(s(b.ResourceName)), orDash(s(b.Kind)), b.Status, size(b.SizeBytes), s(b.CreatedAt)})
				t.ids = append(t.ids, b.Id)
			}
			return a.print(t)
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "only this server's backups (ID or name)")
	return cmd
}

func (a *app) backupGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get BACKUP",
		Short: "Show a backup",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := a.findBackup(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printBackup(&b)
		},
	}
}

func (a *app) backupRestoreCmd() *cobra.Command {
	var yes, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "restore BACKUP",
		Short:   "Write a backup back over its server's disk (everything since is lost)",
		Example: `  cxctl backup restore before-upgrade --wait`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			b, err := a.findBackup(ctx, args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, fmt.Sprintf("Restoring %s over %s loses everything written since %s", b.Name, orDash(s(b.ResourceName)), s(b.CreatedAt))); err != nil {
				return err
			}
			c, _ := a.api()
			res, err := c.Backups.Restore(ctx, b.Id)
			if err != nil {
				return err
			}
			if !wait {
				a.done("%s: %s", orDash(s(b.ResourceName)), orDash(res.Message))
				return nil
			}
			out, err := c.Servers.WaitReady(ctx, b.ResourceId, a.waitOpts(timeout))
			if err != nil {
				return err
			}
			return a.printServer(out)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the server is running again")
	cmd.Flags().DurationVar(&timeout, "timeout", 60*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) backupDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete BACKUP",
		Aliases: []string{"rm"},
		Short:   "Delete a backup",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := a.findBackup(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting backup "+b.Name); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Backups.Delete(cmd.Context(), b.Id); err != nil {
				return err
			}
			a.done("Deleted backup %s (%s).", b.Name, b.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
