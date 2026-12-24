package commands

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// echomancerStandIn stands in for the two ECHOMANCER routes the member memory
// commands call, and refuses what the real service refuses. Where each rule
// comes from (github.com/bromigos-org/echomancer at commit 0a7f801, read
// 2026-12-24):
//
//   - POST /v1/memories/list (src/echomancer/routes/memory_provider.py,
//     list_memories, lines 159-173): the service token only (auth.py
//     resolve_memory_caller: any other bearer is 401 "invalid bearer token");
//     the body is MemoryListRequest (models.py:693-698): unknown fields refused
//     (ContractModel extra="forbid", models.py:38-43), a scope (MemoryScope,
//     models.py:107-115) whose tenant_id, space_id, agent_id, session_id and
//     user_id are each a required string of at least one character and whose
//     visibility is one of MemoryVisibility (models.py:46-53), page >= 1,
//     1 <= page_size <= 200, else 422; a tenant other than the deployment's is
//     403 (auth.py:113-118 require_scope compares scope.tenant_id with the
//     authenticator's tenant_id, which is ECHOMANCER_TENANT_ID, auth.py:152). It answers the
//     records whose metadata has the scope's tenant_id and user_id, and the
//     scope's space_id or none (memory_provider.py memory_matches_scope,
//     space_matches).
//   - POST /v1/scope/purge (src/echomancer/routes/operator.py, purge_scope):
//     the admin operator token only (auth.py require_admin_operator: none is
//     401, another token 403); body ScopePurgeRequest (models.py): unknown
//     fields refused, tenant_id required, space_id and/or user_id required,
//     dry_run defaults to true, request_id at most 128 chars, else 422; 403
//     unless ECHOMANCER_SCOPE_PURGE_ENABLED (_require_scope_purge_enabled);
//     403 for another tenant (auth.py:120-125 require_tenant compares the
//     body's tenant_id with ECHOMANCER_TENANT_ID; the token does not carry a
//     tenant). It deletes every record whose
//     stored scope has that tenant and user (and space, when given)
//     (scope_purge.py) and answers {dry_run, tenant_id, space_id, user_id,
//     counts}.
//
// testdata/echomancer_recorded.json holds the real service's answers to 44
// requests, recorded from that commit; TestEchomancerStandIn_answers_like_the_recorded_service
// replays each one here and requires the same status.
type echomancerStandIn struct {
	serviceToken string
	adminToken   string
	tenantID     string
	purgeEnabled bool
	mu           sync.Mutex
	records      []standInRecord
	requests     []standInRequest
}

type standInRecord struct {
	ID       string
	Content  string
	Kind     string // "messages" or "facts": the purge count it adds to
	TenantID string
	UserID   string
	SpaceID  string // "" for a record stamped with no space
}

type standInRequest struct {
	Path   string
	Bearer string
	Status int
	Body   map[string]any
}

func newEchomancerStandIn(t *testing.T, records ...standInRecord) (*echomancerStandIn, string) {
	t.Helper()
	standIn := &echomancerStandIn{serviceToken: "service-token", adminToken: "operator-token", tenantID: "bromigos", purgeEnabled: true, records: records}
	server := httptest.NewServer(http.HandlerFunc(standIn.serve))
	t.Cleanup(server.Close)
	return standIn, server.URL
}

func (e *echomancerStandIn) remaining() []standInRecord {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]standInRecord(nil), e.records...)
}

func (e *echomancerStandIn) seen() []standInRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]standInRequest(nil), e.requests...)
}

func (e *echomancerStandIn) serve(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	bearer := ""
	if auth := r.Header.Get("Authorization"); len(auth) > len("Bearer ") && auth[:len("Bearer ")] == "Bearer " {
		bearer = auth[len("Bearer "):]
	}
	var raw bytes.Buffer
	_, _ = raw.ReadFrom(r.Body)
	body := map[string]any{}
	decodeErr := json.Unmarshal(raw.Bytes(), &body)
	status, answer := e.route(r, bearer, body, decodeErr)
	e.requests = append(e.requests, standInRequest{Path: r.URL.Path, Bearer: bearer, Status: status, Body: body})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(answer)
}

func detail(text string) map[string]any { return map[string]any{"detail": text} }

func (e *echomancerStandIn) route(r *http.Request, bearer string, body map[string]any, decodeErr error) (int, any) {
	switch {
	case r.URL.Path == "/v1/memories/list", r.URL.Path == "/v1/scope/purge":
	case strings.HasPrefix(r.URL.Path, "/v1/memories/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/v1/memories/"), "/"):
		// /v1/memories/{memory_id} is served for PATCH and DELETE only
		// (memory_provider.py:230-250), so a POST there is 405.
		return http.StatusMethodNotAllowed, detail("Method Not Allowed")
	default:
		return http.StatusNotFound, detail("Not Found")
	}
	if r.Method != http.MethodPost {
		return http.StatusMethodNotAllowed, detail("Method Not Allowed")
	}
	if r.URL.Path == "/v1/memories/list" {
		if bearer != e.serviceToken {
			return http.StatusUnauthorized, detail("invalid bearer token")
		}
		if decodeErr != nil {
			return http.StatusUnprocessableEntity, detail("invalid JSON")
		}
		return e.list(body)
	}
	if bearer == "" {
		return http.StatusUnauthorized, detail("invalid bearer token")
	}
	if bearer != e.adminToken {
		return http.StatusForbidden, detail("operator token class is not authorized")
	}
	if decodeErr != nil {
		return http.StatusUnprocessableEntity, detail("invalid JSON")
	}
	return e.purge(body)
}

func onlyFields(body map[string]any, allowed ...string) bool {
	known := map[string]bool{}
	for _, name := range allowed {
		known[name] = true
	}
	for name := range body {
		if !known[name] {
			return false
		}
	}
	return true
}

func nonEmptyString(body map[string]any, name string) (string, bool) {
	value, ok := body[name].(string)
	return value, ok && value != ""
}

// optionalString is absent, null, or a non-empty string.
func optionalString(body map[string]any, name string, maxLen int) (string, bool) {
	value, present := body[name]
	if !present || value == nil {
		return "", true
	}
	text, ok := value.(string)
	if !ok || text == "" || (maxLen > 0 && len(text) > maxLen) {
		return "", false
	}
	return text, true
}

func intField(body map[string]any, name string, fallback int) (int, bool) {
	value, present := body[name]
	if !present {
		return fallback, true
	}
	number, ok := value.(float64)
	if !ok || number != float64(int(number)) {
		return 0, false
	}
	return int(number), true
}

var visibilities = map[string]bool{"private_user": true, "agent_private": true, "agent_shared": true, "channel": true, "guild": true, "tenant": true, "global": true}

func (e *echomancerStandIn) list(body map[string]any) (int, any) {
	if !onlyFields(body, "scope", "filters", "page", "page_size", "as_of") {
		return http.StatusUnprocessableEntity, detail("extra fields not permitted")
	}
	scope, ok := body["scope"].(map[string]any)
	if !ok || !onlyFields(scope, "tenant_id", "space_id", "agent_id", "session_id", "user_id", "visibility", "guild_id", "channel_id") {
		return http.StatusUnprocessableEntity, detail("invalid scope")
	}
	values := map[string]string{}
	for _, name := range []string{"tenant_id", "space_id", "agent_id", "session_id", "user_id", "visibility"} {
		value, ok := nonEmptyString(scope, name)
		if !ok {
			return http.StatusUnprocessableEntity, detail("scope." + name + " is required")
		}
		values[name] = value
	}
	if !visibilities[values["visibility"]] {
		return http.StatusUnprocessableEntity, detail("invalid visibility")
	}
	for _, name := range []string{"guild_id", "channel_id"} {
		if _, ok := optionalString(scope, name, 0); !ok {
			return http.StatusUnprocessableEntity, detail("scope." + name + " must be a non-empty string")
		}
	}
	page, okPage := intField(body, "page", 1)
	pageSize, okSize := intField(body, "page_size", 50)
	if !okPage || !okSize || page < 1 || pageSize < 1 || pageSize > 200 {
		return http.StatusUnprocessableEntity, detail("invalid page")
	}
	if values["tenant_id"] != e.tenantID {
		return http.StatusForbidden, detail("scope is not authorized for this token")
	}
	matched := []map[string]any{}
	for _, record := range e.records {
		if record.TenantID == values["tenant_id"] && record.UserID == values["user_id"] && (record.SpaceID == "" || record.SpaceID == values["space_id"]) {
			matched = append(matched, map[string]any{"memory_id": record.ID, "content": record.Content, "metadata": map[string]any{"tenant_id": record.TenantID, "user_id": record.UserID}})
		}
	}
	start := min((page-1)*pageSize, len(matched))
	end := min(start+pageSize, len(matched))
	return http.StatusOK, map[string]any{"results": matched[start:end], "total": len(matched), "page": page, "page_size": pageSize}
}

func (e *echomancerStandIn) purge(body map[string]any) (int, any) {
	if !onlyFields(body, "tenant_id", "space_id", "user_id", "dry_run", "request_id") {
		return http.StatusUnprocessableEntity, detail("extra fields not permitted")
	}
	tenantID, ok := nonEmptyString(body, "tenant_id")
	if !ok {
		return http.StatusUnprocessableEntity, detail("tenant_id is required")
	}
	spaceID, okSpace := optionalString(body, "space_id", 0)
	userID, okUser := optionalString(body, "user_id", 0)
	_, okRequest := optionalString(body, "request_id", 128)
	if !okSpace || !okUser || !okRequest {
		return http.StatusUnprocessableEntity, detail("invalid field")
	}
	dryRun := true
	if value, present := body["dry_run"]; present {
		flag, ok := value.(bool)
		if !ok {
			return http.StatusUnprocessableEntity, detail("dry_run must be a boolean")
		}
		dryRun = flag
	}
	if spaceID == "" && userID == "" {
		return http.StatusUnprocessableEntity, detail("scope purge requires space_id and/or user_id")
	}
	if !e.purgeEnabled {
		return http.StatusForbidden, detail("Scope purge is disabled by service policy.")
	}
	if tenantID != e.tenantID {
		return http.StatusForbidden, detail("scope is not authorized for this token")
	}
	counts := map[string]int{"facts": 0, "messages": 0}
	kept := e.records[:0:0]
	for _, record := range e.records {
		hit := record.TenantID == tenantID && (userID == "" || record.UserID == userID) && (spaceID == "" || record.SpaceID == spaceID)
		if hit {
			counts[record.Kind]++
		}
		if !hit || dryRun {
			kept = append(kept, record)
		}
	}
	e.records = kept
	answer := map[string]any{"dry_run": dryRun, "tenant_id": tenantID, "space_id": nil, "user_id": nil, "counts": counts}
	if spaceID != "" {
		answer["space_id"] = spaceID
	}
	if userID != "" {
		answer["user_id"] = userID
	}
	return http.StatusOK, answer
}
