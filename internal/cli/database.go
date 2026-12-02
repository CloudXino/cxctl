package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) databaseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "database",
		Aliases: []string{"databases", "db", "mrds"},
		Short:   "Manage managed databases (MySQL, PostgreSQL, Valkey)",
		Long: `Managed databases run on the team's private network and are reachable only from their
trusted sources: CC2 servers, Kubernetes clusters or hosting. Billed per hour until deleted.
Databases are named by ID or by name.`,
	}
	users := &cobra.Command{Use: "user", Aliases: []string{"users"}, Short: "Manage a database's users"}
	users.AddCommand(a.dbUserListCmd(), a.dbUserCreateCmd(), a.dbUserResetCmd(), a.dbUserDeleteCmd())
	schemas := &cobra.Command{Use: "schema", Aliases: []string{"schemas"}, Short: "Manage the databases (schemas) inside a managed database"}
	schemas.AddCommand(a.dbSchemaListCmd(), a.dbSchemaCreateCmd(), a.dbSchemaDeleteCmd())
	backups := &cobra.Command{Use: "backup", Aliases: []string{"backups"}, Short: "Manage a database's backups"}
	backups.AddCommand(a.dbBackupListCmd(), a.dbBackupCreateCmd(), a.dbBackupRestoreCmd(), a.dbBackupDeleteCmd())
	cmd.AddCommand(a.dbListCmd(), a.dbGetCmd(), a.dbCreateCmd(), a.dbUpdateCmd(), a.dbDeleteCmd(),
		a.dbCredentialsCmd(), a.dbResetPasswordCmd(), a.dbSizesCmd(), users, schemas, backups)
	return cmd
}

func (a *app) findDatabase(ctx context.Context, ref string) (cloudxino.Database, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.Database{}, err
	}
	all, err := c.Databases.List(ctx, nil)
	if err != nil {
		return cloudxino.Database{}, err
	}
	return pick("database", ref, all, func(v cloudxino.Database) string { return v.Id }, func(v cloudxino.Database) string { return v.Name })
}

func sources(list []cloudxino.TrustedSource) string {
	var out []string
	for _, t := range list {
		out = append(out, t.Type+":"+t.Id)
	}
	return orDash(strings.Join(out, ", "))
}

func (a *app) printDatabase(d *cloudxino.Database) error {
	port := ""
	if d.Port != nil {
		port = ":" + strconv.Itoa(*d.Port)
	}
	return a.printObject(d.Id, [][2]string{
		{"ID", d.Id}, {"Name", d.Name}, {"Status", d.Status}, {"Engine", d.Engine + " " + d.Version},
		{"Size", d.Size}, {"Plan", d.Plan}, {"Read nodes", strconv.Itoa(d.ReadNodes)}, {"Storage", fmt.Sprintf("%d GB", d.StorageGb)},
		{"Region", d.Region}, {"Endpoint", orDash(s(d.Endpoint)) + port}, {"Database", orDash(s(d.DatabaseName))},
		{"User", orDash(s(d.Username))}, {"Trusted sources", sources(d.TrustedSources)}, {"Project", d.ProjectId},
		{"Tags", orDash(strings.Join(d.Tags, ", "))}, {"Error", orDash(s(d.ErrorMessage))}, {"Created", s(d.CreatedAt)},
	}, d)
}

// trustedSources turns server:NAME, cluster:NAME and hosting:ID into API sources.
func (a *app) trustedSources(ctx context.Context, refs []string) ([]cloudxino.TrustedSource, error) {
	out := []cloudxino.TrustedSource{}
	for _, ref := range refs {
		kind, name, ok := strings.Cut(ref, ":")
		if !ok {
			kind, name = "server", ref
		}
		switch kind {
		case "server", "vps":
			v, err := a.findServer(ctx, name)
			if err != nil {
				return nil, err
			}
			out = append(out, cloudxino.TrustedSource{Type: cloudxino.TrustedServer, Id: v.Id})
		case "cluster", "kubernetes":
			v, err := a.findCluster(ctx, name)
			if err != nil {
				return nil, err
			}
			out = append(out, cloudxino.TrustedSource{Type: cloudxino.TrustedCluster, Id: v.Id})
		case "hosting":
			out = append(out, cloudxino.TrustedSource{Type: cloudxino.TrustedHosting, Id: name})
		default:
			return nil, usagef("trusted source %q: want server:NAME, cluster:NAME or hosting:ID", ref)
		}
	}
	return out, nil
}

func (a *app) dbListCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List databases",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			opts := &cloudxino.ListDatabasesOptions{}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				opts.ProjectID = p.Id
			}
			list, err := c.Databases.List(ctx, opts)
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "ENGINE", "SIZE", "PLAN", "STATUS", "ENDPOINT"}, data: list}
			for _, d := range list {
				t.rows = append(t.rows, []string{d.Id, d.Name, d.Engine + " " + d.Version, d.Size, d.Plan, d.Status, orDash(s(d.Endpoint))})
				t.ids = append(t.ids, d.Id)
			}
			return a.print(t)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this project (ID or name)")
	return cmd
}

func (a *app) dbGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get DATABASE",
		Short: "Show a database",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			full, err := c.Databases.Get(cmd.Context(), d.Id)
			if err != nil {
				return err
			}
			return a.printDatabase(full)
		},
	}
}

func (a *app) dbCreateCmd() *cobra.Command {
	var (
		req                                                          cloudxino.CreateRDSRequest
		engine, version, plan, region, dbName, vpc, project, idemKey string
		trusted                                                      []string
		wait                                                         bool
		timeout                                                      time.Duration
	)
	cmd := &cobra.Command{
		Use:   "create --name NAME --size SIZE",
		Short: "Create a managed database (billed per hour)",
		Example: `  cxctl database create --name shop --engine mysql --version 8.4 --size db-s-2vcpu-4gb \
    --trusted-source server:web-1 --trusted-source cluster:prod --wait
  cxctl database sizes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if req.Name == "" || req.Size == "" {
				return usagef("--name and --size are required")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			setStr(&req.Engine, engine)
			setStr(&req.Version, version)
			setStr(&req.Plan, plan)
			setStr(&req.Region, region)
			setStr(&req.DatabaseName, dbName)
			if len(trusted) > 0 {
				src, err := a.trustedSources(ctx, trusted)
				if err != nil {
					return err
				}
				req.TrustedSources = &src
			}
			if vpc != "" {
				v, err := a.findVPC(ctx, vpc)
				if err != nil {
					return err
				}
				req.VpcId = &v.Id
			}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			d, err := c.Databases.Create(ctx, req, idemKey)
			if err != nil {
				return err
			}
			if wait {
				a.progress("Waiting for database %s (%s) to be available...", d.Name, d.Id)
				if d, err = c.Databases.WaitAvailable(ctx, d.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			return a.printDatabase(d)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "name (required)")
	f.StringVar(&req.Size, "size", "", "size slug (required; see: cxctl database sizes)")
	f.StringVar(&engine, "engine", "", "mysql (default), postgresql or valkey")
	f.StringVar(&version, "version", "", "engine version (default: the newest)")
	f.StringVar(&plan, "plan", "", "single (default) or ha (3 nodes)")
	f.StringVar(&region, "region", "", "region ID (default: the default region)")
	f.StringVar(&dbName, "database-name", "", "first database to create (default: app)")
	f.StringSliceVar(&trusted, "trusted-source", nil, "who may connect: server:NAME, cluster:NAME or hosting:ID; repeatable")
	f.StringVar(&vpc, "vpc", "", "VPC (ID or name)")
	f.StringVar(&project, "project", "", "project ID or name (default: the team's default project)")
	f.StringVar(&idemKey, "idempotency-key", "", "reuse a key to make re-running this command safe")
	f.BoolVar(&wait, "wait", false, "wait until the database is available")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) dbUpdateCmd() *cobra.Command {
	var (
		size, plan, project string
		readNodes           int
		trusted, tags       []string
		wait                bool
		timeout             time.Duration
	)
	cmd := &cobra.Command{
		Use:   "update DATABASE",
		Short: "Resize a database, change its plan, read nodes, trusted sources, tags or project",
		Example: `  cxctl database update shop --size db-s-4vcpu-8gb --wait
  cxctl database update shop --trusted-source server:web-1 --trusted-source server:web-2`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			f := cmd.Flags()
			var req cloudxino.UpdateRDSRequest
			var set cloudxino.SettingsRequest
			setStr(&req.Size, size)
			setStr(&req.Plan, plan)
			if f.Changed("read-nodes") {
				req.ReadNodes = &readNodes
			}
			if f.Changed("trusted-source") {
				src, err := a.trustedSources(ctx, trusted)
				if err != nil {
					return err
				}
				req.TrustedSources = &src
			}
			if f.Changed("tag") {
				set.Tags = &tags
			}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				set.ProjectId = &p.Id
			}
			changeSpec := req.Size != nil || req.Plan != nil || req.ReadNodes != nil || req.TrustedSources != nil
			changeSettings := set.Tags != nil || set.ProjectId != nil
			if !changeSpec && !changeSettings {
				return usagef("nothing to change")
			}
			d, err := a.findDatabase(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out := &d
			if changeSettings {
				if out, err = c.Databases.UpdateSettings(ctx, d.Id, set); err != nil {
					return err
				}
			}
			if changeSpec {
				if out, err = c.Databases.Update(ctx, d.Id, req); err != nil {
					return err
				}
				if wait {
					if out, err = c.Databases.WaitAvailable(ctx, d.Id, a.waitOpts(timeout)); err != nil {
						return err
					}
				}
			}
			return a.printDatabase(out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&size, "size", "", "new size slug")
	f.StringVar(&plan, "plan", "", "single or ha")
	f.IntVar(&readNodes, "read-nodes", 0, "read-only replicas")
	f.StringSliceVar(&trusted, "trusted-source", nil, "replaces all trusted sources: server:NAME, cluster:NAME or hosting:ID; repeatable")
	f.StringSliceVar(&tags, "tag", nil, "tag; repeatable; replaces all tags")
	f.StringVar(&project, "project", "", "move to this project (ID or name)")
	f.BoolVar(&wait, "wait", false, "wait until the change is done")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) dbDeleteCmd() *cobra.Command {
	var yes, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "delete DATABASE",
		Aliases: []string{"rm"},
		Short:   "Delete a database and its data",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			d, err := a.findDatabase(ctx, args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting database "+d.Name+" and all its data"); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Databases.Delete(ctx, d.Id); err != nil {
				return err
			}
			if wait {
				if err := c.Databases.WaitDeleted(ctx, d.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			a.done("Deleted database %s (%s).", d.Name, d.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the database is gone")
	cmd.Flags().DurationVar(&timeout, "timeout", 20*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) dbCredentialsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "credentials DATABASE",
		Aliases: []string{"connection"},
		Short:   "Show how to connect as the main user (with the password)",
		Example: `  mysql "$(cxctl database credentials shop -o json | jq -r .uri)"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			cr, err := c.Databases.Credentials(cmd.Context(), d.Id)
			if err != nil {
				return err
			}
			return a.printObject(d.Id, [][2]string{
				{"Host", cr.Host}, {"Port", strconv.Itoa(cr.Port)}, {"User", cr.Username}, {"Password", cr.Password},
				{"Database", orDash(s(cr.Database))}, {"SSL mode", orDash(s(cr.SSLMode))}, {"URI", cr.URI},
			}, cr)
		},
	}
}

func (a *app) dbResetPasswordCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "reset-password DATABASE",
		Short: "Give the main user a new password (apps using the old one stop connecting)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Resetting the main password of "+d.Name); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Databases.ResetPassword(cmd.Context(), d.Id); err != nil {
				return err
			}
			a.done("A new password is being set; \"cxctl database credentials %s\" shows it in a minute.", d.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) dbSizesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sizes",
		Short: "Database sizes with hourly prices (JSON)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			raw, err := c.Databases.Sizes(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintln(a.out, string(raw))
			return nil
		},
	}
}

// --- users ---------------------------------------------------------------------------------------

func (a *app) dbUserListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list DATABASE",
		Aliases: []string{"ls"},
		Short:   "List users",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			list, err := c.Databases.ListUsers(cmd.Context(), d.Id)
			if err != nil {
				return err
			}
			t := table{header: []string{"USER", "HOST", "ACCESS", "PROTECTED"}, data: list}
			for _, u := range list {
				t.rows = append(t.rows, []string{u.Username, u.Host, orDash(s(u.Access)), strconv.FormatBool(u.Protected)})
				t.ids = append(t.ids, u.Username)
			}
			return a.print(t)
		},
	}
}

func (a *app) printUser(d cloudxino.Database, u *cloudxino.DatabaseUser) error {
	return a.printObject(u.Username, [][2]string{{"Database", d.Name}, {"User", u.Username}, {"Password", orDash(s(u.Password))}}, u)
}

func (a *app) dbUserCreateCmd() *cobra.Command {
	var access string
	cmd := &cobra.Command{
		Use:     "create DATABASE USERNAME",
		Short:   "Add a user (prints its password)",
		Example: `  cxctl database user create shop report --access readonly`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			req := cloudxino.NewUser{Username: args[1]}
			setStr(&req.Access, access)
			c, _ := a.api()
			u, err := c.Databases.CreateUser(cmd.Context(), d.Id, req)
			if err != nil {
				return err
			}
			return a.printUser(d, u)
		},
	}
	cmd.Flags().StringVar(&access, "access", "", "readwrite (default) or readonly, on every database")
	return cmd
}

func (a *app) dbUserResetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reset-password DATABASE USERNAME",
		Short: "Give a user a new password (prints it)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			u, err := c.Databases.ResetUserPassword(cmd.Context(), d.Id, args[1])
			if err != nil {
				return err
			}
			return a.printUser(d, u)
		},
	}
}

func (a *app) dbUserDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete DATABASE USERNAME",
		Aliases: []string{"rm"},
		Short:   "Remove a user",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Removing user "+args[1]+" from "+d.Name); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Databases.DeleteUser(cmd.Context(), d.Id, args[1]); err != nil {
				return err
			}
			a.done("Removed user %s from %s.", args[1], d.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// --- schemas -------------------------------------------------------------------------------------

func (a *app) dbSchemaListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list DATABASE",
		Aliases: []string{"ls"},
		Short:   "List the databases inside a managed database",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			list, err := c.Databases.ListSchemas(cmd.Context(), d.Id)
			if err != nil {
				return err
			}
			t := table{header: []string{"NAME", "TABLES", "SIZE"}, data: list}
			for _, sc := range list {
				sz := sc.SizeBytes
				t.rows = append(t.rows, []string{sc.Name, strconv.Itoa(sc.Tables), size(&sz)})
				t.ids = append(t.ids, sc.Name)
			}
			return a.print(t)
		},
	}
}

func (a *app) dbSchemaCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "create DATABASE NAME",
		Short: "Create a database inside a managed database",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Databases.CreateSchema(cmd.Context(), d.Id, args[1]); err != nil {
				return err
			}
			a.done("Created database %s in %s.", args[1], d.Name)
			return nil
		},
	}
}

func (a *app) dbSchemaDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete DATABASE NAME",
		Aliases: []string{"rm", "drop"},
		Short:   "Drop a database inside a managed database",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Dropping database "+args[1]+" in "+d.Name+" and all its tables"); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Databases.DeleteSchema(cmd.Context(), d.Id, args[1]); err != nil {
				return err
			}
			a.done("Dropped database %s in %s.", args[1], d.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// --- backups -------------------------------------------------------------------------------------

func (a *app) findDBBackup(ctx context.Context, d cloudxino.Database, ref string) (cloudxino.DatabaseBackup, error) {
	c, _ := a.api()
	all, err := c.Databases.ListBackups(ctx, d.Id)
	if err != nil {
		return cloudxino.DatabaseBackup{}, err
	}
	return pick("backup", ref, all, func(v cloudxino.DatabaseBackup) string { return v.Id }, func(v cloudxino.DatabaseBackup) string { return v.Name })
}

func (a *app) dbBackupListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list DATABASE",
		Aliases: []string{"ls"},
		Short:   "List a database's backups",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			list, err := c.Databases.ListBackups(cmd.Context(), d.Id)
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "KIND", "STATUS", "SIZE", "CREATED"}, data: list}
			for _, b := range list {
				sz := b.SizeBytes
				t.rows = append(t.rows, []string{b.Id, b.Name, b.Kind, b.Status, size(&sz), s(b.CreatedAt)})
				t.ids = append(t.ids, b.Id)
			}
			return a.print(t)
		},
	}
}

func (a *app) dbBackupCreateCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "create DATABASE",
		Short: "Take a backup now (kept until deleted, billed by stored GB)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.findDatabase(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			b, err := c.Databases.Backup(cmd.Context(), d.Id, name)
			if err != nil {
				return err
			}
			return a.printObject(b.Id, [][2]string{{"ID", b.Id}, {"Name", b.Name}, {"Status", b.Status}}, b)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "backup name")
	return cmd
}

func (a *app) dbBackupRestoreCmd() *cobra.Command {
	var name, size, plan string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "restore DATABASE BACKUP --name NEW-NAME",
		Short:   "Create a new database from a backup",
		Example: `  cxctl database backup restore shop nightly-2026-12-01 --name shop-copy --wait`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return usagef("--name (of the new database) is required")
			}
			ctx := cmd.Context()
			d, err := a.findDatabase(ctx, args[0])
			if err != nil {
				return err
			}
			b, err := a.findDBBackup(ctx, d, args[1])
			if err != nil {
				return err
			}
			req := cloudxino.RestoreRDSRequest{Name: name}
			setStr(&req.Size, size)
			setStr(&req.Plan, plan)
			src := d.TrustedSources
			req.TrustedSources = &src
			c, _ := a.api()
			out, err := c.Databases.RestoreBackup(ctx, b.Id, req)
			if err != nil {
				return err
			}
			if wait {
				if out, err = c.Databases.WaitAvailable(ctx, out.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			return a.printDatabase(out)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name of the new database (required)")
	cmd.Flags().StringVar(&size, "size", "", "size (default: the original's)")
	cmd.Flags().StringVar(&plan, "plan", "", "plan (default: the original's)")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the new database is available")
	cmd.Flags().DurationVar(&timeout, "timeout", 60*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) dbBackupDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete DATABASE BACKUP",
		Aliases: []string{"rm"},
		Short:   "Delete a backup",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			d, err := a.findDatabase(ctx, args[0])
			if err != nil {
				return err
			}
			b, err := a.findDBBackup(ctx, d, args[1])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting backup "+b.Name+" of "+d.Name); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Databases.DeleteBackup(ctx, d.Id, b.Id); err != nil {
				return err
			}
			a.done("Deleted backup %s.", b.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
