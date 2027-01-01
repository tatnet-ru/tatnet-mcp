package tools

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type organization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type organizations struct {
	Data []organization `json:"data"`
}
type organizationInput struct {
	ID string `json:"organization_id"`
}
type costInput struct {
	Tier string `json:"tier" jsonschema:"free or pro. No automatic upgrade."`
}
type projectCost struct {
	OrganizationID string `json:"organization_id"`
	Tier           string `json:"tier"`
	Monthly        string `json:"monthly_rub"`
	Hourly         string `json:"hourly_rub"`
}
type purchaseDetails struct {
	OrganizationID string `json:"organization_id"`
	Name           string `json:"name" jsonschema:"New database name up to 63 characters"`
	Tier           string `json:"tier"`
}
type costApproval struct {
	purchaseDetails
	Monthly   string `json:"monthly_rub" jsonschema:"Exact monthly_rub from get_cost"`
	Confirmed bool   `json:"confirmed" jsonschema:"True only after the user explicitly accepts the quoted price"`
}
type costTicket struct {
	ID      string `json:"confirm_cost_id"`
	Expires string `json:"expires_at"`
}
type createInput struct {
	purchaseDetails
	Ticket string `json:"confirm_cost_id"`
}
type lifecycleInput struct {
	projectInput
	Confirmed bool `json:"confirmed" jsonschema:"Only after user approval"`
}

func (t *Tools) registerManagement(s *mcp.Server, write bool) {
	add(s, &mcp.Tool{Name: "list_organizations", Description: "List the single TatNet account authorized for this connection.", Annotations: readOnly("List organizations")}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, organizations, error) {
		var org organization
		if err := t.databaseRequest(ctx, "GET", "/supabase/account", nil, &org); err != nil {
			return nil, organizations{}, err
		}
		return nil, organizations{Data: []organization{org}}, nil
	})
	add(s, &mcp.Tool{Name: "get_organization", Description: "Get the connected account by ID. Does not expose billing data.", Annotations: readOnly("Get organization")}, func(ctx context.Context, _ *mcp.CallToolRequest, in organizationInput) (*mcp.CallToolResult, organization, error) {
		var org organization
		if err := t.databaseRequest(ctx, "GET", "/supabase/account", nil, &org); err != nil {
			return nil, organization{}, err
		}
		if org.ID != in.ID {
			return nil, organization{}, fmt.Errorf("organization not available")
		}
		return nil, org, nil
	})
	add(s, &mcp.Tool{Name: "get_cost", Description: "Quote database cost in RUB for this account. Pro is billed hourly. Free is subject to quota. Requires creation permission.", Annotations: readOnly("Quote database cost")}, func(ctx context.Context, _ *mcp.CallToolRequest, in costInput) (*mcp.CallToolResult, projectCost, error) {
		var out projectCost
		if in.Tier != "pro" && in.Tier != "free" {
			return nil, out, fmt.Errorf("choose free or pro")
		}
		err := t.databaseRequest(ctx, "GET", "/supabase/cost?tier="+in.Tier, nil, &out)
		return nil, out, err
	})
	if !write {
		return
	}
	add(s, &mcp.Tool{Name: "confirm_cost", Description: "After explicit user approval of name, account, tier, monthly price and hourly billing, request a single-use confirmation valid for 5 minutes. Does not create a database.", Annotations: additive("Confirm database cost", false)}, func(ctx context.Context, _ *mcp.CallToolRequest, in costApproval) (*mcp.CallToolResult, costTicket, error) {
		var out costTicket
		if !in.Confirmed {
			return nil, out, fmt.Errorf("explicit user confirmation required")
		}
		err := t.databaseRequest(ctx, "POST", "/supabase/confirm-cost", in, &out)
		return nil, out, err
	})
	add(s, &mcp.Tool{Name: "create_project", Description: "Create a standalone database using the exact approved name, organization, tier and one-use confirm_cost_id. Pro incurs hourly charges. Never retry automatically. To access its data reconnect and select the new database.", Annotations: &mcp.ToolAnnotations{Title: "Create Supabase database", DestructiveHint: ptr(true), OpenWorldHint: ptr(false)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in createInput) (*mcp.CallToolResult, Database, error) {
		var out Database
		if _, err := uuid.Parse(in.Ticket); err != nil {
			return nil, out, fmt.Errorf("confirm_cost_id required")
		}
		err := t.databaseRequest(ctx, "POST", "/supabase", in, &out)
		return nil, out, err
	})
	for _, op := range []struct{ name, desc string }{{"pause", "Pause the database. All linked apps lose database access. Do not promise billing stops."}, {"restore", "Resume a paused database. This does not restore a backup."}} {
		add(s, &mcp.Tool{Name: op.name + "_project", Description: op.desc + " Confirm the selected database with the user. Requires lifecycle access.", Annotations: destructive(op.name + " Supabase database")}, func(ctx context.Context, _ *mcp.CallToolRequest, in lifecycleInput) (*mcp.CallToolResult, Database, error) {
			var out Database
			id, err := uuid.Parse(in.DatabaseID)
			if err != nil || !in.Confirmed {
				return nil, out, fmt.Errorf("database UUID and explicit confirmation required")
			}
			err = t.databaseRequest(ctx, "POST", "/supabase/"+id.String()+"/lifecycle/"+op.name, nil, &out)
			return nil, out, err
		})
	}
}

type secretInput struct {
	studioInput
	Name string `json:"name" jsonschema:"Environment variable name only. Never provide a value."`
}
type secretEntry struct {
	Status string `json:"status"`
	Name   string `json:"name"`
	URL    string `json:"entry_url,omitempty"`
}

var envName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,254}$")

func (t *Tools) registerSecretEntry(s *mcp.Server) {
	add(s, &mcp.Tool{Name: "create_edge_function_secret", Description: "Request private entry of an Edge Function secret in Studio. Return the link and name for the user to enter and save there. Does not save a value itself. Never ask for a secret in chat. Requires Studio access.", Annotations: additive("Open private secret entry", false)}, func(ctx context.Context, _ *mcp.CallToolRequest, in secretInput) (*mcp.CallToolResult, secretEntry, error) {
		var out secretEntry
		if !envName.MatchString(in.Name) || strings.HasPrefix(in.Name, "SUPABASE_") {
			return nil, out, fmt.Errorf("invalid or reserved variable name")
		}
		studio, err := t.prepareStudio(ctx, in.studioInput)
		if err != nil {
			return nil, out, err
		}
		out.Status, out.Name = studio.Status, in.Name
		if studio.Status == "running" && studio.StudioURL != "" {
			out.Status = "awaiting_user_input"
			out.URL = studio.StudioURL + "/project/default/functions/secrets"
		}
		return nil, out, nil
	})
}
