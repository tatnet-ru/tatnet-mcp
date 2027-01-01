package tools

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type feedbackSubmission struct {
	Feedback  string  `json:"feedback" jsonschema:"Exact user-approved text about TatNet Supabase tools or documentation, 1 to 1000 characters"`
	ProjectID *string `json:"project_id,omitempty" jsonschema:"Optional authorized TatNet database UUID. Omit for general feedback."`
}
type feedbackReceipt struct {
	Token string `json:"delete_token"`
}
type feedbackRemoval struct {
	feedbackReceipt
	ProjectID *string `json:"project_id,omitempty" jsonschema:"Same database UUID as at submission. Omit for general feedback."`
}
type feedbackResult struct {
	Deleted bool `json:"deleted"`
}

func validFeedbackProject(id *string) bool {
	if id == nil {
		return true
	}
	u, err := uuid.Parse(*id)
	return err == nil && u != uuid.Nil && strings.EqualFold(u.String(), *id)
}

func (t *Tools) registerFeedback(s *mcp.Server) {
	submit := additive("Send feedback to TatNet", false)
	submit.OpenWorldHint = ptr(true)
	add(s, &mcp.Tool{Name: "submit_feedback", Description: "Send feedback to the TatNet Supabase team only when requested or explicitly approved. Never include secrets, personal data, logs, database contents or chat history. Show the user the delete_token and retain the same project selection for removal. Never retry automatically.", Annotations: submit}, func(ctx context.Context, _ *mcp.CallToolRequest, in feedbackSubmission) (*mcp.CallToolResult, feedbackReceipt, error) {
		var out feedbackReceipt
		in.Feedback = strings.TrimSpace(in.Feedback)
		if in.Feedback == "" || utf8.RuneCountInString(in.Feedback) > 1000 || !validFeedbackProject(in.ProjectID) {
			return nil, out, fmt.Errorf("expected 1–1000 characters and an optional project UUID")
		}
		err := t.databaseRequest(ctx, "POST", "/supabase/feedback", in, &out)
		if err == nil && !validFeedbackProject(&out.Token) {
			return nil, feedbackReceipt{}, fmt.Errorf("invalid feedback receipt, do not resubmit automatically")
		}
		return nil, out, err
	})
	remove := destructive("Delete TatNet feedback")
	remove.OpenWorldHint = ptr(true)
	add(s, &mcp.Tool{Name: "delete_feedback", Description: "Remove your TatNet feedback by delete_token using the same account, author and optional project_id. Only on request. Returns deleted=false if no matching feedback exists.", Annotations: remove}, func(ctx context.Context, _ *mcp.CallToolRequest, in feedbackRemoval) (*mcp.CallToolResult, feedbackResult, error) {
		var out feedbackResult
		id, err := uuid.Parse(in.Token)
		if err != nil || id.Version() != 4 || !validFeedbackProject(&in.Token) || !validFeedbackProject(in.ProjectID) {
			return nil, out, fmt.Errorf("expected the original delete_token and matching optional project UUID")
		}
		err = t.databaseRequest(ctx, "POST", "/supabase/feedback/delete", in, &out)
		return nil, out, err
	})
}
