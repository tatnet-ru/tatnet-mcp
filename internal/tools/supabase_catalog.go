package tools

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type CatalogPage struct {
	DatabaseID string `json:"database_id" jsonschema:"Database UUID from list_databases"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Page size 1 to 1000, default 100"`
	Offset     int    `json:"offset,omitempty" jsonschema:"Number of rows to skip"`
}

type SchemaFilter struct {
	CatalogPage
	Schemas []string `json:"schemas,omitempty" jsonschema:"Up to 32 exact schema names, defaults to public"`
}

type TablesIn struct {
	SchemaFilter
	Verbose bool `json:"verbose,omitempty" jsonschema:"Include JSON columns and constraints"`
}

type AdvisorsIn struct {
	SchemaFilter
	Type string `json:"type" jsonschema:"security or performance"`
}

func (t *Tools) catalog(ctx context.Context, page CatalogPage, query string) (*mcp.CallToolResult, SQLOut, error) {
	if page.Limit == 0 {
		page.Limit = 100
	}
	if page.Offset < 0 || page.Limit < 1 || page.Limit > 1000 {
		return nil, SQLOut{}, fmt.Errorf("invalid catalog pagination")
	}
	// Fetch one extra row so the API can signal truncation without draining the entire catalog.
	return t.runSQL(ctx, SQLIn{DatabaseID: page.DatabaseID, SQL: fmt.Sprintf("%s LIMIT %d OFFSET %d", query, page.Limit+1, page.Offset), MaxRows: page.Limit}, false)
}

func (t *Tools) scopedCatalog(ctx context.Context, in SchemaFilter, query string) (*mcp.CallToolResult, SQLOut, error) {
	if len(in.Schemas) == 0 {
		in.Schemas = []string{"public"}
	}
	if len(in.Schemas) > 32 {
		return nil, SQLOut{}, fmt.Errorf("at most 32 schemas")
	}
	var names []string
	for _, name := range in.Schemas {
		if len(name) == 0 || len(name) > 63 || strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
			return nil, SQLOut{}, fmt.Errorf("invalid schema name")
		}
		// The SQL API has no bind parameters. Only hex digits enter the literal,
		// independent of standard_conforming_strings and identifier quoting.
		names = append(names, "pg_catalog.convert_from(pg_catalog.decode('"+hex.EncodeToString([]byte(name))+"','hex'),'UTF8')")
	}
	return t.catalog(ctx, in.CatalogPage, strings.ReplaceAll(query, "$schemas", strings.Join(names, ",")))
}

func (t *Tools) registerCatalog(s *mcp.Server) {
	for _, tool := range []struct{ name, title, query string }{
		{"list_schemas", "List accessible non-system schemas", schemasSQL},
		{"list_extensions", "List available PostgreSQL extensions with installed and default versions", extensionsSQL},
		{"list_migrations", "List Supabase CLI migration history, newest first. Requires supabase_migrations.schema_migrations", migrationsSQL},
		{"list_storage_buckets", "List Supabase Storage bucket metadata without objects. Requires storage.buckets", bucketsSQL},
	} {
		add(s, &mcp.Tool{Name: tool.name, Description: tool.title, Annotations: readOnly(tool.title)}, func(ctx context.Context, _ *mcp.CallToolRequest, in CatalogPage) (*mcp.CallToolResult, SQLOut, error) {
			return t.catalog(ctx, in, tool.query)
		})
	}
	for _, tool := range []struct{ name, title, query string }{
		{"list_policies", "List row-level security policies and their expressions", policiesSQL},
		{"list_functions", "List PostgreSQL functions and signatures, excluding Edge Functions", functionsSQL},
	} {
		add(s, &mcp.Tool{Name: tool.name, Description: tool.title, Annotations: readOnly(tool.title)}, func(ctx context.Context, _ *mcp.CallToolRequest, in SchemaFilter) (*mcp.CallToolResult, SQLOut, error) {
			return t.scopedCatalog(ctx, in, tool.query)
		})
	}
	add(s, &mcp.Tool{Name: "list_tables", Description: "List tables with RLS status and estimated rows. Set verbose for column types, defaults and constraints.", Annotations: readOnly("List tables")}, func(ctx context.Context, _ *mcp.CallToolRequest, in TablesIn) (*mcp.CallToolResult, SQLOut, error) {
		extra := ""
		if in.Verbose {
			extra = tableDetailsSQL
		}
		return t.scopedCatalog(ctx, in.SchemaFilter, tablesSQL+extra+tableSourceSQL+" ORDER BY n.nspname,c.relname")
	})
	add(s, &mcp.Tool{Name: "get_issues", Description: "Inspect RLS, definer search paths, missing primary keys, foreign key indexes and invalid indexes. Findings need review.", Annotations: readOnly("Inspect database issues")}, func(ctx context.Context, _ *mcp.CallToolRequest, in SchemaFilter) (*mcp.CallToolResult, SQLOut, error) {
		return t.scopedCatalog(ctx, in, issuesSQL)
	})
	add(s, &mcp.Tool{Name: "get_advisors", Description: "Local checks only. security flags disabled RLS or RLS without policies. Also flags SECURITY DEFINER routines without a pinned search_path. performance checks primary keys and foreign-key indexes.", Annotations: readOnly("Get database advisors")}, func(ctx context.Context, _ *mcp.CallToolRequest, in AdvisorsIn) (*mcp.CallToolResult, SQLOut, error) {
		var query string
		switch in.Type {
		case "security":
			query = securityChecks
		case "performance":
			query = performanceChecks
		default:
			return nil, SQLOut{}, fmt.Errorf("type must be security or performance")
		}
		return t.scopedCatalog(ctx, in.SchemaFilter, query+" ORDER BY 1,2,3,4")
	})
}

const schemasSQL = `SELECT nspname AS schema
FROM pg_catalog.pg_namespace
WHERE nspname !~ '^pg_' AND nspname <> 'information_schema'
AND pg_catalog.has_schema_privilege(oid,'USAGE') ORDER BY nspname`

const extensionsSQL = `SELECT a.name, n.nspname AS schema, a.default_version, a.installed_version, a.comment
FROM pg_catalog.pg_available_extensions a
LEFT JOIN pg_catalog.pg_extension e ON e.extname=a.name
LEFT JOIN pg_catalog.pg_namespace n ON n.oid=e.extnamespace ORDER BY a.name`

const migrationsSQL = `SELECT m.version, pg_catalog.to_jsonb(m)->>'name' AS name
FROM supabase_migrations.schema_migrations m ORDER BY m.version DESC`

const bucketsSQL = `SELECT id, name, public, file_size_limit, allowed_mime_types
FROM storage.buckets ORDER BY name,id`

const policiesSQL = `SELECT schemaname, tablename, policyname, permissive, roles, cmd, qual, with_check
FROM pg_catalog.pg_policies WHERE schemaname IN ($schemas)
ORDER BY schemaname,tablename,policyname`

const functionsSQL = `SELECT n.nspname AS schema,p.proname AS name,
pg_catalog.pg_get_function_identity_arguments(p.oid) AS arguments,
pg_catalog.pg_get_function_result(p.oid) AS result,p.prosecdef AS security_definer
FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace
WHERE n.nspname IN ($schemas) AND p.prokind='f'
ORDER BY n.nspname,p.proname,p.oid`

const tablesSQL = `SELECT n.nspname AS schema,c.relname AS name,c.relrowsecurity AS rls_enabled,
c.relforcerowsecurity AS rls_forced,NULLIF(c.reltuples,-1)::bigint AS estimated_rows`

const tableSourceSQL = `
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
WHERE c.relkind IN ('r','p') AND n.nspname IN ($schemas)`

const tableDetailsSQL = `,
pg_catalog.array_to_json(ARRAY(SELECT pg_catalog.json_build_object('name',a.attname,'type',pg_catalog.format_type(a.atttypid,a.atttypmod),
'nullable',NOT a.attnotnull,'default',pg_catalog.pg_get_expr(d.adbin,d.adrelid),
'identity',a.attidentity,'generated',a.attgenerated)
FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum
WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum)) AS column_details,
pg_catalog.array_to_json(ARRAY(SELECT pg_catalog.json_build_object('name',k.conname,'definition',pg_catalog.pg_get_constraintdef(k.oid))
FROM pg_catalog.pg_constraint k WHERE k.conrelid=c.oid ORDER BY k.conname)) AS constraint_details`

const securitySQL = `SELECT n.nspname AS schema,c.relname AS name,
CASE WHEN NOT c.relrowsecurity THEN 'rls_disabled' ELSE 'rls_without_policies' END AS finding,
CASE WHEN NOT c.relrowsecurity THEN 'Review grants and exposure before enabling RLS'
ELSE 'Check whether default deny is intended' END AS recommendation` + tableSourceSQL + `
AND (NOT c.relrowsecurity OR NOT EXISTS (SELECT FROM pg_catalog.pg_policy WHERE polrelid=c.oid))`

const performanceSQL = `SELECT n.nspname AS schema,c.relname AS name,'no_primary_key' AS finding,
'Review whether a stable primary key is appropriate' AS recommendation` + tableSourceSQL + `
AND c.relkind='r' AND NOT c.relispartition AND NOT EXISTS
(SELECT FROM pg_catalog.pg_index WHERE indrelid=c.oid AND indisprimary)`

const definerSQL = `SELECT n.nspname AS schema,p.proname AS name,'definer_search_path' AS finding,
'Review SECURITY DEFINER search_path and pin trusted schemas' AS recommendation
FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace
WHERE n.nspname IN ($schemas) AND p.prosecdef
AND NOT EXISTS (SELECT FROM pg_catalog.unnest(p.proconfig) cfg WHERE cfg LIKE 'search_path=%')`

const fkSQL = `SELECT n.nspname AS schema,c.relname AS name,'unindexed_foreign_key' AS finding,
'Consider an index for foreign key ' || k.conname AS recommendation
FROM pg_catalog.pg_constraint k JOIN pg_catalog.pg_class c ON c.oid=k.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
WHERE k.contype='f' AND n.nspname IN ($schemas) AND NOT EXISTS (
SELECT FROM pg_catalog.pg_index i WHERE i.indrelid=c.oid AND i.indisvalid AND i.indpred IS NULL
AND i.indnkeyatts >= cardinality(k.conkey)
AND i.indkey[0:cardinality(k.conkey)-1] @> k.conkey)`

const healthSQL = `SELECT n.nspname AS schema,c.relname AS name,'invalid_index' AS finding,
'Check failed index builds and review before rebuilding' AS recommendation
FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
WHERE NOT i.indisvalid AND n.nspname IN ($schemas)`

const securityChecks = securitySQL + " UNION ALL " + definerSQL
const performanceChecks = performanceSQL + " UNION ALL " + fkSQL
const issuesSQL = securityChecks + " UNION ALL " + performanceChecks + " UNION ALL " + healthSQL + " ORDER BY 1,2,3,4"
