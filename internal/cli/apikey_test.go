package cli

import (
	"strings"
	"testing"
)

func TestProjectLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	contains(t, mustRun(t, f, "project", "create", "--name", "QA", "--description", "test servers"), "QA", "test servers")
	var id string
	for _, p := range f.list("projects") {
		if p["name"] == "QA" {
			id = p["id"].(string)
		}
	}
	if id == "" {
		t.Fatal("project not created")
	}
	mustRun(t, f, "project", "update", "QA", "--name", "Testing")
	if f.store["projects"][id]["name"] != "Testing" {
		t.Fatalf("not renamed: %v", f.store["projects"][id])
	}
	contains(t, mustRun(t, f, "project", "set-default", "Staging"), "Default", "yes")
	if f.store["projects"]["p2"]["is_default"] != true || f.store["projects"]["p1"]["is_default"] != false {
		t.Fatal("default not moved")
	}
	mustRun(t, f, "project", "delete", "Testing", "--yes")
	if _, ok := f.store["projects"][id]; ok {
		t.Fatal("project not deleted")
	}
}

func TestAPIKeyLifecycle(t *testing.T) {
	f := newFakeAPI(t)
	r := run(t, f, "", "api-key", "create", "--name", "ci", "--role", "developer", "-o", "id")
	if r.code != 0 || !strings.HasPrefix(strings.TrimSpace(r.out), "cxk_secret") || !strings.Contains(r.err, "Save this key now") {
		t.Fatalf("create: %+v", r)
	}
	contains(t, mustRun(t, f, "api-key", "list"), "ci", "developer", "cxk_new")
	contains(t, mustRun(t, f, "api-key", "regenerate", "ci", "--yes"), "cxk_regenerated")
	mustRun(t, f, "api-key", "delete", "ci", "--yes")
	if len(f.list("keys")) != 0 {
		t.Fatal("key not revoked")
	}
	if got := f.requests("POST /v1/api/keys"); len(got) != 2 {
		t.Fatalf("requests: %v", got)
	}
}
