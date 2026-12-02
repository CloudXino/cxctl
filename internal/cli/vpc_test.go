package cli

import (
	"strings"
	"testing"
)

func TestVPCLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	out := mustRun(t, f, "vpc", "create", "--name", "private", "--ip-range", "10.20.0.0/24", "--project", "Staging")
	contains(t, out, "private", "10.20.0.0/24")
	v := f.list("vpcs")[0]
	if v["project_id"] != "p2" || v["ip_range"] != "10.20.0.0/24" {
		t.Fatalf("created %v", v)
	}
	contains(t, mustRun(t, f, "vpc", "list"), "IP RANGE", "private", "10.20.0.0/24")

	r := run(t, f, "", "vpc", "update", "private")
	if r.code == 0 || !strings.Contains(r.err, "nothing to change") {
		t.Fatalf("empty update: %+v", r)
	}
	mustRun(t, f, "vpc", "update", "private", "--name", "backend", "--firewall-allow=false")
	if v["name"] != "backend" || v["firewall_allow"] != false {
		t.Fatalf("updated %v", v)
	}

	f.put("mc2", map[string]any{"id": "srv-a", "name": "web-1", "status": "running", "region": "dhaka-1"})
	contains(t, mustRun(t, f, "server", "vpc", "web-1", "backend", "--reboot", "--wait"), "web-1", v["id"].(string))
	if f.store["mc2"]["srv-a"]["vpc_id"] != v["id"] {
		t.Fatalf("server not moved: %v", f.store["mc2"]["srv-a"])
	}

	r = run(t, f, "", "vpc", "delete", "backend", "--yes")
	if r.code == 0 || !strings.Contains(r.err, "still has 1 server") {
		t.Fatalf("delete with members: %+v", r)
	}
	mustRun(t, f, "server", "vpc", "web-1", "--leave")
	if f.store["mc2"]["srv-a"]["vpc_id"] != nil {
		t.Fatalf("server still in VPC: %v", f.store["mc2"]["srv-a"])
	}
	mustRun(t, f, "vpc", "delete", "backend", "--yes")
	if len(f.list("vpcs")) != 0 {
		t.Fatal("VPC not deleted")
	}
}

func TestServerVPCNeedsTarget(t *testing.T) {
	f := newFakeAPI(t)
	if r := run(t, f, "", "server", "vpc", "web-1"); r.code == 0 || !strings.Contains(r.err, "give a VPC or --leave") {
		t.Fatalf("%+v", r)
	}
}

func TestServerCreateInVPC(t *testing.T) {
	f := newFakeAPI(t)
	f.put("vpcs", map[string]any{"id": "vpc-1", "name": "private", "region": "dhaka-2", "ip_range": "10.10.0.0/20", "member_count": 0})
	mustRun(t, f, "server", "create", "--name", "db", "--image", "debian-13", "--size", "s-1vcpu-1gb", "--vpc", "private")
	srv := f.list("mc2")[0]
	if srv["vpc_id"] != "vpc-1" || srv["region"] != "dhaka-2" {
		t.Fatalf("created %v", srv)
	}
}
