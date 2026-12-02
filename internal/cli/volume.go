package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) volumeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "volume",
		Aliases: []string{"volumes", "vol"},
		Short:   "Manage block storage volumes",
		Long: `Volumes are disks you attach to CC2 servers in the same region, billed per GB while they
exist. The data stays when a volume is detached or its server is deleted.
Volumes are named by ID or by name.`,
	}
	cmd.AddCommand(a.volumeListCmd(), a.volumeGetCmd(), a.volumeCreateCmd(), a.volumeAttachCmd(), a.volumeDetachCmd(), a.volumeDeleteCmd())
	return cmd
}

func (a *app) findVolume(ctx context.Context, ref string) (cloudxino.Volume, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.Volume{}, err
	}
	all, err := c.Volumes.List(ctx, nil)
	if err != nil {
		return cloudxino.Volume{}, err
	}
	return pick("volume", ref, all, func(v cloudxino.Volume) string { return v.Id }, func(v cloudxino.Volume) string { return v.Name })
}

func gb(b int64) string { return fmt.Sprintf("%d GB", b/cloudxino.GiB) }

func (a *app) printVolume(v *cloudxino.Volume) error {
	return a.printObject(v.Id, [][2]string{
		{"ID", v.Id}, {"Name", v.Name}, {"Size", gb(v.Size)}, {"Status", v.Status}, {"Region", orDash(s(v.Region))},
		{"Attached to", orDash(s(v.AttachedTo))}, {"Server", orDash(s(v.Mc2InstanceId))}, {"Device", orDash(s(v.Device))},
		{"Created", s(v.CreatedAt)},
	}, v)
}

func (a *app) volumeListCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List volumes",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			opts := &cloudxino.ListVolumesOptions{}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				opts.ProjectID = p.Id
			}
			list, err := c.Volumes.List(ctx, opts)
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "SIZE", "STATUS", "REGION", "ATTACHED TO"}, data: list}
			for _, v := range list {
				t.rows = append(t.rows, []string{v.Id, v.Name, gb(v.Size), v.Status, orDash(s(v.Region)), orDash(s(v.AttachedTo))})
				t.ids = append(t.ids, v.Id)
			}
			return a.print(t)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this project (ID or name)")
	return cmd
}

func (a *app) volumeGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get VOLUME",
		Short: "Show a volume",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := a.findVolume(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printVolume(&v)
		},
	}
}

func (a *app) volumeCreateCmd() *cobra.Command {
	var name, region, project, server, idempotencyKey string
	var sizeGB int
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "create --name NAME --size GB",
		Short: "Create a volume (billed per GB), optionally attached to a server",
		Example: `  cxctl volume create --name data --size 50 --server db-1 --wait
  cxctl volume create --name spare --size 20 --region dhaka-1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if name == "" || sizeGB <= 0 {
				return usagef("--name and --size are required")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			req := cloudxino.CreatePVCRequest{Name: name, Size: sizeGB * cloudxino.GiB}
			setStr(&req.Region, region)
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			if server != "" {
				srv, err := a.findServer(ctx, server)
				if err != nil {
					return err
				}
				req.Mc2InstanceId = &srv.Id
			}
			v, err := c.Volumes.Create(ctx, req, idempotencyKey)
			if err != nil {
				return err
			}
			if wait {
				if v, err = c.Volumes.WaitReady(ctx, v.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			return a.printVolume(v)
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "name (required)")
	f.IntVar(&sizeGB, "size", 0, "size in GB (required)")
	f.StringVar(&region, "region", "", "region ID (default: the server's with --server, else the default region)")
	f.StringVar(&project, "project", "", "project ID or name (default: the team's default project)")
	f.StringVar(&server, "server", "", "server (ID or name) to attach it to")
	f.StringVar(&idempotencyKey, "idempotency-key", "", "reuse a key to make re-running this command safe")
	f.BoolVar(&wait, "wait", false, "wait until the volume is ready")
	f.DurationVar(&timeout, "timeout", 10*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) volumeAttachCmd() *cobra.Command {
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "attach VOLUME SERVER",
		Short:   "Attach a volume to a server in its region",
		Example: `  cxctl volume attach data db-1 --wait`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := a.findVolume(ctx, args[0])
			if err != nil {
				return err
			}
			srv, err := a.findServer(ctx, args[1])
			if err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Volumes.Attach(ctx, v.Id, srv.Id); err != nil {
				return err
			}
			return a.volumeDone(ctx, c, v, wait, timeout, "attaching to "+s(srv.Name))
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the volume is attached")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) volumeDetachCmd() *cobra.Command {
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "detach VOLUME",
		Short: "Take a volume off its server (the data stays)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := a.findVolume(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Volumes.Detach(ctx, v.Id); err != nil {
				return err
			}
			return a.volumeDone(ctx, c, v, wait, timeout, "detaching")
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the volume is detached")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) volumeDone(ctx context.Context, c *cloudxino.Client, v cloudxino.Volume, wait bool, timeout time.Duration, what string) error {
	if !wait {
		a.done("Volume %s: %s.", v.Name, what)
		return nil
	}
	out, err := c.Volumes.WaitReady(ctx, v.Id, a.waitOpts(timeout))
	if err != nil {
		return err
	}
	return a.printVolume(out)
}

func (a *app) volumeDeleteCmd() *cobra.Command {
	var yes, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "delete VOLUME",
		Aliases: []string{"rm"},
		Short:   "Delete a volume and its data",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := a.findVolume(ctx, args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, fmt.Sprintf("Deleting volume %s (%s) and all its data", v.Name, gb(v.Size))); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Volumes.Delete(ctx, v.Id); err != nil {
				return err
			}
			if wait {
				if err := c.Volumes.WaitDeleted(ctx, v.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			a.done("Deleted volume %s (%s).", v.Name, v.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the volume is gone")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long --wait waits")
	return cmd
}
