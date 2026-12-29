package tools

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type studioInput struct {
	DatabaseID string `json:"database_id" jsonschema:"Database UUID from list_databases"`
	CheckOnly  bool   `json:"check_only,omitempty" jsonschema:"Only check readiness without starting Studio"`
}

type studioResult struct {
	Status    string `json:"status"`
	StudioURL string `json:"studio_url,omitempty"`
}

func (t *Tools) registerStudio(s *mcp.Server) {
	add(s, &mcp.Tool{
		Name:        "open_studio",
		Description: "Start Supabase Studio for the selected database and return a browser link. Requires explicit Studio consent. If preparing, check again with check_only=true. Give the user the running link to sign in privately. Never request credentials.",
		Annotations: additive("Open Supabase Studio", false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in studioInput) (*mcp.CallToolResult, studioResult, error) {
		out, err := t.prepareStudio(ctx, in)
		return nil, out, err
	})
	t.registerSecretEntry(s)
}

func (t *Tools) prepareStudio(ctx context.Context, in studioInput) (studioResult, error) {
	var out studioResult
	id, err := uuid.Parse(in.DatabaseID)
	if err != nil {
		return out, fmt.Errorf("database_id must be a UUID")
	}
	path := "/supabase/" + id.String() + "/studio"
	if in.CheckOnly {
		path += "?check_only=true"
	}
	err = t.databaseRequest(ctx, "POST", path, nil, &out)
	if err != nil {
		return studioResult{}, err
	}
	if out.Status != "running" {
		out.StudioURL = ""
	}
	return out, nil
}
