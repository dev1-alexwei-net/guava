package main

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"testing"
)

func TestParseUIStateNormalizesPreferencesAndClipboard(t *testing.T) {
	request, err := http.NewRequest(http.MethodGet, "/?theme=dark&wrap=bad&pane=collapsed&width=7&clipboard_mode=copy", nil)
	if err != nil {
		t.Fatal(err)
	}
	state := parseUIState(request)
	if state.theme != "dark" || state.wrap != "" || state.pane != "collapsed" || state.column != defaultColumn {
		t.Fatalf("normalized preferences = %#v", state)
	}
	if state.clipboardMode != "" || state.clipboardPath != "" {
		t.Fatalf("incomplete clipboard state was accepted: %#v", state)
	}

	request.URL.RawQuery = "clipboard_mode=copy&clipboard_path=docs%2Fcaf%C3%A9.txt&width=8"
	state = parseUIState(request)
	if state.column != "8" || state.clipboardMode != "copy" || state.clipboardPath != "docs/café.txt" {
		t.Fatalf("valid state = %#v", state)
	}
}

func TestUIStateURLAllowlistAndEscaping(t *testing.T) {
	state := uiState{wrap: "off", column: defaultColumn, clipboardMode: "cut", clipboardPath: "docs/café & %.txt"}
	got, err := url.Parse(state.url("/d/notes?return=%2Fpreview%2Fitem", true))
	if err != nil {
		t.Fatal(err)
	}
	query := got.Query()
	if got.Path != "/d/notes" || query.Get("wrap") != "off" || query.Get("clipboard_mode") != "cut" || query.Get("clipboard_path") != state.clipboardPath || query.Get("return") != "/preview/item" {
		t.Fatalf("merged URL = %q, query=%v", got.String(), query)
	}
	if query.Has("width") || query.Has("theme") || query.Has("pane") {
		t.Fatalf("default preferences were not canonicalized: %v", query)
	}
	if query.Has("notice") || query.Has("error") || query.Has("status") {
		t.Fatalf("transient source state leaked to unrelated navigation: %v", query)
	}

	withoutClipboard, err := url.Parse(state.url("/preview/result?saved=1", false))
	if err != nil {
		t.Fatal(err)
	}
	if withoutClipboard.Query().Has("clipboard_mode") || withoutClipboard.Query().Has("clipboard_path") || withoutClipboard.Query().Get("saved") != "1" {
		t.Fatalf("clipboard lifecycle not respected: %q", withoutClipboard.String())
	}
	// url.Values.Encode must escape special characters rather than interpolate
	// the path into the query string.
	if got.RawQuery == "" || got.Query().Get("clipboard_path") != state.clipboardPath {
		t.Fatalf("clipboard path was not safely encoded: %q", got.String())
	}
}

func TestUIStateURLDropsInvalidTargetClipboard(t *testing.T) {
	for _, raw := range []string{
		"/next?clipboard_mode=unknown&clipboard_path=secret.txt",
		"/next?clipboard_mode=copy",
		"/next?clipboard_path=secret.txt",
	} {
		parsed, err := url.Parse((uiState{column: defaultColumn}).url(raw, true))
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Query().Has("clipboard_mode") || parsed.Query().Has("clipboard_path") {
			t.Errorf("invalid clipboard values survived %q -> %q", raw, parsed.String())
		}
	}
}

func TestUIStateTogglePreservesPageAndApplicableQuery(t *testing.T) {
	current, err := url.Parse("/preview/a%20b.txt?wrap=off&saved=1&clipboard_mode=copy&clipboard_path=a.txt")
	if err != nil {
		t.Fatal(err)
	}
	state := parseUIState(&http.Request{URL: current})
	parsed, err := url.Parse(state.toggleURL(current, "theme"))
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"theme": {"dark"}, "wrap": {"off"}, "saved": {"1"}, "clipboard_mode": {"copy"}, "clipboard_path": {"a.txt"}}
	if parsed.Path != current.Path || parsed.RawPath != current.RawPath || !reflect.DeepEqual(parsed.Query(), want) {
		t.Fatalf("toggle URL = %q; path/rawpath %q/%q, query=%v", parsed.String(), parsed.Path, parsed.RawPath, parsed.Query())
	}
}

func TestRequestUIStateUsesRequestScopedSnapshot(t *testing.T) {
	request, err := http.NewRequest(http.MethodGet, "/?theme=dark&width=8", nil)
	if err != nil {
		t.Fatal(err)
	}
	state := parseUIState(request)
	request = request.WithContext(context.WithValue(request.Context(), uiStateContextKey{}, state))
	request.URL.RawQuery = "theme=light&width=4"
	if got := requestUIState(request); got != state {
		t.Fatalf("request state = %#v, want cached %#v", got, state)
	}
}
