package commands

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// echomancerRecording is testdata/echomancer_recorded.json: how the real
// ECHOMANCER (commit 0a7f801) answered each request, recorded on 2026-12-24
// with testdata/echomancer_record.py.
type echomancerRecording struct {
	RecordedFrom string `json:"recorded_from"`
	Cases        []struct {
		Name         string `json:"name"`
		Path         string `json:"path"`
		Token        string `json:"token"`
		PurgeEnabled bool   `json:"purge_enabled"`
		Body         string `json:"body"`
		Status       int    `json:"status"`
	} `json:"cases"`
}

// The stand-in answers every recorded request with the status the real
// service gave: what the service refuses, the stand-in refuses the same way,
// and what it accepts, the stand-in accepts.
func TestEchomancerStandIn_answers_like_the_recorded_service(t *testing.T) {
	raw, err := os.ReadFile("testdata/echomancer_recorded.json")
	if err != nil {
		t.Fatalf("read recording: %v", err)
	}
	var recording echomancerRecording
	if err := json.Unmarshal(raw, &recording); err != nil {
		t.Fatalf("parse recording: %v", err)
	}
	if len(recording.Cases) == 0 || !strings.Contains(recording.RecordedFrom, "echomancer") {
		t.Fatalf("expected a recording of the real service, got %+v", recording)
	}
	for _, tc := range recording.Cases {
		standIn, url := newEchomancerStandIn(t, memberRecords()...)
		standIn.purgeEnabled = tc.PurgeEnabled
		bearer := map[string]string{
			"service":       standIn.serviceToken,
			"admin":         standIn.adminToken,
			"read_operator": "read-operator",
			"none":          "",
		}
		token, known := bearer[tc.Token]
		if !known {
			t.Fatalf("%s: unknown token class %q", tc.Name, tc.Token)
		}
		req, _ := http.NewRequest(http.MethodPost, url+tc.Path, strings.NewReader(tc.Body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", tc.Name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.Status {
			t.Errorf("%s: the service answered %d, the stand-in %d", tc.Name, tc.Status, resp.StatusCode)
		}
	}
}
