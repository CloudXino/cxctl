package cli

import "testing"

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
