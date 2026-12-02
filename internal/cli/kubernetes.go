package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) kubernetesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "kubernetes",
		Aliases: []string{"k8s", "cks", "cluster", "clusters"},
		Short:   "Manage Kubernetes (CKS) clusters and their node pools",
		Long: `CKS clusters: a managed Kubernetes control plane plus worker node pools, billed per hour
until deleted. Clusters and node pools are named by ID or by name.`,
	}
	np := &cobra.Command{
		Use:     "nodepool",
		Aliases: []string{"nodepools", "pool", "np"},
		Short:   "Manage a cluster's node pools",
	}
	np.AddCommand(a.npListCmd(), a.npCreateCmd(), a.npUpdateCmd(), a.npDeleteCmd())
	cmd.AddCommand(a.k8sListCmd(), a.k8sGetCmd(), a.k8sCreateCmd(), a.k8sUpdateCmd(), a.k8sDeleteCmd(), a.k8sKubeconfigCmd(), np)
	return cmd
}

func (a *app) findCluster(ctx context.Context, ref string) (cloudxino.Cluster, error) {
	c, err := a.api()
	if err != nil {
		return cloudxino.Cluster{}, err
	}
	all, err := c.Clusters.List(ctx, nil)
	if err != nil {
		return cloudxino.Cluster{}, err
	}
	return pick("cluster", ref, all, func(v cloudxino.Cluster) string { return v.Id }, func(v cloudxino.Cluster) string { return v.Name })
}

func (a *app) findNodePool(ctx context.Context, clusterID, ref string) (cloudxino.NodePool, error) {
	c, _ := a.api()
	all, err := c.Clusters.ListNodePools(ctx, clusterID)
	if err != nil {
		return cloudxino.NodePool{}, err
	}
	return pick("node pool", ref, all, func(v cloudxino.NodePool) string { return v.Id }, func(v cloudxino.NodePool) string { return v.Name })
}

func (a *app) printCluster(v *cloudxino.Cluster) error {
	fields := [][2]string{
		{"ID", v.Id}, {"Name", v.Name}, {"Status", v.Status}, {"Kubernetes", v.KubernetesVersion},
		{"Region", v.Region}, {"Project", v.ProjectId}, {"API endpoint", orDash(s(v.ApiEndpoint))},
		{"Tags", orDash(strings.Join(v.Tags, ", "))}, {"Error", orDash(s(v.ErrorMessage))}, {"Created", s(v.CreatedAt)},
	}
	for _, p := range v.NodePools {
		fields = append(fields, [2]string{"  pool " + p.Name, fmt.Sprintf("%d x %d vCPU / %d GB (%s)", p.Count, p.Cpu, p.Memory, p.Status)})
	}
	return a.printObject(v.Id, fields, v)
}

func (a *app) k8sListCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List clusters",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			opts := &cloudxino.ListClustersOptions{}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				opts.ProjectID = p.Id
			}
			list, err := c.Clusters.List(ctx, opts)
			if err != nil {
				return err
			}
			t := table{header: []string{"ID", "NAME", "STATUS", "VERSION", "REGION", "NODES"}, data: list}
			for _, v := range list {
				nodes := 0
				for _, p := range v.NodePools {
					nodes += p.Count
				}
				t.rows = append(t.rows, []string{v.Id, v.Name, v.Status, v.KubernetesVersion, v.Region, strconv.Itoa(nodes)})
				t.ids = append(t.ids, v.Id)
			}
			return a.print(t)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this project (ID or name)")
	return cmd
}

func (a *app) k8sGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get CLUSTER",
		Short: "Show a cluster",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := a.findCluster(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			full, err := c.Clusters.Get(cmd.Context(), v.Id)
			if err != nil {
				return err
			}
			full.NodePools = v.NodePools
			return a.printCluster(full)
		},
	}
}

func (a *app) k8sCreateCmd() *cobra.Command {
	var (
		req                                           cloudxino.CreateClusterRequest
		version, region, vpc, project, idempotencyKey string
		nodeCount                                     int
		noIngress, wait                               bool
		timeout                                       time.Duration
	)
	cmd := &cobra.Command{
		Use:   "create --name NAME --node-size SIZE",
		Short: "Create a cluster with one node pool (billed per hour)",
		Example: `  cxctl kubernetes create --name prod --node-size k8s-2vcpu-4gb --node-count 3 --wait
  cxctl kubernetes kubeconfig prod > ~/.kube/prod.yaml`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if req.Name == "" || req.NodeSize == "" {
				return usagef("--name and --node-size are required")
			}
			ctx := cmd.Context()
			c, err := a.api()
			if err != nil {
				return err
			}
			setStr(&req.KubernetesVersion, version)
			setStr(&req.Region, region)
			if cmd.Flags().Changed("node-count") {
				req.NodeCount = &nodeCount
			}
			if noIngress {
				f := false
				req.Ingress = &f
			}
			if vpc != "" {
				v, err := a.findVPC(ctx, vpc)
				if err != nil {
					return err
				}
				req.VpcId = &v.Id
				if req.Region == nil {
					req.Region = &v.Region
				}
			}
			if project != "" {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			v, err := c.Clusters.Create(ctx, req, idempotencyKey)
			if err != nil {
				return err
			}
			if wait {
				a.progress("Waiting for cluster %s (%s) to be active (about 5 minutes)...", v.Name, v.Id)
				if v, err = c.Clusters.WaitActive(ctx, v.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			return a.printCluster(v)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "name (required)")
	f.StringVar(&req.NodeSize, "node-size", "", "worker size slug, e.g. k8s-2vcpu-4gb (required)")
	f.IntVar(&nodeCount, "node-count", 2, "workers in the default pool")
	f.StringVar(&version, "version", "", "Kubernetes version (default: the newest offered)")
	f.StringVar(&region, "region", "", "region ID (default: the default region)")
	f.StringVar(&vpc, "vpc", "", "VPC (ID or name) for the nodes")
	f.StringVar(&project, "project", "", "project ID or name (default: the team's default project)")
	f.BoolVar(&noIngress, "no-ingress", false, "do not install the Traefik ingress controller")
	f.StringVar(&idempotencyKey, "idempotency-key", "", "reuse a key to make re-running this command safe")
	f.BoolVar(&wait, "wait", false, "wait until the cluster is active")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) k8sUpdateCmd() *cobra.Command {
	var name, project string
	var tags []string
	cmd := &cobra.Command{
		Use:   "update CLUSTER",
		Short: "Rename a cluster, move it to another project or replace its tags",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			f := cmd.Flags()
			var req cloudxino.UpdateClusterRequest
			if f.Changed("name") {
				req.Name = &name
			}
			if f.Changed("tag") {
				req.Tags = &tags
			}
			if f.Changed("project") {
				p, err := a.findProject(ctx, project)
				if err != nil {
					return err
				}
				req.ProjectId = &p.Id
			}
			if req.Name == nil && req.Tags == nil && req.ProjectId == nil {
				return usagef("nothing to change: give --name, --project or --tag")
			}
			v, err := a.findCluster(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out, err := c.Clusters.Update(ctx, v.Id, req)
			if err != nil {
				return err
			}
			return a.printCluster(out)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&project, "project", "", "project ID or name")
	cmd.Flags().StringSliceVar(&tags, "tag", nil, "tag; repeatable; replaces all tags (--tag= clears them)")
	return cmd
}

func (a *app) k8sDeleteCmd() *cobra.Command {
	var yes, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "delete CLUSTER",
		Aliases: []string{"rm"},
		Short:   "Delete a cluster and its nodes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := a.findCluster(ctx, args[0])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, "Deleting cluster "+v.Name+" and all its nodes"); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Clusters.Delete(ctx, v.Id); err != nil {
				return err
			}
			if wait {
				if err := c.Clusters.WaitDeleted(ctx, v.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			a.done("Deleted cluster %s (%s).", v.Name, v.Id)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the cluster is gone")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) k8sKubeconfigCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "kubeconfig CLUSTER",
		Short: "Print a cluster's admin kubeconfig (or save it with --file)",
		Example: `  cxctl kubernetes kubeconfig prod --file ~/.kube/prod.yaml
  KUBECONFIG=~/.kube/prod.yaml kubectl get nodes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := a.findCluster(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			cfg, err := c.Clusters.Kubeconfig(cmd.Context(), v.Id)
			if err != nil {
				return err
			}
			if file == "" {
				fmt.Fprint(a.out, cfg)
				return nil
			}
			if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
				return err
			}
			a.done("Saved the kubeconfig of %s to %s.", v.Name, file)
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "write it to this file (mode 600) instead of standard output")
	return cmd
}

// parseLabels reads key=value pairs.
func parseLabels(pairs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, usagef("label %q: want key=value", p)
		}
		out[k] = v
	}
	return out, nil
}

// parseTaints reads key[=value]:Effect.
func parseTaints(specs []string) ([]cloudxino.Taint, error) {
	out := []cloudxino.Taint{}
	for _, spec := range specs {
		kv, effect, ok := strings.Cut(spec, ":")
		if !ok || kv == "" || (effect != "NoSchedule" && effect != "PreferNoSchedule" && effect != "NoExecute") {
			return nil, usagef("taint %q: want key[=value]:NoSchedule|PreferNoSchedule|NoExecute", spec)
		}
		t := cloudxino.Taint{Effect: effect}
		k, v, hasValue := strings.Cut(kv, "=")
		t.Key = k
		if hasValue {
			t.Value = &v
		}
		out = append(out, t)
	}
	return out, nil
}

func poolTable(list []cloudxino.NodePool) table {
	t := table{header: []string{"ID", "NAME", "SIZE", "NODES", "AUTOSCALE", "STATUS"}, data: list}
	for _, p := range list {
		auto := "-"
		if p.AutoScaling {
			auto = fmt.Sprintf("%d-%d", p.MinCount, p.MaxCount)
		}
		t.rows = append(t.rows, []string{p.Id, p.Name, orDash(s(p.SizeSlug)), strconv.Itoa(p.Count), auto, p.Status})
		t.ids = append(t.ids, p.Id)
	}
	return t
}

func (a *app) npListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list CLUSTER",
		Aliases: []string{"ls"},
		Short:   "List a cluster's node pools",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := a.findCluster(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			list, err := c.Clusters.ListNodePools(cmd.Context(), v.Id)
			if err != nil {
				return err
			}
			return a.print(poolTable(list))
		},
	}
}

// autoscaling reads --autoscale-min / --autoscale-max / --no-autoscale; nil when none is given.
func autoscaling(cmd *cobra.Command, min, max int, off bool) (*cloudxino.NodePoolAutoscaling, error) {
	f := cmd.Flags()
	switch {
	case off:
		return &cloudxino.NodePoolAutoscaling{Enabled: false}, nil
	case f.Changed("autoscale-min") || f.Changed("autoscale-max"):
		if min < 1 || max < min {
			return nil, usagef("give --autoscale-min and --autoscale-max with 1 <= min <= max")
		}
		return &cloudxino.NodePoolAutoscaling{Enabled: true, Min: min, Max: max}, nil
	}
	return nil, nil
}

func (a *app) npCreateCmd() *cobra.Command {
	var (
		req             cloudxino.CreateNodePoolRequest
		count, min, max int
		labels, taints  []string
		wait            bool
		timeout         time.Duration
	)
	cmd := &cobra.Command{
		Use:   "create CLUSTER --name NAME --node-size SIZE",
		Short: "Add a node pool",
		Example: `  cxctl kubernetes nodepool create prod --name gpu --node-size k8s-8vcpu-16gb --count 1 \
    --label workload=batch --taint dedicated=batch:NoSchedule --wait
  cxctl kubernetes nodepool create prod --name web --node-size k8s-2vcpu-4gb --autoscale-min 2 --autoscale-max 6`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if req.Name == "" || req.NodeSize == "" {
				return usagef("--name and --node-size are required")
			}
			var err error
			if req.Labels, err = parseLabels(labels); err != nil {
				return err
			}
			if req.Taints, err = parseTaints(taints); err != nil {
				return err
			}
			if req.Autoscaling, err = autoscaling(cmd, min, max, false); err != nil {
				return err
			}
			if cmd.Flags().Changed("count") {
				req.Count = &count
			}
			ctx := cmd.Context()
			cl, err := a.findCluster(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			pool, err := c.Clusters.CreateNodePool(ctx, cl.Id, req)
			if err != nil {
				return err
			}
			return a.poolDone(ctx, c, cl, []cloudxino.NodePool{*pool}, wait, timeout)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "pool name: lowercase letters, digits and '-' (required)")
	f.StringVar(&req.NodeSize, "node-size", "", "worker size slug (required)")
	f.IntVar(&count, "count", 2, "nodes")
	f.StringSliceVar(&labels, "label", nil, "node label key=value; repeatable")
	f.StringSliceVar(&taints, "taint", nil, "node taint key[=value]:Effect; repeatable")
	f.IntVar(&min, "autoscale-min", 0, "let the autoscaler keep at least this many nodes")
	f.IntVar(&max, "autoscale-max", 0, "and at most this many")
	f.BoolVar(&wait, "wait", false, "wait until the nodes have joined")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) npUpdateCmd() *cobra.Command {
	var (
		count, min, max int
		labels, taints  []string
		noAutoscale     bool
		wait            bool
		timeout         time.Duration
	)
	cmd := &cobra.Command{
		Use:   "update CLUSTER POOL",
		Short: "Resize a node pool, change its autoscaling, or replace its labels and taints",
		Example: `  cxctl kubernetes nodepool update prod default --count 4 --wait
  cxctl kubernetes nodepool update prod web --no-autoscale --count 3`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var req cloudxino.UpdateNodePoolRequest
			if f.Changed("count") {
				req.Count = &count
			}
			if f.Changed("label") {
				l, err := parseLabels(labels)
				if err != nil {
					return err
				}
				req.Labels = &l
			}
			if f.Changed("taint") {
				t, err := parseTaints(taints)
				if err != nil {
					return err
				}
				req.Taints = &t
			}
			var err error
			if req.Autoscaling, err = autoscaling(cmd, min, max, noAutoscale); err != nil {
				return err
			}
			if req.Count == nil && req.Labels == nil && req.Taints == nil && req.Autoscaling == nil {
				return usagef("nothing to change: give --count, --label, --taint or autoscaling flags")
			}
			ctx := cmd.Context()
			cl, err := a.findCluster(ctx, args[0])
			if err != nil {
				return err
			}
			pool, err := a.findNodePool(ctx, cl.Id, args[1])
			if err != nil {
				return err
			}
			c, _ := a.api()
			out, err := c.Clusters.UpdateNodePool(ctx, cl.Id, pool.Id, req)
			if err != nil {
				return err
			}
			return a.poolDone(ctx, c, cl, []cloudxino.NodePool{*out}, wait, timeout)
		},
	}
	f := cmd.Flags()
	f.IntVar(&count, "count", 0, "nodes")
	f.StringSliceVar(&labels, "label", nil, "node label key=value; repeatable; replaces all labels (--label= clears them)")
	f.StringSliceVar(&taints, "taint", nil, "node taint key[=value]:Effect; repeatable; replaces all taints (--taint= clears them)")
	f.IntVar(&min, "autoscale-min", 0, "turn autoscaling on with at least this many nodes")
	f.IntVar(&max, "autoscale-max", 0, "and at most this many")
	f.BoolVar(&noAutoscale, "no-autoscale", false, "turn autoscaling off")
	f.BoolVar(&wait, "wait", false, "wait until the change is done")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) poolDone(ctx context.Context, c *cloudxino.Client, cl cloudxino.Cluster, pools []cloudxino.NodePool, wait bool, timeout time.Duration) error {
	if wait {
		a.progress("Waiting for cluster %s to finish the change...", cl.Name)
		if _, err := c.Clusters.WaitActive(ctx, cl.Id, a.waitOpts(timeout)); err != nil {
			return err
		}
		all, err := c.Clusters.ListNodePools(ctx, cl.Id)
		if err != nil {
			return err
		}
		for i, p := range pools {
			for _, q := range all {
				if q.Id == p.Id {
					pools[i] = q
				}
			}
		}
	}
	return a.print(poolTable(pools))
}

func (a *app) npDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete CLUSTER POOL",
		Aliases: []string{"rm"},
		Short:   "Remove a node pool and its nodes",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, err := a.findCluster(ctx, args[0])
			if err != nil {
				return err
			}
			pool, err := a.findNodePool(ctx, cl.Id, args[1])
			if err != nil {
				return err
			}
			if err := a.confirm(yes, fmt.Sprintf("Removing node pool %s (%d nodes) from %s", pool.Name, pool.Count, cl.Name)); err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Clusters.DeleteNodePool(ctx, cl.Id, pool.Id); err != nil {
				return err
			}
			a.done("Removing node pool %s from %s.", pool.Name, cl.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}
