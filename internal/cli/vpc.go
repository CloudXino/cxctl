package cli

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) vpcCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "vpc",
		Aliases: []string{"vpcs"},
		Short:   "Manage VPCs (private networks for CC2 servers)",
		Long: `A VPC is a private network that joins CC2 servers in one region. Each member server gets a
second network card with a private address from the VPC's range. VPCs are free.

Put a server in a VPC with "cxctl server create --vpc" or "cxctl server vpc".
VPCs are named by ID or by name.`,
	}
	cmd.AddCommand(a.vpcListCmd(), a.vpcGetCmd(), a.vpcCreateCmd(), a.vpcUpdateCmd(), a.vpcDeleteCmd())
	return cmd
}

func (a *app) findVPC(ctx context.Context, ref string) (cloudxino.VPC, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.VPC{}, err
	}
	all, err := c.VPCs.List(ctx, nil)
	if err != nil {
		return cloudxino.VPC{}, err
	}
	return pick("VPC", ref, all, func(v cloudxino.VPC) string { return v.Id }, func(v cloudxino.VPC) string { return v.Name })
}

func (a *app) printVPC(v *cloudxino.VPC) error {
	fields := [][2]string{
		{"ID", v.Id}, {"Name", v.Name}, {"Description", orDash(s(v.Description))}, {"Region", v.Region},
		{"IP range", v.IpRange}, {"Status", v.Status}, {"Project", s(v.ProjectId)},
		{"Firewall allows VPC", strconv.FormatBool(v.FirewallAllow)}, {"Members", strconv.Itoa(v.MemberCount)},
		{"Created", s(v.CreatedAt)},
	}
	for _, m := range v.Members {
		fields = append(fields, [2]string{"  " + m.Name, orDash(s(m.PrivateIp)) + " (" + m.Status + ")"})
	}
	return a.printObject(v.Id, fields, v)
}

func (a *app) vpcListCmd() *cobra.Command {
	var region string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List VPCs",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			list, err := c.VPCs.List(cmd.Context(), &cloudxino.ListVPCsOptions{Region: region})
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "REGION", "IP RANGE", "MEMBERS", "STATUS"}, data: list}
			for _, v := range list {
				t.rows = append(t.rows, []string{v.Id, v.Name, v.Region, v.IpRange, strconv.Itoa(v.MemberCount), v.Status})
				t.ids = append(t.ids, v.Id)
			}
			return a.print(t)
		},
	}
	cmd.Flags().StringVar(&region, "region", "", "only this region")
	return cmd
}

func (a *app) vpcGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get VPC",
		Short: "Show a VPC and its member servers' private addresses",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := a.findVPC(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			full, err := c.VPCs.Get(cmd.Context(), v.Id)
			if err != nil {
				return err
			}
			return a.printVPC(full)
		},
	}
}

func (a *app) vpcCreateCmd() *cobra.Command {
	var req cloudxino.CreateVPCRequest
	var region, ipRange, description, project, idempotencyKey string
	cmd := &cobra.Command{
		Use:   "create --name NAME",
		Short: "Create a VPC (free)",
		Example: `  cxctl vpc create --name private --region dhaka-1
  cxctl vpc create --name db-net --ip-range 10.20.0.0/24`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if req.Name == "" {
				return usagef("--name is required")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			setStr(&req.Region, region)
			setStr(&req.IpRange, ipRange)
			setStr(&req.Description, description)
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			v, err := c.VPCs.Create(ctx, req, idempotencyKey)
			if err != nil {
				return err
			}
			return a.printVPC(v)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "name (required)")
	f.StringVar(&region, "region", "", "region ID (default: the default region)")
	f.StringVar(&ipRange, "ip-range", "", "private range in CIDR notation (default: a free /20)")
	f.StringVar(&description, "description", "", "description")
	f.StringVar(&project, "project", "", "project ID or name (default: the team's default project)")
	f.StringVar(&idempotencyKey, "idempotency-key", "", "reuse a key to make re-running this command safe: a second run returns the first VPC")
	return cmd
}

func (a *app) vpcUpdateCmd() *cobra.Command {
	var name, description string
	var firewallAllow bool
	cmd := &cobra.Command{
		Use:   "update VPC",
		Short: "Rename a VPC, change its description, or whether member firewalls let VPC traffic in",
		Example: `  cxctl vpc update private --name backend
  cxctl vpc update private --firewall-allow=false`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var req cloudxino.UpdateVPCRequest
			if f.Changed("name") {
				req.Name = &name
			}
			if f.Changed("description") {
				req.Description = &description
			}
			if f.Changed("firewall-allow") {
				req.FirewallAllow = &firewallAllow
			}
			if req.Name == nil && req.Description == nil && req.FirewallAllow == nil {
				return usagef("nothing to change: give --name, --description or --firewall-allow")
			}
			v, err := a.findVPC(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out, err := c.VPCs.Update(cmd.Context(), v.Id, req)
			if err != nil {
				return err
			}
			return a.printVPC(out)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&description, "description", "", "new description (\"\" clears it)")
	cmd.Flags().BoolVar(&firewallAllow, "firewall-allow", true, "member servers' Cloud Firewalls let all traffic from the VPC in")
	return cmd
}

func (a *app) vpcDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete VPC",
		Aliases: []string{"rm"},
		Short:   "Delete an empty VPC",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := a.findVPC(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if v.MemberCount > 0 {
				return fmt.Errorf("VPC %s still has %d server(s); move them out first (cxctl server vpc SERVER --leave)", v.Name, v.MemberCount)
			}
			if err := a.confirm(yes, "Deleting VPC "+v.Name); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.VPCs.Delete(cmd.Context(), v.Id); err != nil {
				return err
			}
			a.done("Deleted VPC %s (%s).", v.Name, v.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) serverVPCCmd() *cobra.Command {
	var leave, reboot, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "vpc SERVER [VPC | --leave]",
		Short: "Put a server in a VPC, move it to another, or take it out",
		Long: `Put a server in a VPC (or move it from one to another) in the same region, or take it out
with --leave. The server takes its new private address on its next boot, or right away with
--reboot.`,
		Example: `  cxctl server vpc web-1 private --reboot --wait
  cxctl server vpc web-1 --leave`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if leave == (len(args) == 2) {
				return usagef("give a VPC or --leave")
			}
			ctx := cmd.Context()
			srv, err := a.findServer(ctx, args[0])
			if err != nil {
				return err
			}
			vpcID := ""
			if !leave {
				v, err := a.findVPC(ctx, args[1])
				if err != nil {
					return err
				}
				vpcID = v.Id
			}
			c, _ := a.api()
			ch, err := c.Servers.SetVPC(ctx, srv.Id, vpcID, reboot)
			if err != nil {
				return err
			}
			if !wait {
				a.done("%s: VPC change started.", s(srv.Name))
				if a.output != "table" {
					return a.printObject(srv.Id, nil, ch)
				}
				return nil
			}
			out, err := c.Servers.WaitVPC(ctx, srv.Id, a.waitOpts(timeout))
			if err != nil {
				return err
			}
			return a.printServer(out)
		},
	}
	cmd.Flags().BoolVar(&leave, "leave", false, "take the server out of its VPC")
	cmd.Flags().BoolVar(&reboot, "reboot", false, "reboot a running server so it takes the new address now")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the change is done")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long --wait waits")
	return cmd
}
