package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"testing"
)

// The memory service refuses null for a field it declares as a list or an
// object, and a nil slice or map in Go encodes as null. These tests send every
// request the client has with zero values and look at the bodies that would
// go out.
//
// The transport only records: it never answers as the service would, so no
// test here can pass because a stand-in accepted a body the service refuses.
// Every call ends with errCaptured instead of a response.

var errCaptured = errors.New("request captured, not sent")

type capturedRequest struct {
	method string
	path   string
	body   []byte
}

type captureTransport struct {
	requests []capturedRequest
}

func (c *captureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		read, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, fmt.Errorf("read captured body: %w", err)
		}
		_ = r.Body.Close()
		body = read
	}
	c.requests = append(c.requests, capturedRequest{method: r.Method, path: r.URL.Path, body: body})
	return nil, errCaptured
}

// captureOne runs send against a client whose transport records the request,
// checks that exactly one request was made and that it stopped at the
// transport, and returns that request.
func captureOne(t *testing.T, send func(*HTTPClient) error) capturedRequest {
	t.Helper()
	transport := &captureTransport{}
	client := NewClient(Config{Enabled: true, BaseURL: "http://memory.invalid", Token: "placeholder"}, &http.Client{Transport: transport})
	if err := send(client); !errors.Is(err, errCaptured) {
		t.Fatalf("expected the call to stop at the capturing transport, got %v", err)
	}
	if len(transport.requests) != 1 {
		t.Fatalf("expected one request, got %d", len(transport.requests))
	}
	return transport.requests[0]
}

// nullsIn lists the JSON path of every null in value.
func nullsIn(where string, value any) []string {
	switch typed := value.(type) {
	case nil:
		return []string{where}
	case map[string]any:
		var found []string
		for key, item := range typed {
			found = append(found, nullsIn(where+"."+key, item)...)
		}
		sort.Strings(found)
		return found
	case []any:
		var found []string
		for i, item := range typed {
			found = append(found, nullsIn(fmt.Sprintf("%s[%d]", where, i), item)...)
		}
		return found
	default:
		return nil
	}
}

var zeroValueRequests = []struct {
	name string
	path string
	send func(context.Context, *HTTPClient) error
}{
	{"AddMessage", "/v1/messages", func(ctx context.Context, c *HTTPClient) error {
		return c.AddMessage(ctx, Message{})
	}},
	{"IngestEvent", "/v1/events/batch", func(ctx context.Context, c *HTTPClient) error {
		return c.IngestEvent(ctx, ClientEvent{})
	}},
	{"IngestEvents", "/v1/events/batch", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.IngestEvents(ctx, nil)
		return err
	}},
	{"GetMemoryContext", "/v1/memory/context", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.GetMemoryContext(ctx, MemoryContextRequest{})
		return err
	}},
	{"GetGraphContext", "/v1/graph/context", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.GetGraphContext(ctx, GraphContextRequest{})
		return err
	}},
	{"StartReasoningTrace", "/v1/reasoning/traces", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.StartReasoningTrace(ctx, ReasoningTraceStartRequest{})
		return err
	}},
	{"AddReasoningStep", "/v1/reasoning/traces//steps", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.AddReasoningStep(ctx, ReasoningStepRequest{})
		return err
	}},
	{"RecordReasoningToolCall", "/v1/reasoning/steps//tool-calls", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.RecordReasoningToolCall(ctx, ReasoningToolCallRequest{})
		return err
	}},
	{"CompleteReasoningTrace", "/v1/reasoning/traces//complete", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.CompleteReasoningTrace(ctx, ReasoningTraceCompleteRequest{})
		return err
	}},
	{"GetReasoningContext", "/v1/reasoning/context", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.GetReasoningContext(ctx, ReasoningContextRequest{})
		return err
	}},
	{"ListSkills", "/v1/skills", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.ListSkills(ctx, SkillListRequest{})
		return err
	}},
	{"ProposeSkill", "/v1/skills/proposals", func(ctx context.Context, c *HTTPClient) error {
		_, err := c.ProposeSkill(ctx, SkillProposal{})
		return err
	}},
	{"RecordSkillUsage", "/v1/skills/usage", func(ctx context.Context, c *HTTPClient) error {
		return c.RecordSkillUsage(ctx, SkillUsage{})
	}},
}

func TestZeroValueRequests_sendNoNullListOrMap(t *testing.T) {
	for _, request := range zeroValueRequests {
		t.Run(request.name, func(t *testing.T) {
			// Given / When
			captured := captureOne(t, func(c *HTTPClient) error { return request.send(context.Background(), c) })

			// Then
			if captured.method != http.MethodPost || captured.path != request.path {
				t.Fatalf("expected POST %s, got %s %s", request.path, captured.method, captured.path)
			}
			var body any
			if err := json.Unmarshal(captured.body, &body); err != nil {
				t.Fatalf("body is not JSON: %v: %s", err, captured.body)
			}
			if _, ok := body.(map[string]any); !ok {
				t.Fatalf("body is not a JSON object: %s", captured.body)
			}
			if nulls := nullsIn("body", body); len(nulls) > 0 {
				t.Fatalf("body sends null at %v: %s", nulls, captured.body)
			}
		})
	}
}

// The list of every client method above must not fall behind the interface:
// a method added to Client without a zero-value case here fails this test.
func TestZeroValueRequests_coverEveryClientMethod(t *testing.T) {
	covered := map[string]bool{}
	for _, request := range zeroValueRequests {
		covered[request.name] = true
	}
	clientType := typeOfClient()
	for i := 0; i < clientType.NumMethod(); i++ {
		if name := clientType.Method(i).Name; !covered[name] {
			t.Errorf("Client.%s has no zero-value request case", name)
		}
	}
}

func TestZeroValueToolCall_sendsTouchedEntitiesAsAnEmptyListOrNotAtAll(t *testing.T) {
	// Given / When
	captured := captureOne(t, func(c *HTTPClient) error {
		_, err := c.RecordReasoningToolCall(context.Background(), ReasoningToolCallRequest{})
		return err
	})

	// Then
	var body map[string]json.RawMessage
	if err := json.Unmarshal(captured.body, &body); err != nil {
		t.Fatalf("body is not a JSON object: %v: %s", err, captured.body)
	}
	touched, present := body["touched_entities"]
	if present && !bytes.Equal(touched, []byte("[]")) {
		t.Fatalf("expected touched_entities to be absent or exactly [], got %s", touched)
	}
}

// The null check itself must catch a nil list or map, or the test above
// proves nothing.
func TestNullsIn_findsNilListsAndMaps(t *testing.T) {
	// Given
	raw, err := json.Marshal(struct {
		List   []TouchedEntityRef `json:"list"`
		Object JsonObject         `json:"object"`
		Nested []JsonObject       `json:"nested"`
	}{Nested: []JsonObject{nil}})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var body any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// When
	found := nullsIn("body", body)

	// Then
	want := []string{"body.list", "body.nested[0]", "body.object"}
	if fmt.Sprint(found) != fmt.Sprint(want) {
		t.Fatalf("expected nulls at %v, got %v", want, found)
	}
}

func typeOfClient() reflect.Type {
	return reflect.TypeOf((*Client)(nil)).Elem()
}
