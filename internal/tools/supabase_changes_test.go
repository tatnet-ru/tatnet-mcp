package tools

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestMigrationAndStoragePostgres17(t *testing.T) {
	url := os.Getenv("MCP_TEST_PG17")
	if url == "" {
		t.Skip("MCP_TEST_PG17 required")
	}
	run := func(sql string, fail bool) string {
		cmd := exec.Command("psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", url)
		cmd.Stdin = strings.NewReader(sql)
		raw, err := cmd.CombinedOutput()
		if (err != nil) != fail {
			t.Fatalf("%v: %s", err, raw)
		}
		return string(raw)
	}
	in := migrationInput{Name: "add_sample", Version: "20261229090000", Confirmed: true, Query: "CREATE TABLE demo(id bigint PRIMARY KEY); INSERT INTO demo VALUES (42);"}
	sql, err := migrationScript(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run("BEGIN;"+sql+" SELECT id FROM demo;"+migrationsSQL+";ROLLBACK;", false), "20261229090000|add_sample") {
		t.Fatal("missing history")
	}
	if !strings.Contains(run("BEGIN;"+sql+sql, true), "duplicate key") {
		t.Fatal("version replay executed")
	}
	in.Query = "CREATE TABLE demo(i int); COMMIT;"
	invalid, _ := migrationScript(in)
	run("BEGIN;"+invalid, true)
	size := int64(1024)
	types := []string{"image/png", "image/jpeg"}
	update, err := storageScript(storageUpdate{Bucket: "assets", FileSize: &size, MIME: &types, Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	out := run("BEGIN;CREATE SCHEMA storage;CREATE TABLE storage.buckets(id text,name text,public boolean,file_size_limit bigint,allowed_mime_types text[]);INSERT INTO storage.buckets(id) VALUES ('assets'),('other');"+update+";"+storageConfigSQL+";ROLLBACK;", false)
	if !strings.Contains(out, "assets|1024|{image/png,image/jpeg}") || !strings.Contains(out, "other|||||52428800|52428800") {
		t.Fatal(out)
	}
}

func TestChangesRequireApprovalAndValidArguments(t *testing.T) {
	for _, update := range []storageUpdate{{Bucket: "assets", FileSize: ptr(int64(8))}, {Bucket: "assets", Confirmed: true}, {Bucket: "assets", FileSize: ptr(int64(-1)), Confirmed: true}, {Bucket: "assets", MIME: &[]string{"bad"}, Confirmed: true}} {
		if _, err := storageScript(update); err == nil {
			t.Fatal(update)
		}
	}
	if _, err := migrationScript(migrationInput{Name: "a", Version: "20261229090000", Query: "SELECT 1"}); err == nil {
		t.Fatal("unconfirmed migration")
	}
	q := logInput{SQL: "SELECT * FROM postgres_logs WHERE severity = 'ERROR' LIMIT 20"}
	if agg, err := q.parseLogSQL(); err != nil || agg || q.Severity != "ERROR" || q.Limit != 20 {
		t.Fatal(q, err)
	}
	for _, sql := range []string{"SELECT * FROM users", "SELECT * FROM postgres_logs; SELECT 1", "SELECT * FROM postgres_logs LIMIT 101"} {
		if _, err := (&logInput{SQL: sql}).parseLogSQL(); err == nil {
			t.Fatal(sql)
		}
	}
}
