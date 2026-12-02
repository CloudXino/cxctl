package cli

import (
	"os"
	"strings"
	"testing"
)

func TestKubernetesLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	out := mustRun(t, f, "kubernetes", "create", "--name", "prod", "--node-size", "k8s-2vcpu-4gb", "--node-count", "3", "--wait")
	contains(t, out, "prod", "active", "https://k8s.example.com:6443")
	contains(t, mustRun(t, f, "k8s", "list"), "NODES", "prod", "3")

	file := t.TempDir() + "/prod.yaml"
	mustRun(t, f, "k8s", "kubeconfig", "prod", "--file", file)
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "kind: Config") {
		t.Fatalf("kubeconfig %q err=%v", b, err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("kubeconfig mode %v", st.Mode())
	}

	mustRun(t, f, "k8s", "update", "prod", "--name", "production", "--tag", "env=prod")
	if cl := f.list("clusters")[0]; cl["name"] != "production" {
		t.Fatalf("cluster %v", cl)
	}

	if r := run(t, f, "", "k8s", "nodepool", "create", "production", "--name", "batch", "--node-size", "k8s-8vcpu-16gb", "--taint", "bad"); r.code == 0 {
		t.Fatalf("bad taint accepted: %+v", r)
	}
	out = mustRun(t, f, "k8s", "nodepool", "create", "production", "--name", "batch", "--node-size", "k8s-8vcpu-16gb",
		"--count", "1", "--label", "workload=batch", "--taint", "dedicated=batch:NoSchedule", "--wait")
	contains(t, out, "batch")
	np := f.list("nodepools")[1]
	taints := np["taints"].([]any)
	if np["labels"].(map[string]any)["workload"] != "batch" || taints[0].(map[string]any)["effect"] != "NoSchedule" || np["count"] != float64(1) {
		t.Fatalf("pool %v", np)
	}
	mustRun(t, f, "k8s", "nodepool", "update", "production", "batch", "--autoscale-min", "1", "--autoscale-max", "4")
	if np["auto_scaling"] != true || np["max_count"] != float64(4) {
		t.Fatalf("pool %v", np)
	}
	contains(t, mustRun(t, f, "k8s", "nodepool", "list", "production"), "AUTOSCALE", "1-4")
	mustRun(t, f, "k8s", "nodepool", "delete", "production", "batch", "--yes")
	if len(f.list("nodepools")) != 1 {
		t.Fatal("pool not deleted")
	}
	mustRun(t, f, "k8s", "delete", "production", "--yes", "--wait")
	if len(f.list("clusters")) != 0 {
		t.Fatal("cluster not deleted")
	}
}
