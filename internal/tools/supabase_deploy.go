package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deployEdgeInput struct {
	edgeInput
	Files      map[string]string `json:"files" jsonschema:"Complete source file map from relative paths to UTF-8 content. At most 64 files and 500000 bytes. Never include secret values."`
	Entrypoint string            `json:"entrypoint_path,omitempty" jsonschema:"Exact path in files. Defaults to index.ts."`
	Replace    bool              `json:"replace,omitempty" jsonschema:"Set true only to replace an existing function with the user's approval. Omitted files are removed."`
}

type edgeBuildInput struct {
	edgeInput
	BuildID string `json:"build_id" jsonschema:"Build UUID returned by deploy_edge_function"`
}

type edgeBuild struct {
	BuildID string `json:"build_id"`
	Slug    string `json:"slug"`
	Status  string `json:"status"`
}

func edgePath(in edgeInput) (string, error) {
	id, err := uuid.Parse(in.DatabaseID)
	if err != nil || len(in.Slug) > 64 || !edgeSlug.MatchString(in.Slug) {
		return "", fmt.Errorf("provide a database UUID and valid function slug of up to 64 characters")
	}
	return "/supabase/" + id.String() + "/functions/" + in.Slug, nil
}

func (t *Tools) registerEdgeDeployment(s *mcp.Server, allowWrite bool) {
	add(s, &mcp.Tool{Name: "get_edge_function_build", Description: "Check one Edge Function build by slug and build_id. Requires deployment permission.", Annotations: readOnly("Check Edge Function build")}, func(ctx context.Context, _ *mcp.CallToolRequest, in edgeBuildInput) (*mcp.CallToolResult, edgeBuild, error) {
		var out edgeBuild
		path, err := edgePath(in.edgeInput)
		if err != nil {
			return nil, out, err
		}
		id, err := uuid.Parse(in.BuildID)
		if err != nil {
			return nil, out, fmt.Errorf("build_id must be a UUID")
		}
		err = t.databaseRequest(ctx, "GET", path+"/builds/"+id.String(), nil, &out)
		return nil, out, err
	})
	if !allowWrite {
		return
	}
	add(s, &mcp.Tool{Name: "deploy_edge_function", Description: "Queue creation or full replacement of an Edge Function. Deployed code can use project secrets and the service key. Requires explicit deployment consent and user confirmation. Never automatically retry. Check the returned build_id for completion.", Annotations: &mcp.ToolAnnotations{Title: "Deploy Edge Function", DestructiveHint: ptr(true), OpenWorldHint: ptr(true)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in deployEdgeInput) (*mcp.CallToolResult, edgeBuild, error) {
		var out edgeBuild
		path, err := edgePath(in.edgeInput)
		if err != nil {
			return nil, out, err
		}
		if in.Entrypoint == "" {
			in.Entrypoint = "index.ts"
		}
		if _, ok := in.Files[in.Entrypoint]; !ok || len(in.Files) > 64 {
			return nil, out, fmt.Errorf("include entrypoint_path in files and submit at most 64 files")
		}
		size := 0
		for name, src := range in.Files {
			size += len(src)
			if size > 500000 {
				return nil, out, fmt.Errorf("source exceeds 500 KB")
			}
			if strings.ContainsAny(name, "\\\x00") || strings.TrimSpace(name) != name {
				return nil, out, fmt.Errorf("invalid file path")
			}
			for _, p := range strings.Split(name, "/") {
				if p == "" || p == "." || p == ".." {
					return nil, out, fmt.Errorf("file paths must be relative without traversal")
				}
			}
		}
		err = t.databaseRequest(ctx, "POST", path+"/deploy", map[string]any{"entrypoint_path": in.Entrypoint, "files": in.Files, "replace": in.Replace}, &out)
		if err != nil {
			return nil, edgeBuild{}, fmt.Errorf("deployment request failed, do not automatically retry: %w", err)
		}
		return nil, out, nil
	})
}
