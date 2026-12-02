package cli

import (
	"context"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) accountCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "account",
		Aliases: []string{"whoami"},
		Short:   "Show the team and role the API key acts for",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			me, err := c.Account.Me(cmd.Context())
			if err != nil {
				return err
			}
			fields := [][2]string{{"Email", me.Email}, {"Name", orDash(me.Name)}}
			id := me.ID
			if me.Organization != nil {
				fields = append(fields, [2]string{"Team", me.Organization.Name}, [2]string{"Team role", me.Organization.Role})
				id = me.Organization.ID
			}
			if me.APIKey != nil {
				fields = append(fields, [2]string{"API key", me.APIKey.Name + " (" + me.APIKey.KeyPrefix + "…)"},
					[2]string{"Key role", orDash(me.APIKey.RoleLabel)})
				if me.APIKey.ExpiresAt != nil {
					fields = append(fields, [2]string{"Key expires", *me.APIKey.ExpiresAt})
				}
			}
			return a.printObject(id, fields, me)
		},
	}
}

func (a *app) projectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Aliases: []string{"projects"}, Short: "Manage the team's projects"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List projects",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			ps, err := c.Projects.List(cmd.Context())
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "DEFAULT", "DESCRIPTION"}, data: ps}
			for _, p := range ps {
				def := ""
				if p.IsDefault != nil && *p.IsDefault {
					def = "yes"
				}
				t.rows = append(t.rows, []string{p.Id, s(p.Name), def, s(p.Description)})
				t.ids = append(t.ids, p.Id)
			}
			return a.print(t)
		},
	}, &cobra.Command{
		Use:   "get PROJECT",
		Short: "Show a project (by ID or name)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.findProject(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printProject(&p)
		},
	}, a.projectCreateCmd(), a.projectUpdateCmd(), a.projectDeleteCmd(), a.projectSetDefaultCmd())
	return cmd
}

func (a *app) printProject(p *cloudxino.Project) error {
	def := "no"
	if p.IsDefault != nil && *p.IsDefault {
		def = "yes"
	}
	return a.printObject(p.Id, [][2]string{
		{"ID", p.Id}, {"Name", s(p.Name)}, {"Default", def}, {"Description", orDash(s(p.Description))}, {"Created", s(p.CreatedAt)},
	}, p)
}

func (a *app) projectCreateCmd() *cobra.Command {
	var name, description, idempotencyKey string
	cmd := &cobra.Command{
		Use:     "create --name NAME",
		Short:   "Create a project",
		Example: `  cxctl project create --name Staging --description "test servers"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if name == "" {
				return usagef("--name is required")
			}
			c, err := a.api()
			if err != nil {
				return err
			}
			req := cloudxino.CreateProjectRequest{Name: name}
			setStr(&req.Description, description)
			p, err := c.Projects.Create(cmd.Context(), req, idempotencyKey)
			if err != nil {
				return err
			}
			return a.printProject(p)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "project name")
	cmd.Flags().StringVar(&description, "description", "", "what the project is for")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "makes a re-run return the first project instead of making a second")
	return cmd
}

func (a *app) projectUpdateCmd() *cobra.Command {
	var name, description string
	cmd := &cobra.Command{
		Use:     "update PROJECT",
		Short:   "Rename a project or change its description (not the default project)",
		Example: `  cxctl project update Staging --name QA`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var req cloudxino.UpdateProjectRequest
			if cmd.Flags().Changed("name") {
				req.Name = &name
			}
			if cmd.Flags().Changed("description") {
				req.Description = &description
			}
			if req.Name == nil && req.Description == nil {
				return usagef("nothing to change: give --name or --description")
			}
			p, err := a.findProject(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out, err := c.Projects.Update(cmd.Context(), p.Id, req)
			if err != nil {
				return err
			}
			return a.printProject(out)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&description, "description", "", "new description")
	return cmd
}

func (a *app) projectDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete PROJECT",
		Aliases: []string{"rm"},
		Short:   "Delete a project (not the default project)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.findProject(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting project "+s(p.Name)); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Projects.Delete(cmd.Context(), p.Id); err != nil {
				return err
			}
			a.done("Deleted project %s (%s).", s(p.Name), p.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) projectSetDefaultCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-default PROJECT",
		Short: "Make a project the default: resources made without --project go there",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.findProject(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out, err := c.Projects.SetDefault(cmd.Context(), p.Id)
			if err != nil {
				return err
			}
			return a.printProject(out)
		},
	}
}

func (a *app) findProject(ctx context.Context, ref string) (cloudxino.Project, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.Project{}, err
	}
	ps, err := c.Projects.List(ctx)
	if err != nil {
		return cloudxino.Project{}, err
	}
	return pick("project", ref, ps, func(p cloudxino.Project) string { return p.Id }, func(p cloudxino.Project) string { return s(p.Name) })
}
