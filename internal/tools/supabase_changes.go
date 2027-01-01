package tools

import (
	"context"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type migrationInput struct {
	projectInput
	Name      string `json:"name" jsonschema:"Migration name in snake_case"`
	Version   string `json:"version" jsonschema:"Unique UTC timestamp YYYYMMDDHHMMSS. Reuse this exact version when checking history."`
	Query     string `json:"query" jsonschema:"Transactional PostgreSQL statements without BEGIN or COMMIT. Up to 48000 UTF-8 bytes."`
	Confirmed bool   `json:"confirmed" jsonschema:"Set only after review and explicit user approval of the SQL"`
}

var migrationName = regexp.MustCompile("^[a-z][a-z0-9_]{0,99}$")
var migrationVersion = regexp.MustCompile("^[0-9]{14}$")

func sqlText(s string) string {
	return "pg_catalog.convert_from(pg_catalog.decode('" + hex.EncodeToString([]byte(s)) + "','hex'),'UTF8')"
}

func migrationScript(in migrationInput) (string, error) {
	if !in.Confirmed || !migrationName.MatchString(in.Name) || !migrationVersion.MatchString(in.Version) ||
		strings.TrimSpace(in.Query) == "" || len(in.Query) > 48000 || strings.ContainsRune(in.Query, 0) || !utf8.ValidString(in.Query) {
		return "", fmt.Errorf("require confirmation, snake_case name, 14 digit version and valid SQL (1-48000 bytes)")
	}
	// One DO statement, with the version inserted first. A duplicate cannot
	// execute any of the user's SQL. SPI refuses transaction control here.
	return fmt.Sprintf(`DO $tatnet$
DECLARE script text := %s;
BEGIN
 CREATE SCHEMA IF NOT EXISTS supabase_migrations;
 CREATE TABLE IF NOT EXISTS supabase_migrations.schema_migrations(version text PRIMARY KEY, name text, statements text[]);
 ALTER TABLE supabase_migrations.schema_migrations ADD COLUMN IF NOT EXISTS name text, ADD COLUMN IF NOT EXISTS statements text[];
 INSERT INTO supabase_migrations.schema_migrations(version,name,statements) VALUES ('%s','%s',ARRAY[script]);
 EXECUTE script;
END $tatnet$;`, sqlText(in.Query), in.Version, in.Name), nil
}

type storageUpdate struct {
	projectInput
	Bucket    string    `json:"bucket_id"`
	FileSize  *int64    `json:"file_size_limit,omitempty" jsonschema:"Upload limit in bytes from 1 to 52428800. Zero clears the bucket override."`
	MIME      *[]string `json:"allowed_mime_types,omitempty" jsonschema:"Allowed MIME types. An empty array resets the restriction."`
	Confirmed bool      `json:"confirmed"`
}

var mimePattern = regexp.MustCompile(`^[a-zA-Z0-9.+_-]+/([a-zA-Z0-9.+_-]+|\*)$`)

func storageScript(in storageUpdate) (string, error) {
	if !in.Confirmed || in.Bucket == "" || len(in.Bucket) > 255 || strings.ContainsRune(in.Bucket, 0) || !utf8.ValidString(in.Bucket) {
		return "", fmt.Errorf("confirm changes and provide a valid bucket ID")
	}
	var set []string
	if in.FileSize != nil {
		if *in.FileSize < 0 || *in.FileSize > 52428800 {
			return "", fmt.Errorf("file_size_limit must be 0 to 52428800 bytes")
		}
		set = append(set, fmt.Sprintf("file_size_limit=NULLIF(%d,0)", *in.FileSize))
	}
	if in.MIME != nil {
		if len(*in.MIME) > 64 {
			return "", fmt.Errorf("at most 64 MIME types")
		}
		var values []string
		for _, m := range *in.MIME {
			if len(m) > 127 || !mimePattern.MatchString(m) {
				return "", fmt.Errorf("invalid MIME type")
			}
			values = append(values, sqlText(m))
		}
		if len(values) == 0 {
			set = append(set, "allowed_mime_types=NULL")
		} else {
			set = append(set, "allowed_mime_types=ARRAY["+strings.Join(values, ",")+"]")
		}
	}
	if len(set) == 0 {
		return "", fmt.Errorf("provide file_size_limit or allowed_mime_types")
	}
	return "UPDATE storage.buckets SET " + strings.Join(set, ",") + " WHERE id=" + sqlText(in.Bucket) + " RETURNING id,file_size_limit,allowed_mime_types", nil
}

func (t *Tools) registerChanges(s *mcp.Server) {
	add(s, &mcp.Tool{Name: "apply_migration", Description: "Apply a reviewed SQL migration as database owner and record its version in Supabase CLI history in the same transaction. Requires SQL write. Can delete data. Never automatically retry; inspect list_migrations first.", Annotations: &mcp.ToolAnnotations{Title: "Apply SQL migration", DestructiveHint: ptr(true), OpenWorldHint: ptr(true)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in migrationInput) (*mcp.CallToolResult, SQLOut, error) {
		script, err := migrationScript(in)
		if err != nil {
			return nil, SQLOut{}, err
		}
		return t.runSQL(ctx, SQLIn{DatabaseID: in.DatabaseID, SQL: script}, true)
	})
	add(s, &mcp.Tool{Name: "get_storage_config", Description: "Read per-bucket upload limits and MIME restrictions. The TatNet Storage service ceiling is 50 MiB.", Annotations: readOnly("Read Storage configuration")}, func(ctx context.Context, _ *mcp.CallToolRequest, in CatalogPage) (*mcp.CallToolResult, SQLOut, error) {
		return t.catalog(ctx, in, storageConfigSQL)
	})
	add(s, &mcp.Tool{Name: "update_storage_config", Description: "Update upload size or MIME restrictions on one existing bucket. Does not change public access or the service ceiling. Requires SQL write and explicit approval.", Annotations: destructive("Update Storage restrictions")}, func(ctx context.Context, _ *mcp.CallToolRequest, in storageUpdate) (*mcp.CallToolResult, SQLOut, error) {
		sql, err := storageScript(in)
		if err != nil {
			return nil, SQLOut{}, err
		}
		res, out, err := t.runSQL(ctx, SQLIn{DatabaseID: in.DatabaseID, SQL: sql}, true)
		if err == nil && out.OK && (len(out.Results) != 1 || len(out.Results[0].Rows) == 0) {
			return nil, SQLOut{}, fmt.Errorf("bucket not found or no row updated")
		}
		return res, out, err
	})
}

const storageConfigSQL = `SELECT id, name, public, file_size_limit, allowed_mime_types,
52428800 AS service_limit_bytes, LEAST(file_size_limit,52428800) AS effective_limit_bytes
FROM storage.buckets ORDER BY name,id`
