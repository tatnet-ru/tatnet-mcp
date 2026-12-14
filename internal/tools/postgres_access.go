package tools

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type PgAccessIn struct {
	ProjectID string `json:"project_id"`
	ClusterID string `json:"cluster_id"`
	Action    string `json:"action" jsonschema:"create_user, reset_password, drop_user, create_database, change_owner, drop_database, read_only, read_write or revoke"`
	Name      string `json:"name" jsonschema:"database for database operations, otherwise user login"`
	Owner     string `json:"owner,omitempty" jsonschema:"required for create_database and change_owner"`
	Database  string `json:"database,omitempty" jsonschema:"required for read_only, read_write and revoke (public schema)"`
	Confirm   string `json:"confirm,omitempty" jsonschema:"repeat name after explicit user confirmation for destructive actions"`
}

func accessPath(project, cluster string) (string, error) {
	p, err := uuid.Parse(project)
	if err != nil {
		return "", fmt.Errorf("invalid project UUID")
	}
	c, err := uuid.Parse(cluster)
	if err != nil {
		return "", fmt.Errorf("invalid cluster UUID")
	}
	return "/projects/" + p.String() + "/pg-clusters/" + c.String() + "/access", nil
}

func (t *Tools) registerPgAccess(s *mcp.Server) {
	add(s, &mcp.Tool{Name: "list_postgres_access", Description: "List PostgreSQL users, databases, owners and latest asynchronous operation status.", Annotations: readOnly("PostgreSQL access")}, func(ctx context.Context, _ *mcp.CallToolRequest, in PgClusterIn) (*mcp.CallToolResult, ObjectOut, error) {
		path, err := accessPath(in.ProjectID, in.ClusterID)
		if err != nil {
			return nil, ObjectOut{}, err
		}
		return t.objectRequest(ctx, "GET", path, nil)
	})
	add(s, &mcp.Tool{Name: "change_postgres_access", Description: "Submit one asynchronous PostgreSQL access change. Check the latest access status before retrying. Creation and password reset can return a one-time secret. Confirm every action except creation. Dropping a database permanently deletes its contents. Profiles affect direct public schema grants only.", Annotations: &mcp.ToolAnnotations{Title: "Manage PostgreSQL users and databases", DestructiveHint: ptr(true), OpenWorldHint: ptr(false)}}, t.changePgAccess)
}

func (t *Tools) changePgAccess(ctx context.Context, _ *mcp.CallToolRequest, in PgAccessIn) (*mcp.CallToolResult, ObjectOut, error) {
	path, err := accessPath(in.ProjectID, in.ClusterID)
	if err != nil {
		return nil, ObjectOut{}, err
	}
	if in.Name == "" || (in.Action != "create_user" && in.Action != "create_database" && in.Confirm != in.Name) {
		return nil, ObjectOut{}, fmt.Errorf("confirm target name before changing PostgreSQL access")
	}
	body := map[string]string{"name": in.Name, "action": in.Action}
	if in.Owner != "" {
		body["owner"] = in.Owner
	}
	if in.Database != "" {
		body["database"] = in.Database
	}
	return t.objectRequest(ctx, "POST", path, body)
}
