package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A branch is an independently provisioned Supabase database. Keep its
// relationship in that database, never in the parent's application schema.
type branchMeta struct {
	Parent string `json:"database_id" jsonschema:"Parent UUID"`
	Child  string `json:"branch_id" jsonschema:"UUID of a separate, explicitly authorized Supabase database"`
	Name   string `json:"name" jsonschema:"Branch name, 1-63 letters, digits, underscores or hyphens"`
}
type branchInput struct {
	branchMeta
	Undo      string `json:"rollback_sql,omitempty" jsonschema:"Only for reset: reviewed inverse SQL for all branch-only migrations. Preview again with this SQL before confirming."`
	Plan      string `json:"plan_id,omitempty" jsonschema:"Exact plan_id from preview, required to apply"`
	Confirmed bool   `json:"confirmed,omitempty" jsonschema:"Omit for preview. True only after review and explicit user approval of the destination and all SQL."`
}
type branchList struct {
	projectInput
	Limit  int `json:"limit,omitempty" jsonschema:"1 to 20 databases per page, default 10"`
	Offset int `json:"offset,omitempty"`
}
type branchPage struct {
	Data        []branchMeta `json:"data"`
	Unavailable []string     `json:"unavailable"`
	Next        int          `json:"next_offset,omitempty"`
}
type change struct {
	Version    string   `json:"version"`
	Name       string   `json:"name"`
	Statements []string `json:"statements"`
}
type branchPlan struct {
	Action      string     `json:"action"`
	Branch      branchMeta `json:"branch"`
	Destination string     `json:"destination"`
	Apply       []change   `json:"apply"`
	Remove      []change   `json:"remove"`
	Undo        string     `json:"rollback_sql,omitempty"`
	Plan        string     `json:"plan_id"`
	Applied     bool       `json:"applied"`
	Billing     string     `json:"billing"`
}

var branchName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$")

func (b branchMeta) valid() bool {
	p, e := uuid.Parse(b.Parent)
	c, f := uuid.Parse(b.Child)
	return e == nil && f == nil && p != c && p != uuid.Nil && c != uuid.Nil && p.String() == b.Parent && c.String() == b.Child && branchName.MatchString(b.Name)
}

const markerQuery = "SELECT parent_id,branch_id,name FROM tatnet_mcp.branch"

func (t *Tools) marker(ctx context.Context, id string) (branchMeta, error) {
	rows, err := t.readRows(ctx, id, markerQuery, true)
	if err != nil || len(rows) == 0 {
		return branchMeta{}, err
	}
	r := rows[0]
	if len(rows) != 1 || len(r) != 3 || r[0] == nil || r[1] == nil || r[2] == nil {
		return branchMeta{}, fmt.Errorf("invalid branch metadata")
	}
	b := branchMeta{*r[0], *r[1], *r[2]}
	if !b.valid() || b.Child != id {
		return branchMeta{}, fmt.Errorf("branch identity mismatch")
	}
	return b, nil
}

const historyRows = `SELECT version,name,statements FROM supabase_migrations.schema_migrations ORDER BY version`

func (t *Tools) history(ctx context.Context, id string) ([]change, error) {
	data, err := t.readDocument(ctx, id, "SELECT json_agg(m ORDER BY version)::text FROM ("+historyRows+" LIMIT 101) m")
	if err != nil {
		return nil, err
	}
	out := []change{}
	if len(data) > 0 {
		if err = json.Unmarshal(data, &out); err != nil {
			return nil, err
		}
	}
	if len(out) > 100 {
		return nil, fmt.Errorf("history exceeds 100 migrations")
	}
	for _, c := range out {
		if !migrationVersion.MatchString(c.Version) || len(c.Statements) == 0 || c.Name == "" {
			return nil, fmt.Errorf("missing replayable migration SQL, name or timestamp")
		}
		for _, q := range c.Statements {
			if strings.TrimSpace(q) == "" {
				return nil, fmt.Errorf("empty migration SQL")
			}
		}
	}
	return out, nil
}
func difference(src, dst []change) ([]change, error) {
	out := []change{}
	byVersion := map[string]change{}
	for _, c := range dst {
		byVersion[c.Version] = c
	}
	for _, c := range src {
		old, ok := byVersion[c.Version]
		if !ok {
			out = append(out, c)
			continue
		}
		if old.Name != c.Name || !slices.Equal(old.Statements, c.Statements) {
			return nil, fmt.Errorf("conflicting migration %s", c.Version)
		}
	}
	return out, nil
}
func planBranch(action string, in branchInput, parent, child []change) (branchPlan, error) {
	p := branchPlan{Action: action, Branch: in.branchMeta, Destination: in.Child, Apply: []change{}, Remove: []change{}, Undo: in.Undo, Billing: "Separate database remains billable even after detaching. Manage or delete it at https://min.tatnet.ru/supabase/" + in.Child}
	if !in.valid() || in.Undo != "" && action != "reset_branch" {
		return p, fmt.Errorf("expected distinct canonical UUIDs, a valid name and rollback SQL only for reset")
	}
	ahead, err := difference(child, parent)
	if err != nil {
		return p, err
	}
	behind, _ := difference(parent, child)
	switch action {
	case "create_branch":
		if len(child) != 0 {
			return p, fmt.Errorf("choose a fresh database with empty history")
		}
		p.Apply = parent
	case "merge_branch":
		if len(behind) > 0 {
			return p, fmt.Errorf("parent has new migrations; rebase first")
		}
		p.Destination = in.Parent
		p.Apply = ahead
	case "rebase_branch":
		p.Apply = behind
	case "reset_branch":
		p.Apply = behind
		p.Remove = ahead
		if len(ahead) == 0 && in.Undo != "" {
			return p, fmt.Errorf("no branch changes to undo")
		}
		if len(ahead) > 0 && strings.TrimSpace(in.Undo) == "" && in.Confirmed {
			return p, fmt.Errorf("preview again with explicit inverse SQL for branch-only migrations")
		}
	case "delete_branch": // Only detach. SQL authority never implies infrastructure deletion.
	default:
		return p, fmt.Errorf("unknown operation")
	}
	p.Plan = digest([]any{p, parent, child})
	if in.Confirmed && in.Plan != p.Plan {
		return p, fmt.Errorf("missing or stale plan; preview again")
	}
	return p, nil
}

const migrationDDL = `CREATE SCHEMA IF NOT EXISTS supabase_migrations;
CREATE TABLE IF NOT EXISTS supabase_migrations.schema_migrations(version text PRIMARY KEY,name text,statements text[]);`
const branchDDL = `CREATE SCHEMA IF NOT EXISTS tatnet_mcp;
CREATE TABLE IF NOT EXISTS tatnet_mcp.branch(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),parent_id uuid NOT NULL,branch_id uuid NOT NULL,name text NOT NULL);`

// The platform installs a public RLS event trigger even in a new project.
const emptyPublic = `SELECT EXISTS(
 SELECT FROM pg_catalog.pg_class WHERE relnamespace='public'::regnamespace
 AND relkind IN ('r','p','v','m','f','S')
) OR EXISTS(
 SELECT FROM pg_catalog.pg_proc WHERE pronamespace='public'::regnamespace
 AND NOT (proname='_tatnet_force_rls' AND prorettype='event_trigger'::regtype AND pronargs=0)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_depend WHERE classid='pg_proc'::regclass AND objid=pg_proc.oid AND deptype='e')
)`

// Serialize against apply_migration. Recheck the exact destination snapshot
// under lock. Never re-read SQL from the other project during execution.
func branchScript(p branchPlan, dst []change) (string, error) {
	var s strings.Builder
	s.WriteString("DO $branch$ DECLARE scripts text[]; q text; BEGIN ")
	b := p.Branch
	if p.Destination == b.Child {
		s.WriteString(branchDDL + " LOCK TABLE tatnet_mcp.branch IN ACCESS EXCLUSIVE MODE; ")
		match := "parent_id='" + b.Parent + "' AND branch_id='" + b.Child + "' AND name=" + sqlText(b.Name)
		if p.Action == "create_branch" {
			s.WriteString("IF (" + emptyPublic + ") THEN RAISE EXCEPTION 'expected fresh branch database'; END IF; INSERT INTO tatnet_mcp.branch(parent_id,branch_id,name) VALUES ('" + b.Parent + "','" + b.Child + "'," + sqlText(b.Name) + ");")
		} else {
			s.WriteString("IF NOT EXISTS(SELECT FROM tatnet_mcp.branch WHERE " + match + ") THEN RAISE EXCEPTION 'branch changed'; END IF;")
			if p.Action == "delete_branch" {
				s.WriteString("DELETE FROM tatnet_mcp.branch WHERE " + match + "; END $branch$;")
				return s.String(), nil
			}
		}
	}
	snapshot, _ := json.Marshal(dst)
	s.WriteString(migrationDDL + ` LOCK TABLE supabase_migrations.schema_migrations IN SHARE ROW EXCLUSIVE MODE;
 IF COALESCE((SELECT jsonb_agg(to_jsonb(m) ORDER BY version) FROM (` + historyRows + `) m),'[]'::jsonb) IS DISTINCT FROM ` + sqlText(string(snapshot)) + `::jsonb THEN RAISE EXCEPTION 'destination history changed'; END IF;`)
	if p.Undo != "" {
		s.WriteString("EXECUTE " + sqlText(p.Undo) + ";")
	}
	for _, c := range p.Remove {
		s.WriteString("DELETE FROM supabase_migrations.schema_migrations WHERE version=" + sqlText(c.Version) + ";")
	}
	for _, c := range p.Apply {
		var parts []string
		for _, q := range c.Statements {
			parts = append(parts, sqlText(q))
		}
		s.WriteString("scripts:=ARRAY[" + strings.Join(parts, ",") + "]; INSERT INTO supabase_migrations.schema_migrations(version,name,statements) VALUES (" + sqlText(c.Version) + "," + sqlText(c.Name) + ",scripts); FOREACH q IN ARRAY scripts LOOP EXECUTE q; END LOOP;")
	}
	s.WriteString("END $branch$;")
	if s.Len() > 100000 {
		return "", fmt.Errorf("branch transaction exceeds 100 KB")
	}
	return s.String(), nil
}

func (t *Tools) operateBranch(ctx context.Context, action string, in branchInput) (branchPlan, error) {
	var empty branchPlan
	if !in.valid() {
		return empty, fmt.Errorf("invalid branch or parent")
	}
	for _, id := range []string{in.Parent, in.Child} {
		var db Database
		if err := t.readProject(ctx, projectInput{id}, "", &db); err != nil {
			return empty, err
		}
		if db.ID != id || db.Status != "active" {
			return empty, fmt.Errorf("both projects must be active")
		}
	}
	b, err := t.marker(ctx, in.Child)
	if err != nil {
		return empty, err
	}
	if action == "create_branch" {
		parentMarker, e := t.marker(ctx, in.Parent)
		if e != nil {
			return empty, e
		}
		if parentMarker != (branchMeta{}) {
			return empty, fmt.Errorf("nested branches are not supported")
		}
		if b != (branchMeta{}) {
			return empty, fmt.Errorf("already a branch")
		}
		rows, err := t.readRows(ctx, in.Child, emptyPublic, false)
		if err != nil {
			return empty, err
		}
		if len(rows) != 1 || len(rows[0]) != 1 || rows[0][0] == nil || *rows[0][0] != "f" {
			return empty, fmt.Errorf("choose an empty database")
		}
	} else if b != in.branchMeta {
		return empty, fmt.Errorf("branch not found for this parent and name")
	}
	var parent, child []change
	if action != "delete_branch" {
		parent, err = t.history(ctx, in.Parent)
		if err != nil {
			return empty, err
		}
		child, err = t.history(ctx, in.Child)
		if err != nil {
			return empty, err
		}
	}
	p, err := planBranch(action, in, parent, child)
	if err != nil {
		return empty, err
	}
	if !in.Confirmed {
		return p, nil
	}
	dst := child
	if p.Destination == in.Parent {
		dst = parent
	}
	sql, err := branchScript(p, dst)
	if err != nil {
		return empty, err
	}
	if err = t.writeScript(ctx, p.Destination, sql); err != nil {
		return empty, err
	}
	p.Applied = true
	return p, nil
}

func (t *Tools) registerBranches(s *mcp.Server) {
	for name, desc := range map[string]string{
		"create_branch": "Attach a separate newly provisioned empty database as a branch. Replay migration SQL only, including any seed statements. No row or Storage copy. No purchase.",
		"merge_branch":  "Apply branch-only migrations to the parent after rebase. No row copy. Can destroy parent data.",
		"rebase_branch": "Apply missing parent migrations to the branch, retaining branch changes. Conflicting versions fail.",
		"reset_branch":  "Reset migration history to parent using your reviewed rollback_sql to undo all branch-only migrations. Does not undo untracked edits.",
		"delete_branch": "Detach the branch only. Database and charges remain until separately deleted in the TatNet panel.",
	} {
		add(s, &mcp.Tool{Name: name, Description: desc + " First preview without confirmed. Review all SQL and both IDs with the user, then repeat with plan_id and confirmed=true. Never auto-retry.", Annotations: destructive(name)}, func(ctx context.Context, _ *mcp.CallToolRequest, in branchInput) (*mcp.CallToolResult, branchPlan, error) {
			out, err := t.operateBranch(ctx, name, in)
			return nil, out, err
		})
	}
	add(s, &mcp.Tool{Name: "list_branches", Description: "Find attached branches for a parent within a page of authorized databases (default 10, max 20). Unavailable databases could not be inspected.", Annotations: readOnly("List database branches")}, func(ctx context.Context, _ *mcp.CallToolRequest, in branchList) (*mcp.CallToolResult, branchPage, error) {
		out := branchPage{Data: []branchMeta{}, Unavailable: []string{}}
		if in.Limit == 0 {
			in.Limit = 10
		}
		if in.Offset < 0 || in.Limit < 1 || in.Limit > 20 {
			return nil, out, fmt.Errorf("invalid branch pagination")
		}
		var parent Database
		if err := t.readProject(ctx, in.projectInput, "", &parent); err != nil {
			return nil, out, err
		}
		var page DatabasesOut
		if err := t.databaseRequest(ctx, "GET", fmt.Sprintf("/supabase?offset=%d&limit=%d", in.Offset, in.Limit), nil, &page); err != nil {
			return nil, out, err
		}
		for _, d := range page.Data {
			if d.ID == parent.ID {
				continue
			}
			b, err := t.marker(ctx, d.ID)
			if err != nil {
				out.Unavailable = append(out.Unavailable, d.ID)
				continue
			}
			if b.Parent == parent.ID {
				out.Data = append(out.Data, b)
			}
		}
		if in.Offset+len(page.Data) < page.Count {
			out.Next = in.Offset + len(page.Data)
		}
		return nil, out, nil
	})
}
