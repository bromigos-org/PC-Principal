package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The reasoning bodies the client sends are checked against the request
// models of the memory service (testdata/reasoning_request_shapes.json). The
// service refuses a body that breaks them, and the bot only logs the refusal,
// so a mismatch shows nowhere but in these tests.

type fieldRule struct {
	Type      string   `json:"type"`
	Required  bool     `json:"required"`
	Nullable  bool     `json:"nullable"`
	MinLength int      `json:"min_length"`
	Minimum   *float64 `json:"minimum"`
	Maximum   *float64 `json:"maximum"`
	Enum      []string `json:"enum"`
	Shape     string   `json:"shape"`
	Items     string   `json:"items"`
}

type requestShapes struct {
	Shapes   map[string]map[string]fieldRule `json:"shapes"`
	Requests map[string]map[string]fieldRule `json:"requests"`
}

func loadRequestShapes(t *testing.T) requestShapes {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "reasoning_request_shapes.json"))
	if err != nil {
		t.Fatalf("read request shapes: %v", err)
	}
	var shapes requestShapes
	if err := json.Unmarshal(raw, &shapes); err != nil {
		t.Fatalf("decode request shapes: %v", err)
	}
	return shapes
}

var reasoningRoutes = []struct {
	pattern *regexp.Regexp
	route   string
}{
	{regexp.MustCompile(`^/v1/reasoning/traces$`), "POST /v1/reasoning/traces"},
	{regexp.MustCompile(`^/v1/reasoning/traces/[^/]+/steps$`), "POST /v1/reasoning/traces/{trace_id}/steps"},
	{regexp.MustCompile(`^/v1/reasoning/steps/[^/]+/tool-calls$`), "POST /v1/reasoning/steps/{step_id}/tool-calls"},
	{regexp.MustCompile(`^/v1/reasoning/traces/[^/]+/complete$`), "POST /v1/reasoning/traces/{trace_id}/complete"},
	{regexp.MustCompile(`^/v1/reasoning/context$`), "POST /v1/reasoning/context"},
}

func routeFor(method, path string) string {
	if method != http.MethodPost {
		return ""
	}
	for _, candidate := range reasoningRoutes {
		if candidate.pattern.MatchString(path) {
			return candidate.route
		}
	}
	return ""
}

// violations lists every way body breaks the fields of one model.
func (s requestShapes) violations(where string, body map[string]any, fields map[string]fieldRule) []string {
	var found []string
	for name, value := range body {
		rule, known := fields[name]
		if !known {
			found = append(found, fmt.Sprintf("%s.%s: unknown field", where, name))
			continue
		}
		found = append(found, s.valueViolations(where+"."+name, value, rule)...)
	}
	for name, rule := range fields {
		if _, present := body[name]; rule.Required && !present {
			found = append(found, fmt.Sprintf("%s.%s: missing", where, name))
		}
	}
	sort.Strings(found)
	return found
}

func (s requestShapes) valueViolations(where string, value any, rule fieldRule) []string {
	if value == nil {
		if rule.Nullable || rule.Type == "any" {
			return nil
		}
		return []string{where + ": null is refused"}
	}
	switch rule.Type {
	case "any":
		return nil
	case "string":
		text, ok := value.(string)
		if !ok {
			return []string{where + ": not a string"}
		}
		if len(text) < rule.MinLength {
			return []string{where + ": too short"}
		}
		if len(rule.Enum) > 0 && !contains(rule.Enum, text) {
			return []string{where + ": not one of " + strings.Join(rule.Enum, ", ")}
		}
	case "integer":
		number, ok := value.(float64)
		if !ok || number != float64(int64(number)) {
			return []string{where + ": not an integer"}
		}
		if (rule.Minimum != nil && number < *rule.Minimum) || (rule.Maximum != nil && number > *rule.Maximum) {
			return []string{where + ": out of range"}
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return []string{where + ": not a boolean"}
		}
	case "object":
		if _, ok := value.(map[string]any); !ok {
			return []string{where + ": not an object"}
		}
	case "shape":
		object, ok := value.(map[string]any)
		if !ok {
			return []string{where + ": not an object"}
		}
		return s.violations(where, object, s.Shapes[rule.Shape])
	case "array":
		items, ok := value.([]any)
		if !ok {
			return []string{where + ": not a list"}
		}
		var found []string
		for i, item := range items {
			object, ok := item.(map[string]any)
			if !ok {
				found = append(found, fmt.Sprintf("%s[%d]: not an object", where, i))
				continue
			}
			found = append(found, s.violations(fmt.Sprintf("%s[%d]", where, i), object, s.Shapes[rule.Items])...)
		}
		return found
	default:
		return []string{where + ": unknown rule type " + rule.Type}
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// shapeCheckingServer answers every reasoning route and records, per route,
// what was wrong with the body it received.
func shapeCheckingServer(t *testing.T, shapes requestShapes) (*httptest.Server, map[string][]string) {
	t.Helper()
	problems := map[string][]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := routeFor(r.Method, r.URL.Path)
		if route == "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			problems[route] = append(problems[route], "body is not a JSON object")
		} else {
			problems[route] = append(problems[route], shapes.violations("body", body, shapes.Requests[route])...)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(route, "/v1/reasoning/traces"):
			_, _ = w.Write([]byte(`{"trace_id":"trace-1","session_id":"session-1","task":"answer"}`))
		case strings.HasSuffix(route, "/steps"):
			_, _ = w.Write([]byte(`{"step_id":"step-1","trace_id":"trace-1","step_number":1}`))
		case strings.HasSuffix(route, "/tool-calls"):
			_, _ = w.Write([]byte(`{"tool_call_id":"tool-1","trace_id":"trace-1","step_id":"step-1"}`))
		case strings.HasSuffix(route, "/complete"):
			_, _ = w.Write([]byte(`{"trace_id":"trace-1"}`))
		default:
			_, _ = w.Write([]byte(`{"context":"none","traces":[]}`))
		}
	}))
	t.Cleanup(server.Close)
	return server, problems
}

func sendEveryReasoningRequest(t *testing.T, client *HTTPClient, start ReasoningTraceStartRequest, step ReasoningStepRequest, toolCall ReasoningToolCallRequest, complete ReasoningTraceCompleteRequest, reasoningContext ReasoningContextRequest) {
	t.Helper()
	ctx := context.Background()
	if _, err := client.StartReasoningTrace(ctx, start); err != nil {
		t.Fatalf("start trace: %v", err)
	}
	if _, err := client.AddReasoningStep(ctx, step); err != nil {
		t.Fatalf("add step: %v", err)
	}
	if _, err := client.RecordReasoningToolCall(ctx, toolCall); err != nil {
		t.Fatalf("record tool call: %v", err)
	}
	if _, err := client.CompleteReasoningTrace(ctx, complete); err != nil {
		t.Fatalf("complete trace: %v", err)
	}
	if _, err := client.GetReasoningContext(ctx, reasoningContext); err != nil {
		t.Fatalf("reasoning context: %v", err)
	}
}

func assertNoShapeProblems(t *testing.T, problems map[string][]string) {
	t.Helper()
	if len(problems) != len(reasoningRoutes) {
		t.Fatalf("expected a request on each of the %d reasoning routes, got %d", len(reasoningRoutes), len(problems))
	}
	for route, found := range problems {
		if len(found) > 0 {
			t.Errorf("%s: the memory service would refuse this body:\n  %s", route, strings.Join(found, "\n  "))
		}
	}
}

func TestReasoningRequests_fullyFilled_matchTheServiceModels(t *testing.T) {
	// Given
	shapes := loadRequestShapes(t)
	server, problems := shapeCheckingServer(t, shapes)
	client := NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "placeholder"}, server.Client())
	success := true

	// When
	sendEveryReasoningRequest(t, client,
		testReasoningTraceStartRequest(),
		testReasoningStepRequest(),
		testReasoningToolCallRequest(),
		ReasoningTraceCompleteRequest{Scope: testScope(), TraceID: "trace-1", Outcome: "answered", Success: &success, Metadata: JsonObject{"stage": "complete"}},
		testReasoningContextRequest(),
	)

	// Then
	assertNoShapeProblems(t, problems)
}

// The conversation records tool calls without touched entities and may pass
// no arguments or metadata at all. Those empty values must still go out as
// [] and {}, not null.
func TestReasoningRequests_withEmptyListsAndMaps_matchTheServiceModels(t *testing.T) {
	// Given
	shapes := loadRequestShapes(t)
	server, problems := shapeCheckingServer(t, shapes)
	client := NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "placeholder"}, server.Client())
	success := false

	// When
	sendEveryReasoningRequest(t, client,
		ReasoningTraceStartRequest{Scope: testScope(), SessionID: "session-1", Task: "answer"},
		ReasoningStepRequest{Scope: testScope(), TraceID: "trace-1", Action: "retrieve_context", StepNumber: 1},
		ReasoningToolCallRequest{Scope: testScope(), TraceID: "trace-1", StepID: "step-1", ToolName: "litellm.generate", Status: "error", Error: "operation failed"},
		ReasoningTraceCompleteRequest{Scope: testScope(), TraceID: "trace-1", Outcome: "llm_failed", Success: &success},
		testReasoningContextRequest(),
	)

	// Then
	assertNoShapeProblems(t, problems)
}

func TestReasoningToolCall_withoutTouchedEntities_sendsAnEmptyList(t *testing.T) {
	// Given
	var touched json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode tool call: %v", err)
		}
		touched = body["touched_entities"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tool_call_id":"tool-1","trace_id":"trace-1","step_id":"step-1"}`))
	}))
	t.Cleanup(server.Close)
	client := NewClient(Config{Enabled: true, BaseURL: server.URL, Token: "placeholder"}, server.Client())

	// When
	_, err := client.RecordReasoningToolCall(context.Background(), ReasoningToolCallRequest{Scope: testScope(), TraceID: "trace-1", StepID: "step-1", ToolName: "discord.send", Status: "success"})

	// Then
	if err != nil {
		t.Fatalf("record tool call: %v", err)
	}
	if string(touched) != "[]" {
		t.Fatalf("expected touched_entities to be sent as [], got %s", touched)
	}
}

// The check itself must catch the body the bot used to send, or the tests
// above prove nothing.
func TestRequestShapeCheck_refusesNullTouchedEntities(t *testing.T) {
	// Given
	shapes := loadRequestShapes(t)
	unnormalised, err := json.Marshal(ReasoningToolCallRequest{Scope: testScope(), TraceID: "trace-1", StepID: "step-1", ToolName: "discord.send", Status: "success", Arguments: JsonObject{}})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(unnormalised, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// When
	found := shapes.violations("body", body, shapes.Requests["POST /v1/reasoning/steps/{step_id}/tool-calls"])

	// Then
	if len(found) != 1 || !strings.Contains(found[0], "touched_entities: null is refused") {
		t.Fatalf("expected the check to refuse a null touched_entities, got %v", found)
	}
}
