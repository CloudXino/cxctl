package cli

import (
	"strings"
	"testing"
)

func TestDatabaseLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	f.put("mc2", map[string]any{"id": "srv-a", "name": "web-1", "status": "running"})
	if r := run(t, f, "", "database", "create", "--name", "shop", "--size", "db-1", "--trusted-source", "bogus:x"); r.code == 0 || !strings.Contains(r.err, "server:NAME") {
		t.Fatalf("%+v", r)
	}
	out := mustRun(t, f, "database", "create", "--name", "shop", "--size", "db-2vcpu-4gb", "--trusted-source", "server:web-1", "--wait")
	contains(t, out, "shop", "available", "vps:srv-a")

	contains(t, mustRun(t, f, "db", "credentials", "shop"), "10.0.0.9", "mysql://app:pw@")
	contains(t, mustRun(t, f, "db", "user", "create", "shop", "report", "--access", "readonly"), "report", "generated")
	contains(t, mustRun(t, f, "db", "user", "list", "shop"), "report", "readonly")
	mustRun(t, f, "db", "user", "delete", "shop", "report", "--yes")

	mustRun(t, f, "db", "update", "shop", "--tag", "prod")
	contains(t, mustRun(t, f, "db", "backup", "list", "shop"), "nightly", "daily", "1.0 GB")
	out = mustRun(t, f, "db", "backup", "restore", "shop", "nightly", "--name", "shop-copy")
	contains(t, out, "shop-copy", "vps:srv-a")
	if got := f.requests("POST /v1/mrds/backups/bk1/restore"); len(got) != 1 {
		t.Fatalf("restore requests %v", f.log)
	}
	mustRun(t, f, "db", "delete", "shop-copy", "--yes")
}

func TestBucketsAndRegistries(t *testing.T) {
	f := newFakeAPI(t)
	contains(t, mustRun(t, f, "bucket", "create", "acme-assets"), "acme-assets", "private")
	contains(t, mustRun(t, f, "bucket", "access", "acme-assets", "public"), "public")
	contains(t, mustRun(t, f, "bucket", "credentials"), "AK1", "SK1")
	contains(t, mustRun(t, f, "bucket", "credentials", "--rotate", "--yes"), "AK2")
	mustRun(t, f, "bucket", "delete", "acme-assets", "--yes")
	if len(f.list("ms3")) != 0 {
		t.Fatal("bucket not deleted")
	}

	contains(t, mustRun(t, f, "registry", "create", "my-hub", "--wait"), "registry.example.com/my-hub", "active")
	contains(t, mustRun(t, f, "registry", "repository", "list", "my-hub"), "web", "2")
	contains(t, mustRun(t, f, "registry", "repository", "images", "my-hub", "web"), "sha256:abc", "v1")
	mustRun(t, f, "registry", "repository", "delete", "my-hub", "web", "--digest", "sha256:abc", "--yes")
	if got := f.requests("QUERY "); got[len(got)-1] != "QUERY digest=sha256%3Aabc&repository=web" {
		t.Fatalf("queries %v", got)
	}
	mustRun(t, f, "registry", "delete", "my-hub", "--yes")
}
