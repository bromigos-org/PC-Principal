package memory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// userRecordsServer captures one request and answers it. The fields the
// client may send are checked against ECHOMANCER's request models (see
// user_records.go), which refuse unknown fields.
func userRecordsServer(t *testing.T, path string, status int, answer string, got *map[string]any, bearer *string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path {
			t.Fatalf("expected POST %s, got %s %s", path, r.Method, r.URL.Path)
		}
		*bearer = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	return server
}

func onlyKeys(t *testing.T, body map[string]any, allowed ...string) {
	t.Helper()
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
	}
	for key := range body {
		if !known[key] {
			t.Fatalf("field %q is not in the service's request model: %#v", key, body)
		}
	}
}

func TestUserRecords_PurgeUser_sends_the_admin_token_and_a_user_narrowed_request(t *testing.T) {
	// Given
	var body map[string]any
	var bearer string
	server := userRecordsServer(t, "/v1/scope/purge", http.StatusOK, `{"dry_run":false,"tenant_id":"tenant-1","space_id":null,"user_id":"user-1","counts":{"facts":2,"messages":3}}`, &body, &bearer)
	client := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "admin-token")

	// When
	response, err := client.PurgeUser(context.Background(), ScopePurgeRequest{TenantID: "tenant-1", UserID: "user-1", DryRun: false, RequestID: "discord-forget:m-1"})

	// Then
	if err != nil {
		t.Fatalf("expected the purge to succeed, got %v", err)
	}
	if bearer != "Bearer admin-token" {
		t.Fatalf("expected the admin operator token, got %q", bearer)
	}
	onlyKeys(t, body, "tenant_id", "space_id", "user_id", "dry_run", "request_id")
	if body["tenant_id"] != "tenant-1" || body["user_id"] != "user-1" || body["dry_run"] != false || body["request_id"] != "discord-forget:m-1" {
		t.Fatalf("unexpected purge request %#v", body)
	}
	if _, present := body["space_id"]; present {
		t.Fatalf("expected no space narrowing, got %#v", body)
	}
	if response.DryRun || response.Counts.Facts != 2 || response.Counts.Messages != 3 || response.Counts.Remembered() != 5 {
		t.Fatalf("unexpected purge response %#v", response)
	}
}

func TestUserRecords_PurgeUser_always_sends_dry_run(t *testing.T) {
	// Given: the service takes a missing dry_run as true, so false must be sent and true too
	var body map[string]any
	var bearer string
	server := userRecordsServer(t, "/v1/scope/purge", http.StatusOK, `{"dry_run":true,"tenant_id":"tenant-1","user_id":"user-1","counts":{}}`, &body, &bearer)
	client := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "admin-token")

	// When
	_, err := client.PurgeUser(context.Background(), ScopePurgeRequest{TenantID: "tenant-1", UserID: "user-1", DryRun: true})

	// Then
	if err != nil || body["dry_run"] != true {
		t.Fatalf("expected dry_run true to be sent, got %#v (%v)", body, err)
	}
}

func TestUserRecords_PurgeUser_sends_nothing_without_the_admin_token_or_a_user(t *testing.T) {
	// Given
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("expected no request, got %s %s", r.Method, r.URL.Path)
	}))
	t.Cleanup(server.Close)
	noAdmin := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "")
	withAdmin := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "admin-token")
	off := NewUserRecords(NewClient(Config{BaseURL: server.URL, Token: "test-token"}, server.Client()), "admin-token")

	// When
	_, errNoAdmin := noAdmin.PurgeUser(context.Background(), ScopePurgeRequest{TenantID: "tenant-1", UserID: "user-1"})
	_, errOff := off.PurgeUser(context.Background(), ScopePurgeRequest{TenantID: "tenant-1", UserID: "user-1"})
	_, errNoUser := withAdmin.PurgeUser(context.Background(), ScopePurgeRequest{TenantID: "tenant-1", UserID: " "})

	// Then
	if !errors.Is(errNoAdmin, ErrDisabled) || !errors.Is(errOff, ErrDisabled) {
		t.Fatalf("expected ErrDisabled, got %v and %v", errNoAdmin, errOff)
	}
	var memoryErr *Error
	if !errors.As(errNoUser, &memoryErr) || memoryErr.Kind != ErrorKindValidation {
		t.Fatalf("expected a validation error for a blank user, got %v", errNoUser)
	}
}

func TestUserRecords_PurgeUser_maps_a_refusal_to_an_error(t *testing.T) {
	// Given: the service with purge switched off answers 403
	var body map[string]any
	var bearer string
	server := userRecordsServer(t, "/v1/scope/purge", http.StatusForbidden, `{"detail":"Scope purge is disabled by service policy."}`, &body, &bearer)
	client := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "admin-token")

	// When
	_, err := client.PurgeUser(context.Background(), ScopePurgeRequest{TenantID: "tenant-1", UserID: "user-1"})

	// Then
	var memoryErr *Error
	if !errors.As(err, &memoryErr) || memoryErr.Kind != ErrorKindUnauthorized || memoryErr.StatusCode != http.StatusForbidden {
		t.Fatalf("expected an unauthorized error, got %v", err)
	}
}

func TestUserRecords_ListMemories_sends_the_service_token_and_the_scope(t *testing.T) {
	// Given
	var body map[string]any
	var bearer string
	server := userRecordsServer(t, "/v1/memories/list", http.StatusOK, `{"results":[{"memory_id":"m-1","content":"likes chess","metadata":{"user_id":"user-1"},"created_at":"2026-12-01T00:00:00Z","updated_at":null}],"total":1,"page":1,"page_size":25}`, &body, &bearer)
	client := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "admin-token")

	// When
	response, err := client.ListMemories(context.Background(), MemoryListRequest{Scope: testScope(), Page: 1, PageSize: 25})

	// Then
	if err != nil {
		t.Fatalf("expected the list to succeed, got %v", err)
	}
	if bearer != "Bearer test-token" {
		t.Fatalf("expected the service token, got %q", bearer)
	}
	onlyKeys(t, body, "scope", "filters", "page", "page_size", "as_of")
	scope, _ := body["scope"].(map[string]any)
	if scope["user_id"] != testScope().UserID || body["page"] != float64(1) || body["page_size"] != float64(25) {
		t.Fatalf("unexpected list request %#v", body)
	}
	if len(response.Results) != 1 || response.Results[0].Content != "likes chess" || response.Total != 1 {
		t.Fatalf("unexpected list response %#v", response)
	}
}

func TestUserRecords_ListMemories_keeps_the_page_size_within_the_services_limit(t *testing.T) {
	// Given
	var body map[string]any
	var bearer string
	server := userRecordsServer(t, "/v1/memories/list", http.StatusOK, `{"results":[],"total":0,"page":1,"page_size":200}`, &body, &bearer)
	client := NewUserRecords(NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "test-token"}, server.Client()), "")

	// When
	_, err := client.ListMemories(context.Background(), MemoryListRequest{Scope: testScope(), PageSize: 5000})

	// Then
	if err != nil || body["page_size"] != float64(MaxListPageSize) || body["page"] != float64(1) {
		t.Fatalf("expected page 1 of at most %d, got %#v (%v)", MaxListPageSize, body, err)
	}
}

func TestUserRecords_ListMemories_when_memory_is_off_is_ErrDisabled(t *testing.T) {
	client := NewUserRecords(NewClient(Config{}, nil), "")
	if _, err := client.ListMemories(context.Background(), MemoryListRequest{Scope: testScope()}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled, got %v", err)
	}
}

func TestUserRecords_LoadConfigFromEnv_reads_the_admin_operator_token(t *testing.T) {
	t.Setenv("ECHOMANCER_ADMIN_OPERATOR_TOKEN", "admin-token")
	if got := LoadAdminTokenFromEnv(); got != "admin-token" {
		t.Fatalf("expected the admin operator token from the environment, got %q", got)
	}
}
