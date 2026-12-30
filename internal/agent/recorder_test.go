package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
	"gopkg.in/dnaeon/go-vcr.v4/pkg/cassette"
	"gopkg.in/dnaeon/go-vcr.v4/pkg/recorder"
)

// newAgentRecorder replays the recorded provider conversations in testdata,
// like vcr.NewRecorder, but does not compare instruction text: the system
// prompt and the tool descriptions.
//
// vcr.NewRecorder compares the whole request, so any edit to a prompt made
// every recording unusable until someone with a provider key made new ones.
// Nobody did, and the only test of the full agent loop stayed red for days,
// unable to report a real break. Everything the loop itself produces is still
// compared: the model, the messages, tool calls and results, tool names and
// parameters, and the request settings.
//
// What this cannot show is how a model behaves under the current prompt. The
// replies were made under the prompt of the day they were recorded.
func newAgentRecorder(t *testing.T) *recorder.Recorder {
	t.Helper()
	r, err := recorder.New(
		filepath.Join("testdata", t.Name()),
		recorder.WithMode(recorder.ModeRecordOnce),
		recorder.WithMatcher(matchIgnoringInstructions(t)),
		recorder.WithMarshalFunc(marshalCassette),
		recorder.WithSkipRequestLatency(true),
		// Recordings are committed, so credentials must never reach them.
		recorder.WithHook(keepSafeHeaders, recorder.AfterCaptureHook),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, r.Stop()) })
	return r
}

func matchIgnoringInstructions(t *testing.T) recorder.MatcherFunc {
	return func(r *http.Request, recorded cassette.Request) bool {
		if r.Body == nil || r.Body == http.NoBody {
			return cassette.DefaultMatcher(r, recorded)
		}
		if r.Method != recorded.Method || r.URL.String() != recorded.URL {
			return false
		}
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(body))

		got, gotErr := withoutInstructions(body)
		want, wantErr := withoutInstructions([]byte(recorded.Body))
		if gotErr != nil || wantErr != nil {
			return string(body) == recorded.Body
		}
		if !reflect.DeepEqual(got, want) {
			t.Logf("request does not match this recording (-recorded +sent):\n%s", cmp.Diff(want, got))
			return false
		}
		return true
	}
}

// withoutInstructions decodes a chat request and blanks the text of system
// messages and tool descriptions. The messages and tools themselves stay, so
// a missing or extra one is still a mismatch.
func withoutInstructions(body []byte) (map[string]any, error) {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	messages, _ := req["messages"].([]any)
	for _, m := range messages {
		if msg, ok := m.(map[string]any); ok && msg["role"] == "system" {
			msg["content"] = ""
		}
	}
	list, _ := req["tools"].([]any)
	for _, item := range list {
		tool, _ := item.(map[string]any)
		if fn, ok := tool["function"].(map[string]any); ok {
			fn["description"] = ""
		}
	}
	return req, nil
}

func keepSafeHeaders(i *cassette.Interaction) error {
	for _, headers := range []http.Header{i.Request.Headers, i.Response.Headers} {
		for name := range headers {
			switch strings.ToLower(name) {
			case "accept", "content-type", "user-agent":
			default:
				delete(headers, name)
			}
		}
	}
	return nil
}

func marshalCassette(in any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	enc.CompactSeqIndent()
	err := enc.Encode(in)
	return buf.Bytes(), err
}

// TestRecordingMatch fails if the matcher ignores too little, which breaks
// every recording at the next prompt edit, or too much, which lets a broken
// agent loop replay as if nothing were wrong.
func TestRecordingMatch(t *testing.T) {
	const url = "https://example.com/v1/chat/completions"
	const recorded = `{"model":"m","messages":[{"role":"system","content":"old"},{"role":"user","content":"hi"},{"role":"tool","tool_call_id":"1","content":"result"}],"tools":[{"type":"function","function":{"name":"bash","description":"old","parameters":{"type":"object"}}}]}`

	for _, tc := range []struct {
		name, old, new string
		match          bool
	}{
		{"system prompt edited", `"system","content":"old"`, `"system","content":"new"`, true},
		{"tool description edited", `"description":"old"`, `"description":"new"`, true},
		{"system message missing", `{"role":"system","content":"old"},`, ``, false},
		{"user message changed", `"hi"`, `"bye"`, false},
		{"tool result changed", `"result"`, `"other"`, false},
		{"tool renamed", `"bash"`, `"shell"`, false},
		{"tool parameters changed", `{"type":"object"}`, `{"type":"string"}`, false},
		{"model changed", `"model":"m"`, `"model":"n"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, recorded, tc.old)
			body := strings.Replace(recorded, tc.old, tc.new, 1)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
			require.NoError(t, err)
			got := matchIgnoringInstructions(t)(req, cassette.Request{Method: http.MethodPost, URL: url, Body: recorded})
			require.Equal(t, tc.match, got)
		})
	}
}

// TestRecordingDropsCredentials guards what gets committed: a recording made
// with a real provider key must not contain it.
func TestRecordingDropsCredentials(t *testing.T) {
	i := &cassette.Interaction{}
	i.Request.Headers = http.Header{"Authorization": {"Bearer key"}, "X-Api-Key": {"key"}, "Content-Type": {"application/json"}}
	i.Response.Headers = http.Header{"Set-Cookie": {"session"}, "Content-Type": {"text/event-stream"}}
	require.NoError(t, keepSafeHeaders(i))
	require.Equal(t, http.Header{"Content-Type": {"application/json"}}, i.Request.Headers)
	require.Equal(t, http.Header{"Content-Type": {"text/event-stream"}}, i.Response.Headers)
}
