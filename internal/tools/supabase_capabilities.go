package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type supabaseAPI struct{ project, diagnostics, deployment, studio, management, feedback bool }

func (t *Tools) discoverSupabase(ctx context.Context) (supabaseAPI, error) {
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.APIBase+"/openapi.json", nil)
	if err != nil {
		return supabaseAPI{}, err
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return supabaseAPI{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return supabaseAPI{}, fmt.Errorf("OpenAPI HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&doc); err != nil {
		return supabaseAPI{}, err
	}
	has := func(path, method string) bool { return doc.Paths["/supabase/{database_id}"+path][method] != nil }
	if !has("/query", "post") {
		return supabaseAPI{}, fmt.Errorf("missing Supabase query route")
	}
	return supabaseAPI{
		feedback:    doc.Paths["/supabase/feedback"]["post"] != nil && doc.Paths["/supabase/feedback/delete"]["post"] != nil,
		management:  doc.Paths["/supabase/account"]["get"] != nil && doc.Paths["/supabase/cost"]["get"] != nil && doc.Paths["/supabase/confirm-cost"]["post"] != nil && doc.Paths["/supabase"]["post"] != nil && has("/lifecycle/{operation}", "post"),
		studio:      has("/studio", "post"),
		project:     has("", "get") && has("/publishable-keys", "get"),
		diagnostics: has("/functions", "get") && has("/functions/{slug}", "get") && has("/logs", "post"),
		deployment:  has("/functions/{slug}/deploy", "post") && has("/functions/{slug}/builds/{build_id}", "get"),
	}, nil
}

func (t *Tools) updateSupabase(s *mcp.Server, old, next supabaseAPI, allowWrite bool) {
	if allowWrite && old.feedback != next.feedback {
		if next.feedback {
			t.registerFeedback(s)
		} else {
			s.RemoveTools("submit_feedback", "delete_feedback")
		}
	}
	if old.management != next.management {
		if next.management {
			t.registerManagement(s, allowWrite)
		} else {
			s.RemoveTools("list_organizations", "get_organization", "get_cost", "create_project", "confirm_cost", "pause_project", "restore_project")
		}
	}
	if allowWrite && old.studio != next.studio {
		if next.studio {
			t.registerStudio(s)
		} else {
			s.RemoveTools("open_studio", "create_edge_function_secret")
		}
	}
	if old.deployment != next.deployment {
		if next.deployment {
			t.registerEdgeDeployment(s, allowWrite)
		} else {
			s.RemoveTools("deploy_edge_function", "get_edge_function_build")
		}
	}
	if old.project != next.project {
		if next.project {
			t.registerProject(s)
		} else {
			s.RemoveTools("get_project", "get_project_url", "get_publishable_keys")
		}
	}
	if old.diagnostics != next.diagnostics {
		if next.diagnostics {
			t.registerDiagnostics(s)
		} else {
			s.RemoveTools("list_edge_functions", "get_edge_function", "query_logs")
		}
	}
}

// WatchSupabaseAPI only switches predefined tool groups. The public contract
// never supplies a tool definition, a target URL or authorization.
func (t *Tools) WatchSupabaseAPI(ctx context.Context, log *slog.Logger, server, reader *mcp.Server) {
	update := func(old, next supabaseAPI) {
		t.updateSupabase(server, old, next, true)
		t.updateSupabase(reader, old, next, false)
	}
	update(supabaseAPI{true, true, true, true, true, true}, supabaseAPI{})
	go func() {
		var current supabaseAPI
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			next, err := t.discoverSupabase(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("Cannot refresh Supabase API capabilities", "err", err)
				}
			} else if current != next {
				update(current, next)
				current = next
				log.Info("Supabase API capabilities changed", "project", next.project, "diagnostics", next.diagnostics, "deployment", next.deployment, "studio", next.studio, "management", next.management, "feedback", next.feedback)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
