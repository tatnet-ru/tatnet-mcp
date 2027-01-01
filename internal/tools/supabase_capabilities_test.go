package tools

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSupabaseCapabilities(t *testing.T) {
	for _, tc := range []struct {
		paths   string
		want    supabaseAPI
		invalid bool
	}{
		{`{}`, supabaseAPI{}, true},
		{`{"/supabase/{database_id}/query":{"post":{}},"/supabase/feedback":{"post":{}}}`, supabaseAPI{}, false},
		{`{"/supabase/{database_id}/query":{"post":{}},"/supabase/feedback":{"post":{}},"/supabase/feedback/delete":{"post":{}}}`, supabaseAPI{feedback: true}, false},
		{`{"/supabase/{database_id}/query":{"post":{}},"/supabase/{database_id}/studio":{"post":{}}}`, supabaseAPI{studio: true}, false},
		{`{"/supabase/{database_id}/query":{"post":{}},"/supabase/{database_id}/functions/{slug}/deploy":{"post":{}},"/supabase/{database_id}/functions/{slug}/builds/{build_id}":{"get":{}}}`, supabaseAPI{deployment: true}, false},
		{`{"/supabase/{database_id}/query":{"post":{}}}`, supabaseAPI{}, false},
		{`{"/supabase/{database_id}/query":{"post":{}},"/supabase/{database_id}":{"get":{}},"/supabase/{database_id}/publishable-keys":{"get":{}}}`, supabaseAPI{project: true}, false},
		{`{"/supabase/{database_id}/query":{"post":{}},"/supabase/{database_id}/functions":{"get":{}},"/supabase/{database_id}/functions/{slug}":{"get":{}},"/supabase/{database_id}/logs":{"post":{}}}`, supabaseAPI{diagnostics: true}, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/openapi.json" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected discovery request")
			}
			io.WriteString(w, `{"paths":`+tc.paths+`}`)
		}))
		got, err := New(srv.URL + "/v1").discoverSupabase(context.Background())
		srv.Close()
		if got != tc.want || (err != nil) != tc.invalid {
			t.Fatal(got, err)
		}
	}
}

func TestRollingSupabaseAPI(t *testing.T) {
	ctx := context.Background()
	impl := &mcp.Implementation{Name: "test", Version: "0"}
	s := mcp.NewServer(impl, nil)
	tools := New("http://example.test")
	tools.RegisterSupabase(s)
	s.RemoveTools("submit_feedback", "delete_feedback", "create_notebook", "delete_notebook", "create_branch", "reset_branch", "merge_branch", "rebase_branch", "delete_branch", "open_studio", "execute_sql", "deploy_edge_function", "create_edge_function_secret", "apply_migration", "update_storage_config", "create_project", "confirm_cost", "pause_project", "restore_project")
	a, b := mcp.NewInMemoryTransports()
	server, err := s.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	c, err := mcp.NewClient(impl, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	current := supabaseAPI{true, true, true, true, true, true}
	for _, next := range []supabaseAPI{{}, {project: true}, {true, true, true, true, true, true}, {}} {
		tools.updateSupabase(s, current, next, false)
		current = next
		list, err := c.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		count := 19
		if next.management {
			count += 3
		}
		if next.project {
			count += 3
		}
		if next.diagnostics {
			count += 3
		}
		if next.deployment {
			count++
		}
		if len(list.Tools) != count {
			t.Fatal(len(list.Tools), count)
		}
		for _, tool := range list.Tools {
			if !tool.Annotations.ReadOnlyHint || tool.Name == "open_studio" || tool.Name == "execute_sql" || tool.Name == "deploy_edge_function" {
				t.Fatal("write enabled")
			}
		}
	}
}
