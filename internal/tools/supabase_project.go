package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type projectInput struct {
	DatabaseID string `json:"database_id" jsonschema:"Database UUID from list_databases"`
}

type supabaseProject struct {
	Database
	URL string `json:"url"`
}

type clientKeys struct {
	Keys []string `json:"keys"`
}

type projectURL struct {
	URL string `json:"url"`
}

func (t *Tools) readProject(ctx context.Context, in projectInput, suffix string, out any) error {
	id, err := uuid.Parse(in.DatabaseID)
	if err != nil {
		return fmt.Errorf("database_id must be a UUID")
	}
	return t.databaseRequest(ctx, "GET", "/supabase/"+id.String()+suffix, nil, out)
}

func (t *Tools) registerProject(s *mcp.Server) {
	add(s, &mcp.Tool{Name: "get_project", Description: "Get the selected database's status, read-only flag and public Supabase URL.", Annotations: readOnly("Get project")}, func(ctx context.Context, _ *mcp.CallToolRequest, in projectInput) (*mcp.CallToolResult, supabaseProject, error) {
		var project supabaseProject
		err := t.readProject(ctx, in, "", &project)
		return nil, project, err
	})
	add(s, &mcp.Tool{Name: "get_project_url", Description: "Get the public Supabase API URL for client configuration.", Annotations: readOnly("Get project URL")}, func(ctx context.Context, _ *mcp.CallToolRequest, in projectInput) (*mcp.CallToolResult, projectURL, error) {
		var result projectURL
		err := t.readProject(ctx, in, "", &result)
		return nil, result, err
	})
	add(s, &mcp.Tool{Name: "get_publishable_keys", Description: "Get public sb_publishable_ client keys. Legacy JWTs and private keys are never returned.", Annotations: readOnly("Get publishable keys")}, func(ctx context.Context, _ *mcp.CallToolRequest, in projectInput) (*mcp.CallToolResult, clientKeys, error) {
		var result clientKeys
		if err := t.readProject(ctx, in, "/publishable-keys", &result); err != nil {
			return nil, clientKeys{}, err
		}
		for _, key := range result.Keys {
			if !strings.HasPrefix(key, "sb_publishable_") {
				return nil, clientKeys{}, fmt.Errorf("unexpected client key format")
			}
		}
		return nil, result, nil
	})
}

func (t *Tools) registerGuidesAndTypes(s *mcp.Server) {
	add(s, &mcp.Tool{Name: "search_docs", Description: "Search the bundled TatNet Supabase guide by keywords in English or Russian. No database or external search request.", Annotations: readOnly("Search Supabase guides")}, searchGuides)
	add(s, &mcp.Tool{Name: "generate_typescript_types", Description: "Generate TypeScript Row, Insert and Update types for tables and views. Unknown PostgreSQL types map to unknown. Excludes RPC signatures.", Annotations: readOnly("Generate TypeScript types")}, t.generateTypes)
}

type guide struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	URL   string `json:"url"`
}
type guideSearch struct {
	Query string `json:"query"`
}
type guideResults struct {
	Results []guide `json:"results"`
}

const platformDocs = "https://docs.tatnet.ru/docs/platform/supabase"
const studioDocs = platformDocs + "-studio"

var guides = []guide{
	{"Client connection / Подключение", "Use get_project_url and get_publishable_keys to configure createClient(url, key). Use a publishable key in browser code. Never include a service role key in client bundles.", platformDocs},
	{"Auth / Авторизация, SMTP и письма", "Configure authentication providers, redirects and email templates in Studio. Check the site URL and redirect allowlist before testing password recovery.", studioDocs},
	{"Storage / Хранилище и бакеты", "Use list_storage_buckets to inspect public flags and upload restrictions. Check policies for storage.objects with list_policies using schemas=[storage].", studioDocs},
	{"RLS / Политики доступа", "Review list_tables and list_policies together. Owner SQL can see rows that clients cannot. Test access with the intended user session. Enabling row level security without applicable policies denies normal client access.", studioDocs},
	{"Edge Functions / Функции", "Manage deployed functions and secrets in Studio. list_functions shows PostgreSQL functions. Store private credentials as secrets and verify JWT requirements before deployment.", studioDocs},
	{"MCP / Права, SQL и миграции", "Select databases and read or write access during OAuth consent. Use query_database for one read-only statement. Inspect version history with list_migrations. After a write timeout check the actual state before any retry.", "https://docs.tatnet.ru/docs/guides/supabase-chatgpt"},
	{"Realtime / Подписки", "Review publication membership and RLS before subscribing to PostgreSQL changes. Use query_database to read pg_catalog.pg_publication_tables for the supabase_realtime publication.", platformDocs},
}

func searchGuides(_ context.Context, _ *mcp.CallToolRequest, in guideSearch) (*mcp.CallToolResult, guideResults, error) {
	terms := strings.Fields(strings.ToLower(in.Query))
	out := guideResults{Results: []guide{}}
	if len(terms) == 0 || len(in.Query) > 512 {
		return nil, out, fmt.Errorf("provide 1 to 512 bytes of search keywords")
	}
	for _, g := range guides {
		text := strings.ToLower(g.Title + " " + g.Text)
		for _, term := range terms {
			if strings.Contains(text, term) {
				out.Results = append(out.Results, g)
				break
			}
		}
	}
	return nil, out, nil
}
