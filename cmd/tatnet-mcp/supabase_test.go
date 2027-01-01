package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tatnet-ru/tatnet-mcp/internal/config"
)

const databaseID = "1419b1ae-0aa4-436a-9769-c8fb13d9d770"

func databaseConnect(t *testing.T, endpoint, token string) (*mcp.ClientSession, error) {
	t.Helper()
	return mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: endpoint + "/supabase/mcp", HTTPClient: &http.Client{Transport: bearer{token}}}, nil)
}

func TestSupabaseOAuthMetadataAndAudienceSeparation(t *testing.T) {
	_, hydra, srv := setupOAuth(t)
	req, _ := http.NewRequest("GET", srv.URL+"/.well-known/oauth-protected-resource/supabase/mcp", nil)
	req.Host = "mcp.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	json.NewDecoder(resp.Body).Decode(&meta)
	resp.Body.Close()
	if meta["resource"] != publicURL+"/supabase/mcp" {
		t.Fatalf("wrong resource: %v", meta)
	}
	// Verify both directions; also after a successful request populated the cache.
	appToken := hydra.token(t, nil)
	dbToken := hydra.token(t, func(c jwt.MapClaims) { c["aud"] = []string{publicURL + "/supabase/mcp"} })
	app, err := connect(t, srv.URL, appToken)
	if err != nil {
		t.Fatal(err)
	}
	app.Close()
	if session, err := databaseConnect(t, srv.URL, appToken); err == nil {
		session.Close()
		t.Fatal("app audience accepted for database endpoint")
	}
	db, err := databaseConnect(t, srv.URL, dbToken)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if session, err := connect(t, srv.URL, dbToken); err == nil {
		session.Close()
		t.Fatal("database audience accepted for app endpoint")
	}
	if session, err := databaseConnect(t, srv.URL, ""); err == nil {
		session.Close()
		t.Fatal("unauthenticated connection accepted")
	}
}

func TestSupabaseToolsForwardGrantAndDoNotRetrySQL(t *testing.T) {
	hydra := newFakeHydra(t)
	var sqlCalls, deployCalls atomic.Int32
	var catalogSQL atomic.Value
	var deny, sqlError atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-TatNet-Grant") != liveGrant || r.Header.Get("X-TatNet-Internal-Secret") != internalSecret {
			t.Error("OAuth token leaked or grant headers missing")
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/account" {
			io.WriteString(w, `{"account_id":"a1","key_id":"k1"}`)
			return
		}
		if deny.Load() {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":{"message":"grant revoked or SQL denied"}}`)
			return
		}
		if r.URL.Path == "/supabase" && r.Method == "POST" {
			var b map[string]any
			if json.NewDecoder(r.Body).Decode(&b) != nil || b["confirm_cost_id"] != databaseID || b["name"] != "sample" || b["organization_id"] != databaseID {
				t.Error("wrong purchase", b)
			}
			io.WriteString(w, `{"id":"`+databaseID+`","name":"sample","status":"provisioning","read_only":false}`)
			return
		}
		if r.URL.Path == "/supabase" {
			io.WriteString(w, `{"data":[{"id":"`+databaseID+`","name":"DB","status":"active","read_only":false}],"limit":50,"offset":0,"count":1}`)
			return
		}
		switch r.URL.Path {
		case "/supabase/feedback", "/supabase/feedback/delete":
			var body map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("expected JSON POST")
				return
			}
			if r.URL.Path == "/supabase/feedback" {
				if body["feedback"] == "general" {
					if body["project_id"] != nil {
						t.Error("unexpected project")
					}
				} else if body["feedback"] != strings.Repeat("Ф", 1000) || body["project_id"] != databaseID {
					t.Error("unexpected submission")
				}
				io.WriteString(w, `{"delete_token":"`+databaseID+`"}`)
			} else {
				if body["delete_token"] != databaseID || body["project_id"] != databaseID {
					t.Error("wrong receipt or project")
				}
				io.WriteString(w, `{"deleted":true}`)
			}
			return
		case "/supabase/account":
			io.WriteString(w, `{"id":"`+databaseID+`","name":"org"}`)
			return
		case "/supabase/cost":
			if r.URL.Query().Get("tier") != "pro" {
				t.Error("missing tier")
			}
			io.WriteString(w, `{"organization_id":"`+databaseID+`","tier":"pro","monthly_rub":"1490","hourly_rub":"2.04"}`)
			return
		case "/supabase/confirm-cost":
			var b map[string]any
			if json.NewDecoder(r.Body).Decode(&b) != nil || b["monthly_rub"] != "1490" || b["confirmed"] != true || b["organization_id"] != databaseID {
				t.Error("wrong confirmation", b)
			}
			io.WriteString(w, `{"confirm_cost_id":"`+databaseID+`","expires_at":"2026-12-29T11:00:00Z"}`)
			return
		case "/supabase/" + databaseID + "/lifecycle/pause", "/supabase/" + databaseID + "/lifecycle/restore":
			if r.Method != "POST" {
				t.Error("lifecycle method")
			}
			io.WriteString(w, `{"id":"`+databaseID+`","name":"sample","status":"active","read_only":false}`)
			return
		case "/supabase/" + databaseID + "/studio":
			if r.Method != "POST" {
				t.Error("unexpected Studio method")
			}
			if r.URL.Query().Get("check_only") == "true" {
				io.WriteString(w, `{"status":"running","studio_url":"https://example.test","password":"hidden"}`)
			} else {
				io.WriteString(w, `{"status":"preparing","studio_url":null}`)
			}
			return
		case "/supabase/" + databaseID + "/functions/example/deploy":
			deployCalls.Add(1)
			var body map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body["entrypoint_path"] != "index.ts" || body["replace"] != false {
				t.Error("wrong deployment request")
			}
			if deployCalls.Load() > 1 {
				w.WriteHeader(503)
				return
			}
			io.WriteString(w, `{"build_id":"`+databaseID+`","slug":"example","status":"queued"}`)
			return
		case "/supabase/" + databaseID + "/functions/example/builds/" + databaseID:
			if r.Method != "GET" {
				t.Error("wrong build request")
			}
			io.WriteString(w, `{"build_id":"`+databaseID+`","slug":"example","status":"success"}`)
			return
		case "/supabase/" + databaseID + "/functions":
			if r.Method != "GET" || r.URL.Query().Get("limit") != "50" {
				t.Error("wrong list request")
			}
			io.WriteString(w, `{"data":[],"limit":50,"offset":0,"count":0}`)
			return
		case "/supabase/" + databaseID + "/functions/example":
			io.WriteString(w, `{"name":"example","slug":"example","runtime":"deno","status":"active","files":{"index.ts":"ok"},"verify_jwt":true}`)
			return
		case "/supabase/" + databaseID + "/logs":
			var window map[string]int
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&window) != nil || window["minutes"] != 60 || window["limit"] != 50 {
				t.Error("wrong log request")
			}
			io.WriteString(w, `[{"timestamp":1234,"severity":"WARNING","message":"example"}]`)
			return
		}
		if r.URL.Path == "/supabase/"+databaseID {
			io.WriteString(w, `{"id":"`+databaseID+`","url":"https://example.test","name":"project","status":"active","read_only":false,"dashboard_password":"hidden"}`)
			return
		}
		if r.URL.Path == "/supabase/"+databaseID+"/publishable-keys" {
			io.WriteString(w, `{"keys":["sb_publishable_example"]}`)
			return
		}
		if r.URL.Path == "/supabase/"+databaseID+"/sql" {
			sqlCalls.Add(1)
		}
		if sqlError.Load() {
			io.WriteString(w, `{"ok":false,"results":[],"error":{"message":"bad SQL","sqlstate":"42601","statement_index":0}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/sql") {
			w.WriteHeader(503)
			io.WriteString(w, `{"error":{"message":"timeout"}}`)
			return
		}
		if r.URL.Path != "/supabase/"+databaseID+"/query" {
			t.Error("unexpected path", r.URL.Path)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["timeout_ms"] == float64(30000) {
			if body["max_rows"] == float64(1000) && strings.Contains(body["sql"].(string), "pg_catalog.pg_type") {
				io.WriteString(w, `{"ok":true,"results":[{"rows":[["public","tasks","r","id","int8","f","f","t","t"]]}]}`)
				return
			}
			catalogSQL.Store(body["sql"])
			if body["max_rows"] != float64(12) || r.Method != "POST" {
				t.Error("catalog request", body)
			}
		} else if body["max_rows"] != float64(7) || body["timeout_ms"] != float64(1000) {
			t.Error("limits not forwarded", body)
		}
		io.WriteString(w, `{"ok":true,"results":[{"command_tag":"SELECT 1","rows_affected":1,"columns":["value"],"rows":[["untrusted data"]]}]}`)
	}))
	defer api.Close()
	srv := httptest.NewServer(Routes(config.Config{APIBaseURL: api.URL, PublicURL: publicURL, OIDCIssuer: hydra.srv.URL,
		OIDCJWKSURL: hydra.srv.URL + "/jwks", InternalSecret: internalSecret}, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer srv.Close()
	token := hydra.token(t, func(c jwt.MapClaims) { c["aud"] = []string{publicURL + "/supabase/mcp"} })
	testScopedConnection(t, srv.URL, token)
	s, err := databaseConnect(t, srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	list, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := map[string]string{
		"list_schemas": "pg_namespace", "list_tables": "column_details", "list_functions": "pg_proc",
		"list_extensions": "pg_available_extensions", "list_migrations": "supabase_migrations.schema_migrations",
		"list_storage_buckets": "storage.buckets", "list_policies": "pg_policies", "get_advisors": "rls_disabled",
	}
	if len(list.Tools) != 40+len(catalog) {
		t.Fatalf("unexpected set of database tools: %v", list.Tools)
	}
	for _, tool := range list.Tools {
		switch tool.Name {
		case "delete_feedback", "create_branch", "delete_branch", "merge_branch", "reset_branch", "rebase_branch", "delete_notebook", "apply_migration", "create_project", "pause_project", "restore_project", "update_storage_config":
			if tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
				t.Fatal(tool.Name)
			}
			continue
		case "submit_feedback", "create_notebook", "open_studio", "create_edge_function_secret", "confirm_cost":
			if tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
				t.Fatal("incorrect Studio annotations")
			}
			continue
		}
		if tool.Name != "execute_sql" && tool.Name != "deploy_edge_function" && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
			t.Fatal("missing read-only hint", tool.Name)
		}
		if (tool.Name == "execute_sql" || tool.Name == "deploy_edge_function") && (tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint || tool.Annotations.IdempotentHint) {
			t.Fatal("unsafe SQL annotations")
		}
	}
	for name, args := range map[string]map[string]any{
		"list_organizations": {}, "get_organization": {"organization_id": databaseID},
		"get_cost":       {"tier": "pro"},
		"confirm_cost":   {"organization_id": databaseID, "tier": "pro", "name": "sample", "monthly_rub": "1490", "confirmed": true},
		"create_project": {"organization_id": databaseID, "tier": "pro", "name": "sample", "confirm_cost_id": databaseID},
		"pause_project":  {"database_id": databaseID, "confirmed": true}, "restore_project": {"database_id": databaseID, "confirmed": true},
		"get_issues": {"database_id": databaseID, "limit": 12}, "get_storage_config": {"database_id": databaseID, "limit": 12},
		"query_logs":                  {"database_id": databaseID, "sql": "SELECT severity, count(*) FROM postgres_logs GROUP BY severity"},
		"create_edge_function_secret": {"database_id": databaseID, "check_only": true, "name": "MY_SECRET"},
	} {
		out, msg, bad := call(t, s, name, args)
		if bad || len(out) == 0 || strings.Contains(msg, "hidden") {
			t.Fatal(name, msg)
		}
		if name == "create_edge_function_secret" && out["entry_url"] != "https://example.test/project/default/functions/secrets" {
			t.Fatal(out)
		}
		if name == "query_logs" && out["by_severity"] == nil {
			t.Fatal(out)
		}
	}
	studioArgs := map[string]any{"database_id": databaseID}
	if out, msg, bad := call(t, s, "open_studio", studioArgs); bad || out["status"] != "preparing" || len(out) != 1 {
		t.Fatal(out, msg)
	}
	studioArgs["check_only"] = true
	if out, msg, bad := call(t, s, "open_studio", studioArgs); bad || out["studio_url"] != "https://example.test" || len(out) != 2 || strings.Contains(msg, "hidden") {
		t.Fatal(out, msg)
	}
	deployArgs := map[string]any{"database_id": databaseID, "slug": "example", "files": map[string]string{"index.ts": "demo"}}
	if out, msg, bad := call(t, s, "deploy_edge_function", deployArgs); bad || out["status"] != "queued" {
		t.Fatal(out, msg)
	}
	if out, msg, bad := call(t, s, "get_edge_function_build", map[string]any{"database_id": databaseID, "slug": "example", "build_id": databaseID}); bad || out["status"] != "success" {
		t.Fatal(out, msg)
	}
	if _, msg, bad := call(t, s, "deploy_edge_function", deployArgs); !bad || !strings.Contains(msg, "do not automatically retry") || deployCalls.Load() != 2 {
		t.Fatal(msg)
	}
	deployArgs["files"] = map[string]string{"index.ts": "ok", "../outside": "invalid"}
	if _, _, bad := call(t, s, "deploy_edge_function", deployArgs); !bad || deployCalls.Load() != 2 {
		t.Fatal("path validation failed")
	}
	for name, want := range map[string]string{"list_edge_functions": "count", "get_edge_function": "index.ts", "query_logs": "WARNING", "get_project": "https://example.test", "get_project_url": "https://example.test", "get_publishable_keys": "sb_publishable_example", "generate_typescript_types": "number", "search_docs": "Studio"} {
		args := map[string]any{"database_id": databaseID}
		if name == "get_edge_function" {
			args["slug"] = "example"
		}
		if name == "search_docs" {
			args = map[string]any{"query": "Auth"}
		}
		out, msg, bad := call(t, s, name, args)
		data, _ := json.Marshal(out)
		if bad || !strings.Contains(string(data), want) || strings.Contains(string(data), "hidden") {
			t.Fatal(name, out, msg)
		}
	}
	for name, fragment := range catalog {
		params := map[string]any{"database_id": databaseID, "offset": 4, "limit": 12}
		if name == "list_tables" {
			params["verbose"] = true
			params["schemas"] = []string{"x'); DROP TABLE t;--"}
		}
		if name == "get_advisors" {
			params["type"] = "security"
		}
		catalogSQL.Store("")
		out, msg, bad := call(t, s, name, params)
		q := catalogSQL.Load().(string)
		if bad || out["ok"] != true || !strings.Contains(q, fragment) || !strings.HasSuffix(q, " LIMIT 13 OFFSET 4") || strings.Contains(q, "DROP") {
			t.Fatal(name, msg, q)
		}
		if name == "list_functions" && !strings.Contains(q, "7075626c6963") {
			t.Fatal("missing default schema", q)
		}
	}
	catalogSQL.Store("")
	for _, params := range []map[string]any{
		{"database_id": databaseID, "schemas": []string{""}}, {"database_id": "../bad"}, {"database_id": databaseID, "offset": -1}, {"database_id": databaseID, "limit": 1001},
	} {
		if _, _, bad := call(t, s, "list_tables", params); !bad {
			t.Fatal("accepted invalid input", params)
		}
	}
	if _, _, bad := call(t, s, "get_advisors", map[string]any{"database_id": databaseID, "type": "unknown"}); !bad || catalogSQL.Load() != "" {
		t.Fatal("invalid catalog input reached API")
	}
	if _, _, bad := call(t, s, "list_projects", map[string]any{}); bad {
		t.Fatal("list_projects failed")
	}
	out, _, bad := call(t, s, "list_databases", map[string]any{})
	if bad || len(out["data"].([]any)) != 1 {
		t.Fatal("list failed", out)
	}
	args := map[string]any{"database_id": databaseID, "sql": "SELECT 1", "max_rows": 7, "timeout_ms": 1000}
	out, _, bad = call(t, s, "query_database", args)
	if bad || out["ok"] != true {
		t.Fatal("query failed", out)
	}
	_, text, bad := call(t, s, "execute_sql", args)
	if !bad || sqlCalls.Load() != 1 || !strings.Contains(text, "do not automatically retry") {
		t.Fatal("unknown outcome must fail without retry", text, sqlCalls.Load())
	}
	sqlError.Store(true)
	out, text, bad = call(t, s, "query_database", args)
	if !bad || (out["error"] == nil && !strings.Contains(text, "bad SQL")) {
		t.Fatal("SQL error details must reach the model", out, text)
	}
	for name, args := range map[string]map[string]any{"get_edge_function": {"database_id": databaseID, "slug": "../x"}, "query_logs": {"database_id": databaseID, "minutes": 1441}} {
		if _, _, bad := call(t, s, name, args); !bad {
			t.Fatal(name)
		}
	}
	deny.Store(true)
	for _, name := range []string{"list_edge_functions", "query_logs"} {
		if _, _, bad := call(t, s, name, map[string]any{"database_id": databaseID}); !bad {
			t.Fatal("missing permission ignored", name)
		}
	}
	if _, _, bad := call(t, s, "list_tables", map[string]any{"database_id": databaseID}); !bad {
		t.Fatal("catalog ignored revoked grant")
	}
	_, _, bad = call(t, s, "query_database", args)
	if !bad {
		t.Fatal("API authorization denial was ignored after authentication cache")
	}
}

// Every registered resource must keep its own metadata URL and reject unknown
// hosts, including aliases. The route registry also drives token audiences.
func TestMCPResourceRegistry(t *testing.T) {
	cfg := config.Config{PublicURL: publicURL, ExtraPublicURLs: []string{"https://mcp.old"}, OIDCIssuer: "https://auth.test"}
	handler := Routes(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, pub := range cfg.PublicURLs() {
		for _, resource := range mcpResources {
			host := publicHost(pub)
			metadataPath := "/.well-known/oauth-protected-resource" + resource.path
			req := httptest.NewRequest("GET", pub+metadataPath, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var meta map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
				t.Fatal(err)
			}
			if rec.Code != 200 || meta["resource"] != pub+resource.path {
				t.Fatal("incorrect resource metadata", rec.Code, meta)
			}
			if resources(cfg)[host+resource.path] != meta["resource"] {
				t.Fatal("discovery and verifier disagree")
			}
			req = httptest.NewRequest("POST", pub+resource.path, strings.NewReader(`{}`))
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != 401 || !strings.Contains(rec.Header().Get("WWW-Authenticate"), pub+metadataPath) {
				t.Fatal("incorrect OAuth discovery challenge", rec.Code, rec.Header())
			}
			for _, path := range []string{resource.path, metadataPath} {
				req = httptest.NewRequest("GET", "https://untrusted.test"+path, nil)
				rec = httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != 421 {
					t.Fatal("unknown host accepted", path, rec.Code)
				}
			}
		}
	}
}

func TestSupabaseReadOnlyURL(t *testing.T) {
	_, hydra, srv := setupOAuth(t)
	token := hydra.token(t, func(c jwt.MapClaims) { c["aud"] = []string{publicURL + "/supabase/mcp"} })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/supabase/mcp?read_only=true", HTTPClient: &http.Client{Transport: bearer{token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(context.Background(), nil)
	if err != nil || len(list.Tools) != 29 {
		t.Fatal(list, err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "execute_sql" || !tool.Annotations.ReadOnlyHint {
			t.Fatal(tool.Name)
		}
	}
	_, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "execute_sql", Arguments: map[string]any{"database_id": databaseID, "sql": "SELECT 1"}})
	if err == nil {
		t.Fatal("write tool available")
	}
	for _, q := range []string{"read_only=1", "read_only=true&read_only=false", "features=", "features=database,other", "features=database&features=docs", "features=docs,docs", "project_ref=bad", "project_ref=" + databaseID + "&project_ref=" + databaseID, "project_ref=" + databaseID + "&features=account"} {
		resp, err := http.Get(srv.URL + "/supabase/mcp?" + q)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatal(resp.Status)
		}
	}
}

func testScopedConnection(t *testing.T, base, token string) {
	t.Helper()
	ctx := context.Background()
	connectScope := func(query string) *mcp.ClientSession {
		c := mcp.NewClient(&mcp.Implementation{Name: "scope-test", Version: "0"}, nil)
		session, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/supabase/mcp?" + query, HTTPClient: &http.Client{Transport: bearer{token}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	all := connectScope("project_ref=" + databaseID)
	catalog, err := all.ListTools(ctx, nil)
	if err != nil || len(catalog.Tools) != 32 {
		t.Fatal("bound catalog", err, catalog)
	}
	for _, tool := range catalog.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(string(raw), "database_id") || toolGroup[tool.Name] == "account" {
			t.Fatal(tool.Name, string(raw))
		}
	}
	ro := connectScope("features=database%2Cdocs&read_only=true&project_ref=" + databaseID)
	list, err := ro.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 8 {
		t.Fatal("filtered catalog", err, list)
	}
	for _, tool := range list.Tools {
		if !tool.Annotations.ReadOnlyHint || (toolGroup[tool.Name] != "database" && tool.Name != "search_docs") {
			t.Fatal(tool.Name)
		}
	}
	for _, name := range []string{"list_databases", "query_logs", "execute_sql", "get_project", "list_storage_buckets"} {
		if _, err := ro.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}}); err == nil {
			t.Fatal("allowed", name)
		}
	}
	feedback := connectScope("project_ref=" + databaseID + "&features=feedback")
	tools, err := feedback.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatal(err, tools)
	}
	for _, tool := range tools.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(string(raw), "project_id") || tool.Annotations.ReadOnlyHint || tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint {
			t.Fatal("feedback schema", tool.Name)
		}
		if _, err := feedback.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: map[string]any{"PROJECT_ID": databaseID}}); err == nil {
			t.Fatal("overrode feedback project")
		}
	}
	receipt, msg, bad := call(t, feedback, "submit_feedback", map[string]any{"feedback": strings.Repeat("Ф", 1000)})
	if bad || receipt["delete_token"] != databaseID {
		t.Fatal(msg)
	}
	gone, msg, bad := call(t, feedback, "delete_feedback", map[string]any{"delete_token": receipt["delete_token"]})
	if bad || gone["deleted"] != true {
		t.Fatal(msg)
	}
	general := connectScope("features=feedback")
	if _, msg, bad := call(t, general, "submit_feedback", map[string]any{"feedback": "general", "project_id": nil}); bad {
		t.Fatal(msg)
	}
	for _, input := range []string{"  ", strings.Repeat("Ф", 1001)} {
		if _, _, bad := call(t, general, "submit_feedback", map[string]any{"feedback": input}); !bad {
			t.Fatal("invalid text")
		}
	}
	if _, _, bad := call(t, general, "delete_feedback", map[string]any{"delete_token": "not-a-receipt"}); !bad {
		t.Fatal("invalid receipt")
	}
	dev := connectScope("project_ref=" + databaseID + "&features=development")
	for _, key := range []string{"database_id", "DATABASE_ID"} {
		if _, err := dev.CallTool(ctx, &mcp.CallToolParams{Name: "get_project_url", Arguments: map[string]any{key: "2419b1ae-0aa4-436a-9769-c8fb13d9d770"}}); err == nil {
			t.Fatal("accepted override", key)
		}
	}
	result, err := dev.CallTool(ctx, &mcp.CallToolParams{Name: "get_project_url", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatal("project binding", err, result)
	}
	regular := connectScope("features=development")
	normal, err := regular.ListTools(ctx, nil)
	if err != nil || len(normal.Tools) != 3 {
		t.Fatal("development catalog", err)
	}
	for _, tool := range normal.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		if !strings.Contains(string(raw), "database_id") {
			t.Fatal("shared schema modified", tool.Name)
		}
	}
}
