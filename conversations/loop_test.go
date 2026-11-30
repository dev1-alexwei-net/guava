package conversations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func testConversationConfig(server *httptest.Server) Config {
	return Config{GatewayURL: server.URL, AgentID: "default", HTTPClient: server.Client()}
}

func TestRunFileConversationContinuesUntilCompletion(t *testing.T) {
	var requests []responsesRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request responsesRequest
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		requests = append(requests, request)
		text := "still working"
		id := "resp_first"
		if len(requests) == 2 {
			text, id = "finished "+completionMarker, "resp_done"
		}
		assert.NoError(t, json.NewEncoder(w).Encode(responsesAPIResponse{
			ID: id, Output: assistantText(text),
		}))
	}))
	defer server.Close()

	executor, err := New(testConversationConfig(server))
	require.NoError(t, err)
	require.NoError(t, executor.RunPrompt(context.Background(), "", "instructions and file contents"))

	require.Len(t, requests, 2)
	assert.Equal(t, "instructions and file contents", requests[0].Input)
	assert.Empty(t, requests[0].PreviousResponseID)
	continuationPrompt, ok := LookupConstant(ContinuationPromptTextKey)
	require.True(t, ok)
	assert.Equal(t, continuationPrompt, requests[1].Input)
	assert.Equal(t, "resp_first", requests[1].PreviousResponseID)
}

func TestRunFileConversationRetriesAndKeepsContinuationContext(t *testing.T) {
	var requests []responsesRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request responsesRequest
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		requests = append(requests, request)
		if len(requests) == 1 {
			assert.NoError(t, json.NewEncoder(w).Encode(responsesAPIResponse{
				ID: "resp_first", Output: assistantText("continue"),
			}))
			return
		}
		if len(requests) == 2 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"temporary failure"}}`))
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(responsesAPIResponse{
			ID: "resp_done", Output: assistantText(completionMarker),
		}))
	}))
	defer server.Close()

	executor, err := New(testConversationConfig(server))
	require.NoError(t, err)
	var delays []time.Duration
	executor.retryWait = func(_ context.Context, delay time.Duration) error {
		delays = append(delays, delay)
		return nil
	}
	require.NoError(t, executor.RunPrompt(context.Background(), "docs/example.md", "initial input"))

	require.Len(t, requests, 3)
	continuationPrompt, ok := LookupConstant(ContinuationPromptTextKey)
	require.True(t, ok)
	assert.Equal(t, "initial input", requests[0].Input)
	assert.Equal(t, continuationPrompt, requests[1].Input)
	assert.Equal(t, continuationPrompt, requests[2].Input)
	assert.Equal(t, "", requests[0].PreviousResponseID)
	assert.Equal(t, "resp_first", requests[1].PreviousResponseID)
	assert.Equal(t, "resp_first", requests[2].PreviousResponseID)
	assert.Equal(t, []time.Duration{time.Second}, delays)
}

func TestRunFileConversationCancellationStopsRetry(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"try again"}}`))
	}))
	defer server.Close()

	executor, err := New(testConversationConfig(server))
	require.NoError(t, err)
	executor.retryWait = func(context.Context, time.Duration) error { return context.Canceled }

	err = executor.RunPrompt(context.Background(), "", "input")
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, requests)
}

func TestConversationUsesExactCompletionMarker(t *testing.T) {
	assert.True(t, containsCompletionMarker(completionMarker))
	assert.False(t, containsCompletionMarker("<Complete />"))
	assert.False(t, containsCompletionMarker("<complete>"))
}

func assistantText(parts ...string) []responsesOutputItem {
	content := make([]responsesContentPart, len(parts))
	for i, part := range parts {
		content[i] = responsesContentPart{Type: "output_text", Text: part}
	}
	return []responsesOutputItem{{Type: "message", Role: "assistant", Content: content}}
}
