package tools

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func stage3PG(t *testing.T, sql string, fail bool) string {
	t.Helper()
	url := os.Getenv("MCP_TEST_PG17")
	if url == "" {
		t.Skip("MCP_TEST_PG17 required")
	}
	cmd := exec.Command("psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", url)
	cmd.Stdin = strings.NewReader("BEGIN;" + sql + ";ROLLBACK;")
	raw, err := cmd.CombinedOutput()
	if (err != nil) != fail {
		t.Fatalf("%v: %s", err, raw)
	}
	return string(raw)
}
func TestReviewBranch(t *testing.T) {
	b := branchInput{branchMeta: branchMeta{uuid.NewString(), uuid.NewString(), "qa"}}
	c := change{"20261229130001", "create_qa", []string{"CREATE TABLE public.qa(id int);"}}
	other := change{"20261229130002", "more", []string{"ALTER TABLE public.qa ADD COLUMN name text;"}}
	p, err := planBranch("create_branch", b, []change{c}, []change{})
	if err != nil || p.Destination != b.Child || p.Applied {
		t.Fatal(p, err)
	}
	b.Confirmed = true
	b.Plan = p.Plan
	if _, err = planBranch("create_branch", b, []change{c}, []change{}); err != nil {
		t.Fatal(err)
	}
	if _, err = planBranch("create_branch", b, []change{c, other}, []change{}); err == nil {
		t.Fatal("stale plan")
	}
	b.Confirmed = false
	if _, err = planBranch("merge_branch", b, []change{c}, []change{other}); err == nil {
		t.Fatal("behind branch")
	}
	other.Version = c.Version
	if _, err = planBranch("rebase_branch", b, []change{c}, []change{other}); err == nil {
		t.Fatal("migration conflict")
	}
	b.Child = b.Parent
	if _, err = planBranch("create_branch", b, nil, nil); err == nil {
		t.Fatal("same project")
	}
}
func TestBranchPostgres17(t *testing.T) {
	b := branchInput{branchMeta: branchMeta{uuid.NewString(), uuid.NewString(), "qa"}}
	makeSQL := func(action string, src, dst []change, undo string) string {
		t.Helper()
		in := b
		in.Undo = undo
		p, err := planBranch(action, in, src, dst)
		if err != nil {
			t.Fatal(err)
		}
		in.Confirmed = true
		in.Plan = p.Plan
		p, err = planBranch(action, in, src, dst)
		if err != nil {
			t.Fatal(err)
		}
		if action == "merge_branch" {
			dst = src
		}
		script, err := branchScript(p, dst)
		if err != nil {
			t.Fatal(err)
		}
		return script
	}
	base := change{"20261229130000", "create_qa", []string{"CREATE TABLE public.qa(id integer PRIMARY KEY);"}}
	extra := change{"20261229130001", "add_label", []string{"ALTER TABLE public.qa ADD COLUMN label text;", "COMMENT ON TABLE public.qa IS '$branch$';"}}
	one, two := []change{base}, []change{base, extra}
	create := makeSQL("create_branch", one, []change{}, "")
	rebase := makeSQL("rebase_branch", two, one, "")
	merge := makeSQL("merge_branch", one, two, "")
	reset := makeSQL("reset_branch", one, two, "ALTER TABLE public.qa DROP COLUMN label")
	detach := makeSQL("delete_branch", nil, nil, "")
	result := stage3PG(t, "CREATE FUNCTION public._tatnet_force_rls() RETURNS event_trigger LANGUAGE plpgsql AS $$BEGIN END$$;"+create+markerQuery+";"+rebase+"SELECT label FROM public.qa;"+reset+detach+"SELECT count(*) FROM tatnet_mcp.branch;SELECT count(*) FROM supabase_migrations.schema_migrations", false)
	if !strings.Contains(result, b.Child+"|qa") || !strings.HasSuffix(result, "0\n1\n") {
		t.Fatal(result)
	}
	stage3PG(t, create+merge+"SELECT label FROM public.qa", false)
	stage3PG(t, create+rebase+rebase, true)
	stage3PG(t, "CREATE TABLE public.existing(id int);"+create, true)
	stage3PG(t, create+rebase+reset+"SELECT label FROM public.qa", true)
	broken := makeSQL("reset_branch", one, two, "SELECT 1/0")
	result = stage3PG(t, create+rebase+"SAVEPOINT prev;\n\\set ON_ERROR_STOP off\n"+broken+"\n\\set ON_ERROR_STOP on\nROLLBACK TO prev; SELECT label FROM public.qa; SELECT count(*) FROM supabase_migrations.schema_migrations", false)
	if !strings.Contains(result, "division by zero") || !strings.HasSuffix(result, "2\n") {
		t.Fatal(result)
	}
}
func TestNotebookPostgres17(t *testing.T) {
	id := uuid.New()
	n := note{"QA", []noteCell{{"markdown", strings.Repeat("Привет", 500)}, {"sql", "SELECT '$note$';"}, {"logs", "SELECT severity, count(*) FROM postgres_logs GROUP BY severity"}}}
	if err := n.validate(); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(n)
	sql := noteInsert(id, n) + chunks("SELECT body FROM tatnet_mcp.notebooks") + ";" + noteDelete(savedNote{id.String(), digest(n), n}) + ";SELECT count(*) FROM tatnet_mcp.notebooks"
	got := strings.ReplaceAll(stage3PG(t, sql, false), "\n", "")
	if got != string(raw)+id.String()+"0" {
		t.Fatal("notebook roundtrip failed", len(got))
	}
	n.Cells[2].Text = "SELECT * FROM other_service"
	if n.validate() == nil {
		t.Fatal("unsupported logs query")
	}
}
