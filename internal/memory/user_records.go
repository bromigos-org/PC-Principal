package memory

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// A member's own records: what the memory service keeps under their user id,
// read and erased on their request. The requests follow ECHOMANCER's public
// request models (github.com/bromigos-org/echomancer, src/echomancer/models.py
// at commit 0a7f801: MemoryListRequest, MemoryListResponse, MemoryRecord,
// ScopePurgeRequest, ScopePurgeResponse, PurgeCounts) and routes
// (src/echomancer/routes/memory_provider.py: POST /v1/memories/list with the
// service token; src/echomancer/routes/operator.py: POST /v1/scope/purge with
// the admin operator token, answered 403 unless the service sets
// ECHOMANCER_SCOPE_PURGE_ENABLED=true). Its models refuse unknown fields.

// MaxListPageSize is the largest page POST /v1/memories/list serves.
const MaxListPageSize = 200

// UserRecords reads and erases one member's records. It is kept apart from
// Client so that what only these commands use is not asked of every caller.
type UserRecords interface {
	ListMemories(ctx context.Context, request MemoryListRequest) (MemoryListResponse, error)
	PurgeUser(ctx context.Context, request ScopePurgeRequest) (ScopePurgeResponse, error)
}

// MemoryListRequest lists the records of scope.user_id in scope.tenant_id.
// The service also keeps to scope.space_id: records stamped with another
// space are left out, records with none are listed.
type MemoryListRequest struct {
	Scope    Scope `json:"scope"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

type MemoryRecord struct {
	MemoryID  string     `json:"memory_id"`
	Content   string     `json:"content"`
	Metadata  JsonObject `json:"metadata,omitempty"`
	CreatedAt string     `json:"created_at,omitempty"`
	UpdatedAt string     `json:"updated_at,omitempty"`
}

type MemoryListResponse struct {
	Results  []MemoryRecord `json:"results"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

// ScopePurgeRequest deletes everything written under one user id in one
// tenant, across all its spaces. The service treats a missing dry_run as a
// dry run, so the field is always sent.
type ScopePurgeRequest struct {
	TenantID  string `json:"tenant_id"`
	UserID    string `json:"user_id"`
	DryRun    bool   `json:"dry_run"`
	RequestID string `json:"request_id,omitempty"`
}

// PurgeCounts are the records a purge deletes, or would on a dry run.
type PurgeCounts struct {
	Facts               int `json:"facts"`
	Messages            int `json:"messages"`
	Conversations       int `json:"conversations"`
	Preferences         int `json:"preferences"`
	ReasoningTraces     int `json:"reasoning_traces"`
	ReasoningSteps      int `json:"reasoning_steps"`
	ToolCalls           int `json:"tool_calls"`
	Entities            int `json:"entities"`
	Relations           int `json:"relations"`
	Communities         int `json:"communities"`
	Identities          int `json:"identities"`
	FactsRestored       int `json:"facts_restored"`
	Records             int `json:"records"`
	RecordContradiction int `json:"record_contradictions"`
}

// Remembered is the number of things a member would recognise as remembered
// about them: facts, messages, preferences and typed records.
func (c PurgeCounts) Remembered() int {
	return c.Facts + c.Messages + c.Preferences + c.Records
}

type ScopePurgeResponse struct {
	DryRun   bool        `json:"dry_run"`
	TenantID string      `json:"tenant_id"`
	UserID   string      `json:"user_id,omitempty"`
	Counts   PurgeCounts `json:"counts"`
}

// UserRecordsClient reads a member's records with the memory client's
// service token and erases them with ECHOMANCER's admin operator token.
type UserRecordsClient struct {
	client     *HTTPClient
	adminToken string
}

// NewUserRecords reads and erases through client. Without adminToken it
// erases nothing: PurgeUser answers ErrDisabled.
func NewUserRecords(client *HTTPClient, adminToken string) *UserRecordsClient {
	return &UserRecordsClient{client: client, adminToken: strings.TrimSpace(adminToken)}
}

// LoadAdminTokenFromEnv is ECHOMANCER's admin operator token, from
// ECHOMANCER_ADMIN_OPERATOR_TOKEN. It is new with the member memory commands
// and has no old GNOSIS_* name.
func LoadAdminTokenFromEnv() string {
	return os.Getenv("ECHOMANCER_ADMIN_OPERATOR_TOKEN")
}

// ListMemories lists one page of a member's records with the service token.
func (u *UserRecordsClient) ListMemories(ctx context.Context, request MemoryListRequest) (MemoryListResponse, error) {
	var response MemoryListResponse
	c := u.client
	if c == nil || !c.enabled {
		return response, &Error{Kind: ErrorKindDisabled, Operation: "list memories"}
	}
	if strings.TrimSpace(request.Scope.UserID) == "" {
		return response, &Error{Kind: ErrorKindValidation, Operation: "list memories", Err: fmt.Errorf("no user id")}
	}
	if request.Page < 1 {
		request.Page = 1
	}
	if request.PageSize < 1 || request.PageSize > MaxListPageSize {
		request.PageSize = MaxListPageSize
	}
	if err := c.postJSON(ctx, "/v1/memories/list", request, &response); err != nil {
		return response, fmt.Errorf("list memories: %w", err)
	}
	return response, nil
}

// PurgeUser deletes a member's records with the admin operator token. Without
// that token it does nothing and answers ErrDisabled.
func (u *UserRecordsClient) PurgeUser(ctx context.Context, request ScopePurgeRequest) (ScopePurgeResponse, error) {
	var response ScopePurgeResponse
	c := u.client
	if c == nil || !c.enabled || u.adminToken == "" {
		return response, &Error{Kind: ErrorKindDisabled, Operation: "purge user memories"}
	}
	if strings.TrimSpace(request.TenantID) == "" || strings.TrimSpace(request.UserID) == "" {
		// A purge narrowed by nothing would be the whole tenant's: never send one.
		return response, &Error{Kind: ErrorKindValidation, Operation: "purge user memories", Err: fmt.Errorf("tenant and user id are required")}
	}
	if err := c.postJSONWithToken(ctx, u.adminToken, "/v1/scope/purge", request, &response); err != nil {
		return response, fmt.Errorf("purge user memories: %w", err)
	}
	return response, nil
}
