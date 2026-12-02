package cli

import (
	"strings"
	"testing"
)

func TestServerRebuildSnapshotRestore(t *testing.T) {
	f := newFakeAPI(t)
	f.put("mc2", map[string]any{"id": "srv-a", "name": "web-1", "status": "running", "region": "dhaka-1", "image": "debian-13"})
	f.put("ssh-keys", map[string]any{"id": "k1", "name": "laptop", "fingerprint": "SHA256:abc"})

	if r := run(t, f, "", "server", "rebuild", "web-1", "--yes"); r.code == 0 || !strings.Contains(r.err, "--image is required") {
		t.Fatalf("%+v", r)
	}
	out := mustRun(t, f, "server", "rebuild", "web-1", "--image", "ubuntu-24.04", "--ssh-key", "laptop", "--yes", "--wait")
	contains(t, out, "ubuntu-24.04", "running")

	out = mustRun(t, f, "server", "snapshot", "web-1", "--name", "before-upgrade", "--wait")
	contains(t, out, "before-upgrade", "completed", "2.0 GB")
	contains(t, mustRun(t, f, "backup", "list", "--server", "web-1"), "before-upgrade", "manual")

	contains(t, mustRun(t, f, "backup", "restore", "before-upgrade", "--yes", "--wait"), "web-1", "running")
	if got := f.requests("POST /v1/backups/"); len(got) != 1 || !strings.HasSuffix(got[0], "/restore") {
		t.Fatalf("restore requests %v", got)
	}
	mustRun(t, f, "backup", "delete", "before-upgrade", "--yes")
	if len(f.list("backups")) != 0 {
		t.Fatal("backup not deleted")
	}
}

func TestServerBackupPolicyAndLoginMethod(t *testing.T) {
	f := newFakeAPI(t)
	srv := f.put("mc2", map[string]any{"id": "srv-a", "name": "web-1", "status": "running"})
	if r := run(t, f, "", "server", "backup-policy", "web-1"); r.code == 0 {
		t.Fatalf("missing --daily accepted: %+v", r)
	}
	contains(t, mustRun(t, f, "server", "backup-policy", "web-1", "--daily", "--keep-days", "14"), "true")
	if pol := srv["backup_policy"].(map[string]any); pol["daily"] != true || pol["keep_days"] != float64(14) {
		t.Fatalf("policy %v", pol)
	}

	if r := run(t, f, "", "server", "login-method", "web-1", "password"); r.code == 0 || !strings.Contains(r.err, "--password-stdin") {
		t.Fatalf("%+v", r)
	}
	if r := run(t, f, "Secret-Pass-123\n", "server", "login-method", "web-1", "password", "--password-stdin"); r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if srv["login_method"] != "password" {
		t.Fatalf("login %v", srv["login_method"])
	}
}

func TestVolumeLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	f.put("mc2", map[string]any{"id": "srv-a", "name": "db-1", "status": "running", "region": "dhaka-1"})
	contains(t, mustRun(t, f, "volume", "create", "--name", "data", "--size", "50", "--wait"), "data", "50 GB", "available")
	v := f.list("mpvc")[0]
	if v["size"] != float64(50<<30) {
		t.Fatalf("size %v", v["size"])
	}
	contains(t, mustRun(t, f, "volume", "attach", "data", "db-1", "--wait"), "bound", "srv-a")
	contains(t, mustRun(t, f, "volume", "list"), "SIZE", "data", "50 GB")
	contains(t, mustRun(t, f, "volume", "detach", "data", "--wait"), "available")
	mustRun(t, f, "volume", "delete", "data", "--yes")
	if len(f.list("mpvc")) != 0 {
		t.Fatal("volume not deleted")
	}
}
