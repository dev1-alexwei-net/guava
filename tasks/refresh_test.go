package tasks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestHTTPRefresherRequestsTheBaseAndRejectsUnavailableExplorer(t *testing.T) {
	method := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	refresher, err := NewHTTPRefresher(server.URL, nil)
	require.NoError(t, err)
	require.NoError(t, refresher.Refresh(context.Background()))
	assert.Equal(t, http.MethodGet, method)

	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer unavailable.Close()
	refresher, err = NewHTTPRefresher(unavailable.URL, nil)
	require.NoError(t, err)
	err = refresher.Refresh(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), http.StatusText(http.StatusServiceUnavailable))
}

func TestHTTPRefresherStopsWhenContextIsCanceled(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()

	refresher, err := NewHTTPRefresher(server.URL, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- refresher.Refresh(ctx) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "refresh request did not reach the test server")
	}
	cancel()
	assert.ErrorIs(t, <-done, context.Canceled)
}
