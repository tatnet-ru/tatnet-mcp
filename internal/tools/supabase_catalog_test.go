package tools

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestPostgres17Catalog(t *testing.T) {
	url := os.Getenv("MCP_TEST_PG17")
	if url == "" {
		t.Skip("set MCP_TEST_PG17 to an empty PostgreSQL 17 test database")
	}
	var sql strings.Builder
	sql.WriteString(`BEGIN;
 DO $$ BEGIN IF current_setting('server_version_num')::int / 10000 <> 17 THEN RAISE EXCEPTION 'expected PG17'; END IF; END $$;
 CREATE TABLE sample(id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,title text);
 CREATE TABLE child(parent_id int REFERENCES sample);
 ALTER TABLE child ENABLE ROW LEVEL SECURITY;
 CREATE SCHEMA storage;
 CREATE TABLE storage.buckets(id text,name text,public boolean,file_size_limit bigint,allowed_mime_types text[]);
 CREATE SCHEMA supabase_migrations;
 CREATE TABLE supabase_migrations.schema_migrations(version text);
 INSERT INTO supabase_migrations.schema_migrations VALUES ('20261215');
 `)
	for _, q := range []string{schemasSQL, extensionsSQL, migrationsSQL, bucketsSQL, policiesSQL, functionsSQL, typesSQL,
		tablesSQL + tableSourceSQL, tablesSQL + tableDetailsSQL + tableSourceSQL, securitySQL, performanceSQL, issuesSQL} {
		sql.WriteString(strings.ReplaceAll(q, "$schemas", "pg_catalog.convert_from(pg_catalog.decode('7075626c6963','hex'),'UTF8')") + " LIMIT 101 OFFSET 0;\n")
	}
	sql.WriteString("ROLLBACK;")
	cmd := exec.Command("psql", "-X", "-At", "-v", "ON_ERROR_STOP=1", url)
	cmd.Stdin = strings.NewReader(sql.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, expected := range []string{"20261215", "FOREIGN KEY", "rls_disabled", "rls_without_policies", "no_primary_key", "unindexed_foreign_key", "public|sample|r|id|int4|f|f|t|t"} {
		if !strings.Contains(string(out), expected) {
			t.Errorf("missing %s: %s", expected, out)
		}
	}
}

func TestTypes(t *testing.T) {
	var rows [][]*string
	for _, cells := range [][]string{{"public", "odd\"name", "r", "id", "int8", "f", "f", "t", "t"}, {"public", "odd\"name", "r", "tags", "text", "t", "t", "f", "f"}, {"other", "v", "v", "body", "jsonb", "f", "t", "f", "f"}} {
		var row []*string
		for _, v := range cells {
			row = append(row, &v)
		}
		rows = append(rows, row)
	}
	out, err := renderTypes(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"odd\"name"`, `"id"?: never`, `"tags"?: string[] | null`, `"body": Json | null`} {
		if !strings.Contains(out, s) {
			t.Fatal(out)
		}
	}
	if strings.Count(out, "Insert:") != 1 {
		t.Fatal(out)
	}
}
