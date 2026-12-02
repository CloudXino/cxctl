package cli

import (
	"context"
	"strconv"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) bucketCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "bucket",
		Aliases: []string{"buckets", "s3", "cs3"},
		Short:   "Manage object storage (CS3) buckets",
		Long: `S3-compatible buckets. Use any S3 client (aws, rclone, s3cmd) with the endpoint and keys
from "cxctl bucket credentials". Buckets are named by ID or by name.`,
	}
	cmd.AddCommand(a.bucketListCmd(), a.bucketGetCmd(), a.bucketCreateCmd(), a.bucketAccessCmd(), a.bucketDeleteCmd(), a.bucketCredentialsCmd())
	return cmd
}

func (a *app) findBucket(ctx context.Context, ref string) (cloudxino.Bucket, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.Bucket{}, err
	}
	all, err := c.Buckets.List(ctx, nil)
	if err != nil {
		return cloudxino.Bucket{}, err
	}
	return pick("bucket", ref, all, func(v cloudxino.Bucket) string { return v.Id }, func(v cloudxino.Bucket) string { return v.Name })
}

func access(public bool) string {
	if public {
		return "public"
	}
	return "private"
}

func (a *app) printBucket(b *cloudxino.Bucket) error {
	objects := "-"
	if b.ObjectCount != nil {
		objects = strconv.FormatInt(*b.ObjectCount, 10)
	}
	return a.printObject(b.Id, [][2]string{
		{"ID", b.Id}, {"Name", b.Name}, {"Status", b.Status}, {"Region", b.Region}, {"Access", access(b.PublicAccess)},
		{"Endpoint", orDash(s(b.Endpoint))}, {"Size", size(b.SizeBytes)}, {"Objects", objects},
		{"Project", b.ProjectId}, {"Created", s(b.CreatedAt)},
	}, b)
}

func (a *app) bucketListCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List buckets",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			opts := &cloudxino.ListBucketsOptions{}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				opts.ProjectID = p.Id
			}
			list, err := c.Buckets.List(ctx, opts)
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "REGION", "ACCESS", "SIZE", "STATUS"}, data: list}
			for _, b := range list {
				t.rows = append(t.rows, []string{b.Id, b.Name, b.Region, access(b.PublicAccess), size(b.SizeBytes), b.Status})
				t.ids = append(t.ids, b.Id)
			}
			return a.print(t)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this project (ID or name)")
	return cmd
}

func (a *app) bucketGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get BUCKET",
		Short: "Show a bucket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := a.findBucket(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printBucket(&b)
		},
	}
}

func (a *app) bucketCreateCmd() *cobra.Command {
	var req cloudxino.CreateS3Request
	var region, project, idemKey string
	var public bool
	cmd := &cobra.Command{
		Use:     "create NAME",
		Short:   "Create a bucket (billed by stored GB)",
		Example: `  cxctl bucket create acme-assets --public`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			req.Name = args[0]
			setStr(&req.Region, region)
			if public {
				req.PublicAccess = &public
			}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			b, err := c.Buckets.Create(ctx, req, idemKey)
			if err != nil {
				return err
			}
			return a.printBucket(b)
		},
	}
	cmd.Flags().StringVar(&region, "region", "", "region ID (default: the default region)")
	cmd.Flags().StringVar(&project, "project", "", "project ID or name (default: the team's default project)")
	cmd.Flags().BoolVar(&public, "public", false, "anyone may read every object")
	cmd.Flags().StringVar(&idemKey, "idempotency-key", "", "reuse a key to make re-running this command safe")
	return cmd
}

func (a *app) bucketAccessCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "access BUCKET public|private",
		Short:   "Make every object in a bucket readable by anyone, or private again",
		Example: `  cxctl bucket access acme-assets public`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[1] != "public" && args[1] != "private" {
				return usagef("access must be public or private")
			}
			b, err := a.findBucket(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out, err := c.Buckets.SetPublic(cmd.Context(), b.Id, args[1] == "public")
			if err != nil {
				return err
			}
			return a.printBucket(out)
		},
	}
}

func (a *app) bucketDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete BUCKET",
		Aliases: []string{"rm"},
		Short:   "Delete a bucket and every object in it",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := a.findBucket(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting bucket "+b.Name+" and every object in it"); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Buckets.Delete(cmd.Context(), b.Id); err != nil {
				return err
			}
			a.done("Deleted bucket %s (%s).", b.Name, b.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) bucketCredentialsCmd() *cobra.Command {
	var rotate, yes bool
	cmd := &cobra.Command{
		Use:   "credentials",
		Short: "Show the team's S3 endpoint and keys (or replace them with --rotate)",
		Example: `  eval "$(cxctl bucket credentials -o json | jq -r '"export AWS_ACCESS_KEY_ID=\(.access_key) AWS_SECRET_ACCESS_KEY=\(.secret_key)"')"
  cxctl bucket credentials --rotate`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			var cr *cloudxino.S3Credentials
			if rotate {
				if err := a.confirm(yes, "Replacing the team's S3 keys; the old ones stop working"); err != nil {
					return err
				}
				cr, err = c.Buckets.RotateCredentials(cmd.Context())
			} else {
				cr, err = c.Buckets.Credentials(cmd.Context())
			}
			if err != nil {
				return err
			}
			return a.printObject(cr.AccessKey, [][2]string{
				{"Endpoint", cr.Endpoint}, {"Region", orDash(cr.Region)}, {"Access key", cr.AccessKey}, {"Secret key", cr.SecretKey},
			}, cr)
		},
	}
	cmd.Flags().BoolVar(&rotate, "rotate", false, "replace the keys")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// --- Container Hub registries --------------------------------------------------------------------

func (a *app) registryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "registry",
		Aliases: []string{"registries", "cch"},
		Short:   "Manage Container Hub registries (private image registries)",
	}
	repos := &cobra.Command{Use: "repository", Aliases: []string{"repositories", "repo"}, Short: "List and delete a registry's repositories and images"}
	repos.AddCommand(a.repoListCmd(), a.repoImagesCmd(), a.repoDeleteCmd())
	cmd.AddCommand(a.registryListCmd(), a.registryGetCmd(), a.registryCreateCmd(), a.registryDeleteCmd(), repos)
	return cmd
}

func (a *app) findRegistry(ctx context.Context, ref string) (cloudxino.ContainerRegistry, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.ContainerRegistry{}, err
	}
	all, err := c.Registries.List(ctx, nil)
	if err != nil {
		return cloudxino.ContainerRegistry{}, err
	}
	return pick("registry", ref, all, func(v cloudxino.ContainerRegistry) string { return v.Id }, func(v cloudxino.ContainerRegistry) string { return v.Name })
}

func (a *app) printRegistry(r *cloudxino.ContainerRegistry) error {
	return a.printObject(r.Id, [][2]string{
		{"ID", r.Id}, {"Name", r.Name}, {"Status", r.Status}, {"Region", r.Region}, {"Endpoint", r.Endpoint},
		{"Project", s(r.ProjectId)}, {"Created", s(r.CreatedAt)},
	}, r)
}

func (a *app) registryListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List registries",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			list, err := c.Registries.List(cmd.Context(), nil)
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "REGION", "ENDPOINT", "STATUS"}, data: list}
			for _, r := range list {
				t.rows = append(t.rows, []string{r.Id, r.Name, r.Region, r.Endpoint, r.Status})
				t.ids = append(t.ids, r.Id)
			}
			return a.print(t)
		},
	}
}

func (a *app) registryGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get REGISTRY",
		Short: "Show a registry",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.findRegistry(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printRegistry(&r)
		},
	}
}

func (a *app) registryCreateCmd() *cobra.Command {
	var region, project, idemKey string
	var wait bool
	cmd := &cobra.Command{
		Use:     "create NAME",
		Short:   "Create a registry",
		Example: `  cxctl registry create my-hub --wait`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			req := cloudxino.CreateRegistryRequest{Name: args[0]}
			setStr(&req.Region, region)
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			r, err := c.Registries.Create(ctx, req, idemKey)
			if err != nil {
				return err
			}
			if wait {
				if r, err = c.Registries.WaitActive(ctx, r.Id, a.waitOpts(0)); err != nil {
					return err
				}
			}
			return a.printRegistry(r)
		},
	}
	cmd.Flags().StringVar(&region, "region", "", "region ID (default: the default region)")
	cmd.Flags().StringVar(&project, "project", "", "project ID or name (default: the team's default project)")
	cmd.Flags().StringVar(&idemKey, "idempotency-key", "", "reuse a key to make re-running this command safe")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the registry is active")
	return cmd
}

func (a *app) registryDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete REGISTRY",
		Aliases: []string{"rm"},
		Short:   "Delete a registry and every image in it",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.findRegistry(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting registry "+r.Name+" and every image in it"); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Registries.Delete(cmd.Context(), r.Id); err != nil {
				return err
			}
			a.done("Deleted registry %s (%s).", r.Name, r.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func (a *app) repoListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list REGISTRY",
		Aliases: []string{"ls"},
		Short:   "List a registry's repositories",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.findRegistry(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			list, err := c.Registries.Repositories(cmd.Context(), r.Id)
			if err != nil {
				return err
			}
			t := table{header: []string{"REPOSITORY", "IMAGES", "PULLS", "UPDATED"}, data: list}
			for _, rp := range list {
				t.rows = append(t.rows, []string{rp.Name, strconv.Itoa(rp.ArtifactCount), strconv.Itoa(rp.PullCount), s(rp.UpdatedAt)})
				t.ids = append(t.ids, rp.Name)
			}
			return a.print(t)
		},
	}
}

func (a *app) repoImagesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "images REGISTRY REPOSITORY",
		Short: "List a repository's images (digests and tags)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.findRegistry(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			list, err := c.Registries.Artifacts(cmd.Context(), r.Id, args[1])
			if err != nil {
				return err
			}
			t := table{header: []string{"DIGEST", "TAGS", "SIZE", "PUSHED"}, data: list}
			for _, im := range list {
				sz := im.SizeBytes
				t.rows = append(t.rows, []string{im.Digest, orDash(joinStrings(im.Tags)), size(&sz), s(im.PushedAt)})
				t.ids = append(t.ids, im.Digest)
			}
			return a.print(t)
		},
	}
}

func joinStrings(v []string) string { return join(&v) }

func (a *app) repoDeleteCmd() *cobra.Command {
	var digest string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete REGISTRY REPOSITORY [--digest DIGEST]",
		Short: "Delete a repository, or one image of it with --digest",
		Example: `  cxctl registry repository delete my-hub web --digest sha256:4f...
  cxctl registry repository delete my-hub old-app`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.findRegistry(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			what := "Deleting repository " + args[1] + " and all its images"
			if digest != "" {
				what = "Deleting image " + digest + " of " + args[1]
			}
			if err := a.confirm(yes, what); err != nil {
				return err
			}
			c, _ := a.api()
			if digest != "" {
				err = c.Registries.DeleteArtifact(cmd.Context(), r.Id, args[1], digest)
			} else {
				err = c.Registries.DeleteRepository(cmd.Context(), r.Id, args[1])
			}
			if err != nil {
				return err
			}
			a.done("Deleted.")
			return nil
		},
	}
	cmd.Flags().StringVar(&digest, "digest", "", "delete only this image")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
