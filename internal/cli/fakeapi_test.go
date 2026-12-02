package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI is an in-memory CloudXino API with just enough behaviour for the CLI: resources by kind,
// servers that finish creating / deleting on the second look, and a log of the requests made.
type fakeAPI struct {
	mu      sync.Mutex
	seq     int
	store   map[string]map[string]map[string]any // kind -> id -> object
	order   map[string][]string                  // kind -> ids in creation order
	polls   map[string]int
	log     []string // "METHOD /path"
	srv     *httptest.Server
	token   string // the key requests must carry
	ripsOff bool
	mcs     *fakeMCS // container hosts (fake_containers_test.go)
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{store: map[string]map[string]map[string]any{}, order: map[string][]string{}, polls: map[string]int{}, token: "cxk_test", mcs: newFakeMCS()}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	t.Setenv("CLOUDXINO_TOKEN", "")
	t.Setenv("CLOUDXINO_API_URL", "")
	t.Setenv("CXCTL_CONFIG", t.TempDir()+"/config.json")
	old := defaultWaitInterval
	defaultWaitInterval = time.Millisecond
	t.Cleanup(func() { defaultWaitInterval = old })
	f.put("projects", map[string]any{"id": "p1", "name": "Default", "is_default": true})
	f.put("projects", map[string]any{"id": "p2", "name": "Staging", "is_default": false})
	return f
}

func (f *fakeAPI) url() string { return f.srv.URL + "/api" }

func (f *fakeAPI) put(kind string, obj map[string]any) map[string]any {
	if f.store[kind] == nil {
		f.store[kind] = map[string]map[string]any{}
	}
	id, _ := obj["id"].(string)
	if id == "" {
		f.seq++
		id = fmt.Sprintf("%s-%d", strings.TrimSuffix(kind, "s"), f.seq)
		obj["id"] = id
	}
	if _, ok := f.store[kind][id]; !ok {
		f.order[kind] = append(f.order[kind], id)
	}
	f.store[kind][id] = obj
	return obj
}

func (f *fakeAPI) list(kind string) []map[string]any {
	out := []map[string]any{}
	for _, id := range f.order[kind] {
		if o, ok := f.store[kind][id]; ok {
			out = append(out, o)
		}
	}
	return out
}

func (f *fakeAPI) requests(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, l := range f.log {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func notFound(w http.ResponseWriter) {
	reply(w, 404, map[string]any{"detail": "Not found", "code": "not_found"})
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api"))
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		reply(w, 401, map[string]any{"detail": "Invalid API key", "code": "unauthorized"})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	switch {
	case p[0] == "users" && p[1] == "me":
		reply(w, 200, map[string]any{"id": "u1", "email": "dev@example.com", "name": "Dev",
			"organization": map[string]any{"id": "o1", "name": "Acme", "role": "owner"},
			"api_key":      map[string]any{"name": "ci", "key_prefix": "cxk_ab12", "role": "developer", "role_label": "Developer"}})
	case p[0] == "mc2" && len(p) == 3 && p[1] == "options":
		f.options(w, p[2])
	case p[0] == "mc2":
		f.servers(w, r, p, body)
	case p[0] == "dns":
		f.dns(w, r, p[1:], body)
	case p[0] == "load-balancers" && len(p) >= 3 && p[2] == "targets":
		lb := f.store["load-balancers"][p[1]]
		ids := lb["target_ids"].([]any)
		if r.Method == "POST" {
			ids = append(ids, body["server_id"])
		} else {
			kept := []any{}
			for _, id := range ids {
				if id != p[3] {
					kept = append(kept, id)
				}
			}
			ids = kept
		}
		lb["target_ids"] = ids
		reply(w, 200, lb)
	case p[0] == "clusters":
		f.clusters(w, r, p, body)
	case p[0] == "projects" && len(p) == 3 && p[2] == "set-default":
		for _, o := range f.store["projects"] {
			o["is_default"] = false
		}
		f.store["projects"][p[1]]["is_default"] = true
		reply(w, 200, f.store["projects"][p[1]])
	case p[0] == "api" && len(p) >= 2 && p[1] == "keys":
		f.apiKeys(w, r, p[2:], body)
	case p[0] == "mrds" && len(p) >= 3:
		f.mrdsExtra(w, r, p, body)
	case p[0] == "mrds" && len(p) == 2 && r.Method == "GET" && f.store["mrds"][p[1]]["status"] == "creating":
		f.store["mrds"][p[1]]["status"] = "available"
		reply(w, 200, f.store["mrds"][p[1]])
	case p[0] == "ms3" && len(p) == 3 && p[1] == "account":
		reply(w, 200, map[string]any{"endpoint": "https://s3.example.com", "region": "bd", "access_key": "AK1", "secret_key": "SK1"})
	case p[0] == "ms3" && len(p) == 4 && p[3] == "rotate":
		reply(w, 200, map[string]any{"endpoint": "https://s3.example.com", "region": "bd", "access_key": "AK2", "secret_key": "SK2"})
	case p[0] == "ms3" && len(p) == 3 && p[2] == "access":
		f.store["ms3"][p[1]]["public_access"] = body["public_access"]
		reply(w, 200, map[string]any{"message": "ok"})
	case p[0] == "registries" && len(p) == 3:
		f.log = append(f.log, "QUERY "+r.URL.RawQuery)
		reply(w, 200, []any{map[string]any{"name": "web", "artifact_count": 2, "digest": "sha256:abc", "tags": []any{"v1"}}})
	case p[0] == "reserved-ips":
		f.reservedIPs(w, r, p, body)
	case p[0] == "backups" && len(p) == 3 && p[2] == "restore":
		b := f.store["backups"][p[1]]
		f.store["mc2"][b["resource_id"].(string)]["status"] = "restoring"
		f.polls[b["resource_id"].(string)] = 0
		reply(w, 200, map[string]any{"message": "Restore started", "status": "restoring"})
	case p[0] == "mpvc" && len(p) == 3:
		v := f.store["mpvc"][p[1]]
		if p[2] == "attach" {
			v["status"], v["mc2_instance_id"] = "bound", body["resource_id"]
		} else {
			v["status"], v["mc2_instance_id"] = "available", nil
		}
		reply(w, 200, map[string]any{"message": "started"})
	case p[0] == "container-hosts":
		f.containerHosts(w, r, p, body)
	default:
		f.crud(w, r, p[0], p[1:], body)
	}
}

// reservedIPs: f.ripsOff makes every create answer 503 unavailable, as when no address is free.
func (f *fakeAPI) reservedIPs(w http.ResponseWriter, r *http.Request, p []string, body map[string]any) {
	point := func(rip map[string]any, serverID any) {
		srv := f.store["mc2"][serverID.(string)]
		rip["server_id"], rip["target_id"], rip["target_type"], rip["assigned_to"], rip["status"] = serverID, serverID, "mc2", srv["name"], "assigned"
	}
	switch {
	case len(p) == 1 && r.Method == "GET":
		out := []map[string]any{}
		for _, rip := range f.list("reserved-ips") {
			if a := r.URL.Query().Get("ip_address"); a == "" || rip["ip_address"] == a {
				out = append(out, rip)
			}
		}
		reply(w, 200, out)
	case len(p) == 1 && r.Method == "POST":
		if f.ripsOff {
			reply(w, 503, map[string]any{"detail": "Reserved IPs are not available right now", "code": "unavailable"})
			return
		}
		region, _ := body["region"].(string)
		if region == "" {
			region = "dhaka-1"
		}
		rip := f.put("reserved-ips", map[string]any{"ip_address": fmt.Sprintf("198.51.100.%d", f.seq+1), "region": region,
			"project_id": body["project_id"], "status": "available"})
		if body["server_id"] != nil {
			point(rip, body["server_id"])
		}
		reply(w, 201, rip)
	case len(p) == 3 && p[2] == "assign":
		rip := f.store["reserved-ips"][p[1]]
		switch {
		case body["load_balancer_id"] != nil:
			id := body["load_balancer_id"]
			rip["server_id"], rip["load_balancer_id"], rip["target_id"], rip["target_type"], rip["status"] = nil, id, id, "load_balancer", "assigned"
			rip["assigned_to"] = f.store["load-balancers"][id.(string)]["name"]
		case body["cks_load_balancer_id"] != nil:
			id := body["cks_load_balancer_id"]
			rip["server_id"], rip["cks_load_balancer_id"], rip["target_id"], rip["target_type"], rip["status"] = nil, id, id, "cks_lb", "assigned"
			rip["assigned_to"] = "prod: traefik/traefik"
		default:
			point(rip, body["server_id"])
		}
		reply(w, 200, rip)
	case len(p) == 3 && p[2] == "unassign":
		rip := f.store["reserved-ips"][p[1]]
		rip["server_id"], rip["target_id"], rip["target_type"], rip["assigned_to"], rip["status"] = nil, nil, nil, nil, "available"
		reply(w, 200, rip)
	default:
		f.crud(w, r, p[0], p[1:], body)
	}
}

// crud is list / get / create / patch / delete for a plain kind.
func (f *fakeAPI) crud(w http.ResponseWriter, r *http.Request, kind string, rest []string, body map[string]any) {
	if len(rest) == 0 {
		switch r.Method {
		case "GET":
			reply(w, 200, f.list(kind))
		case "POST":
			obj := map[string]any{}
			for k, v := range body {
				obj[k] = v
			}
			switch kind {
			case "ssh-keys":
				obj["fingerprint"] = "SHA256:" + strings.Fields(body["public_key"].(string))[1][:6]
			case "firewalls":
				obj["status"], obj["server_count"] = "active", 0
			case "mpvc":
				obj["status"] = "available"
				if obj["mc2_instance_id"] != nil {
					obj["status"] = "bound"
				}
			case "mrds":
				obj["status"], obj["engine"], obj["version"], obj["plan"], obj["region"] = "creating", "mysql", "8.4", "single", "dhaka-1"
			case "ms3":
				obj["status"], obj["region"], obj["public_access"] = "active", "dhaka-1", body["public_access"] == true
			case "registries":
				obj["status"], obj["region"], obj["endpoint"] = "active", "dhaka-1", "registry.example.com/"+body["name"].(string)
			case "vpcs":
				obj["status"], obj["member_count"], obj["firewall_allow"] = "active", 0, true
				if obj["region"] == nil {
					obj["region"] = "dhaka-1"
				}
				if obj["ip_range"] == nil {
					obj["ip_range"] = "10.10.0.0/20"
				}
			case "load-balancers":
				obj["status"], obj["ip_address"], obj["region"] = "creating", "203.0.113.50", "dhaka-1"
				if obj["target_ids"] == nil {
					obj["target_ids"] = []any{}
				}
			}
			reply(w, 201, f.put(kind, obj))
		}
		return
	}
	obj, ok := f.store[kind][rest[0]]
	if !ok {
		notFound(w)
		return
	}
	switch r.Method {
	case "GET":
		if kind == "load-balancers" {
			obj["status"] = "active"
		}
		reply(w, 200, obj)
	case "PATCH":
		for k, v := range body {
			obj[k] = v
		}
		reply(w, 200, obj)
	case "DELETE":
		delete(f.store[kind], rest[0])
		w.WriteHeader(204)
	}
}

func (f *fakeAPI) options(w http.ResponseWriter, what string) {
	switch what {
	case "sizes":
		reply(w, 200, []map[string]any{{"slug": "s-1vcpu-1gb", "name": "1 vCPU, 1 GB RAM", "cpu": 1, "memory": 1, "disk": 25,
			"price_per_hour": 0.5, "price_per_month": 360, "public_price_per_hour": 0.8, "public_price_per_month": 576}})
	case "regions":
		reply(w, 200, []map[string]any{{"id": "dhaka-1", "name": "dhaka-1", "display_name": "Dhaka 1", "location": "Dhaka"}})
	case "images":
		reply(w, 200, []map[string]any{{"id": "debian-13", "name": "Debian 13", "login_user": "root"}})
	default:
		notFound(w)
	}
}

func (f *fakeAPI) servers(w http.ResponseWriter, r *http.Request, p []string, body map[string]any) {
	if len(p) == 1 && r.Method == "POST" {
		if body["size"] == "nope" {
			reply(w, 422, map[string]any{"detail": "Unknown size 'nope'", "code": "validation_error"})
			return
		}
		obj := map[string]any{"status": "creating", "region": "dhaka-1", "project_id": "p1", "progress": map[string]any{"percent": 10}}
		for k, v := range body {
			obj[k] = v
		}
		reply(w, 201, f.put("mc2", obj))
		return
	}
	if len(p) == 1 {
		f.crud(w, r, "mc2", nil, body)
		return
	}
	s, ok := f.store["mc2"][p[1]]
	if !ok {
		notFound(w)
		return
	}
	if len(p) == 3 {
		switch p[2] {
		case "ssh-key":
			w.Write([]byte("-----BEGIN OPENSSH PRIVATE KEY-----\nfake\n-----END OPENSSH PRIVATE KEY-----\n"))
		case "power-off":
			s["status"] = "stopped"
			reply(w, 200, map[string]any{"message": "Powering off", "status": "stopping"})
		case "power-on", "reboot":
			s["status"] = "running"
			reply(w, 200, map[string]any{"message": "OK", "status": "starting"})
		case "vpc":
			if old, _ := s["vpc_id"].(string); old != "" {
				f.store["vpcs"][old]["member_count"] = f.store["vpcs"][old]["member_count"].(int) - 1
			}
			s["vpc_id"] = body["vpc_id"]
			if id, _ := body["vpc_id"].(string); id != "" {
				f.store["vpcs"][id]["member_count"] = f.store["vpcs"][id]["member_count"].(int) + 1
			}
			reply(w, 202, map[string]any{"to": body["vpc_id"], "error": nil, "reboot_needed": false, "pending": true})
		case "rebuild":
			s["status"], s["image"] = "rebuilding", body["image"]
			f.polls[p[1]] = 0
			reply(w, 200, map[string]any{"message": "Rebuild started", "status": "rebuilding"})
		case "snapshot":
			reply(w, 200, f.put("backups", map[string]any{"name": body["name"], "type": "mc2", "kind": "manual",
				"resource_id": p[1], "resource_name": s["name"], "status": "completed", "restorable": true, "size_bytes": 2 << 30}))
		case "backup-policy":
			s["backup_policy"] = body
			reply(w, 200, map[string]any{"daily": body["daily"], "keep_days": 7, "hour_utc": 20, "max_keep_days": 30})
		case "login-method":
			s["login_method"] = body["login_method"]
			reply(w, 200, map[string]any{"message": "ok"})
		case "resize":
			s["status"], s["size"] = "resizing", body["size"]
			f.polls[p[1]] = 0
			reply(w, 200, map[string]any{"message": "Resize started", "status": "resizing"})
		}
		return
	}
	switch r.Method {
	case "GET":
		f.polls[p[1]]++
		if f.polls[p[1]] >= 2 {
			switch s["status"] {
			case "creating", "resizing", "rebuilding", "restoring":
				s["status"], s["ip_address"], s["progress"] = "running", "203.0.113.20", nil
			case "deleting":
				delete(f.store["mc2"], p[1])
				notFound(w)
				return
			}
		}
		reply(w, 200, s)
	case "DELETE":
		s["status"] = "deleting"
		f.polls[p[1]] = 0
		reply(w, 200, map[string]any{"message": "deletion started"})
	default:
		f.crud(w, r, "mc2", p[1:], body)
	}
}

func (f *fakeAPI) dns(w http.ResponseWriter, r *http.Request, p []string, body map[string]any) {
	// p: zones[/id[/records[/rid]|/export|/import]]
	if len(p) == 1 {
		if r.Method == "POST" {
			z := f.put("zones", map[string]any{"name": body["name"], "status": "pending", "nameservers": []string{"ns1.example.net", "ns2.example.net"}})
			reply(w, 201, z)
			return
		}
		reply(w, 200, f.list("zones"))
		return
	}
	z, ok := f.store["zones"][p[1]]
	if !ok {
		notFound(w)
		return
	}
	view := func(rec map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range z {
			out[k] = v
		}
		recs := []map[string]any{}
		for _, rr := range f.list("records") {
			if rr["zone_id"] == z["id"] {
				recs = append(recs, rr)
			}
		}
		out["records"], out["record_count"] = recs, len(recs)
		if rec != nil {
			out["record"] = rec
		}
		return out
	}
	if len(p) == 2 {
		if r.Method == "DELETE" {
			delete(f.store["zones"], p[1])
			w.WriteHeader(204)
			return
		}
		reply(w, 200, view(nil))
		return
	}
	switch p[2] {
	case "export":
		w.Write([]byte("$ORIGIN " + z["name"].(string) + ".\n"))
		return
	case "import":
		f.put("records", map[string]any{"zone_id": z["id"], "name": "imported", "type": "TXT", "content": body["text"], "ttl": 3600})
		reply(w, 200, map[string]any{"message": "imported"})
		return
	}
	if len(p) == 3 && r.Method == "POST" {
		rec := map[string]any{"zone_id": z["id"]}
		for k, v := range body {
			rec[k] = v
		}
		if rec["ttl"] == nil {
			rec["ttl"] = 3600
		}
		rec["fqdn"] = strings.TrimPrefix(rec["name"].(string)+".", "@.") + z["name"].(string)
		reply(w, 201, view(f.put("records", rec)))
		return
	}
	rec, ok := f.store["records"][p[3]]
	if !ok {
		notFound(w)
		return
	}
	switch r.Method {
	case "PATCH":
		for k, v := range body {
			rec[k] = v
		}
		reply(w, 200, view(rec))
	case "DELETE":
		delete(f.store["records"], p[3])
		reply(w, 200, view(nil))
	default:
		reply(w, 200, rec)
	}
}

// clusters: create and pool changes finish on the next GET of the cluster.
func (f *fakeAPI) clusters(w http.ResponseWriter, r *http.Request, p []string, body map[string]any) {
	pools := func(cid string) []map[string]any {
		out := []map[string]any{}
		for _, np := range f.list("nodepools") {
			if np["cluster_id"] == cid {
				out = append(out, np)
			}
		}
		return out
	}
	if len(p) == 1 {
		if r.Method == "POST" {
			cl := f.put("clusters", map[string]any{"name": body["name"], "status": "pending", "region": "dhaka-1",
				"kubernetes_version": "1.36.5", "project_id": "p1", "tags": []any{}, "vpc_id": body["vpc_id"]})
			count := 2
			if c, ok := body["node_count"].(float64); ok {
				count = int(c)
			}
			f.put("nodepools", map[string]any{"cluster_id": cl["id"], "name": "default", "size_slug": body["node_size"], "count": count, "status": "ready"})
			reply(w, 201, cl)
			return
		}
		out := []map[string]any{}
		for _, cl := range f.list("clusters") {
			short := []map[string]any{}
			for _, np := range pools(cl["id"].(string)) {
				short = append(short, map[string]any{"id": np["id"], "name": np["name"], "count": np["count"], "status": np["status"]})
			}
			view := map[string]any{"node_pools": short}
			for k, v := range cl {
				view[k] = v
			}
			out = append(out, view)
		}
		reply(w, 200, out)
		return
	}
	cl, ok := f.store["clusters"][p[1]]
	if !ok {
		notFound(w)
		return
	}
	switch {
	case len(p) == 2 && r.Method == "GET":
		switch cl["status"] {
		case "pending", "updating":
			cl["status"], cl["api_endpoint"] = "active", "https://k8s.example.com:6443"
		case "deleting":
			delete(f.store["clusters"], p[1])
			notFound(w)
			return
		}
		reply(w, 200, cl)
	case len(p) == 2 && r.Method == "DELETE":
		cl["status"] = "deleting"
		reply(w, 200, map[string]any{"message": "deleting"})
	case len(p) == 3 && p[2] == "settings":
		for k, v := range body {
			cl[k] = v
		}
		reply(w, 200, cl)
	case len(p) == 3 && p[2] == "kubeconfig":
		w.Write([]byte("apiVersion: v1\nkind: Config\n"))
	case len(p) == 3 && p[2] == "nodepools" && r.Method == "GET":
		reply(w, 200, pools(p[1]))
	case len(p) == 3 && p[2] == "nodepools":
		np := map[string]any{"cluster_id": p[1], "status": "provisioning", "size_slug": body["node_size"]}
		for k, v := range body {
			np[k] = v
		}
		cl["status"] = "updating"
		reply(w, 201, f.put("nodepools", np))
	case len(p) == 4 && r.Method == "PATCH":
		np := f.store["nodepools"][p[3]]
		for k, v := range body {
			np[k] = v
		}
		if a, ok := body["autoscaling"].(map[string]any); ok {
			np["auto_scaling"], np["min_count"], np["max_count"] = a["enabled"], a["min"], a["max"]
		}
		cl["status"] = "updating"
		reply(w, 200, np)
	case len(p) == 4 && r.Method == "DELETE":
		delete(f.store["nodepools"], p[3])
		w.WriteHeader(204)
	}
}

func (f *fakeAPI) mrdsExtra(w http.ResponseWriter, r *http.Request, p []string, body map[string]any) {
	d := f.store["mrds"][p[1]]
	switch p[2] {
	case "settings":
		for k, v := range body {
			d[k] = v
		}
		reply(w, 200, d)
	case "credentials":
		reply(w, 200, map[string]any{"host": "10.0.0.9", "port": 3306, "username": "app", "password": "pw", "uri": "mysql://app:pw@10.0.0.9:3306/app"})
	case "users":
		if r.Method == "GET" {
			reply(w, 200, map[string]any{"users": f.list("dbusers")})
			return
		}
		if len(p) == 4 {
			delete(f.store["dbusers"], p[3])
			reply(w, 200, map[string]any{"message": "deleted"})
			return
		}
		f.put("dbusers", map[string]any{"id": body["username"], "username": body["username"], "host": "%", "access": body["access"]})
		reply(w, 200, map[string]any{"username": body["username"], "password": "generated"})
	case "backups":
		if r.Method == "GET" {
			reply(w, 200, map[string]any{"backups": []any{map[string]any{"id": "bk1", "name": "nightly", "kind": "daily", "status": "completed", "size_bytes": 1 << 30}}})
			return
		}
		reply(w, 202, map[string]any{"id": "bk2", "name": body["name"], "status": "creating"})
	default: // /mrds/backups/{id}/restore
		reply(w, 201, f.put("mrds", map[string]any{"name": body["name"], "status": "available", "trusted_sources": body["trusted_sources"]}))
	}
}

func (f *fakeAPI) apiKeys(w http.ResponseWriter, r *http.Request, p []string, body map[string]any) {
	switch {
	case len(p) == 0 && r.Method == "GET":
		reply(w, 200, f.list("keys"))
	case len(p) == 0:
		f.seq++
		k := f.put("keys", map[string]any{"name": body["name"], "role": body["role"], "key_prefix": "cxk_new", "mine": true})
		reply(w, 201, map[string]any{"id": k["id"], "name": k["name"], "role": k["role"], "key": fmt.Sprintf("cxk_secret%d", f.seq)})
	case len(p) == 2 && p[1] == "regenerate":
		k := f.store["keys"][p[0]]
		reply(w, 200, map[string]any{"id": k["id"], "name": k["name"], "role": k["role"], "key": "cxk_regenerated"})
	case r.Method == "DELETE":
		delete(f.store["keys"], p[0])
		reply(w, 200, map[string]any{"message": "API key deleted"})
	default:
		notFound(w)
	}
}
