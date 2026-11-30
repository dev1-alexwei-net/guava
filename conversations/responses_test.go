package conversations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestResponsesClientSendsRoutedRequestAndReadsAssistantOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/gateway/v1/responses", r.URL.Path)
		assert.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		assert.Equal(t, "writer", r.Header.Get("x-openclaw-agent-id"))
		assert.Equal(t, "agent:writer:file", r.Header.Get("x-openclaw-session-key"))

		var request responsesRequest
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		assert.Equal(t, "instructions and file", request.Input)
		assert.Equal(t, "previous", request.PreviousResponseID)
		assert.False(t, request.Stream)

		response := responsesAPIResponse{
			ID: "current",
			Output: []responsesOutputItem{
				{Type: "reasoning", Content: []responsesContentPart{{Type: "reasoning_text", Text: "ignored"}}},
				{Type: "message", Role: "assistant", Content: []responsesContentPart{
					{Type: "output_text", Text: "agent "}, {Type: "output_text", Text: "response"},
				}},
			},
		}
		assert.NoError(t, json.NewEncoder(w).Encode(response))
	}))
	defer server.Close()

	config := Config{
		GatewayURL: server.URL + "/gateway/", AgentID: "writer", AuthToken: "token",
		HTTPClient: server.Client(),
	}
	got, err := (responsesClient{config: config}).create(
		context.Background(), "instructions and file", "agent:writer:file", "previous")
	require.NoError(t, err)
	assert.Equal(t, "current", got.id)
	assert.Equal(t, "agent response", got.outputText)
}
