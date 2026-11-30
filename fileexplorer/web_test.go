package main

import (
	"bytes"
	"testing"

	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func TestRenderPageEscapesEntryNames(t *testing.T) {
	var body bytes.Buffer
	data := pageData{Items: []pageItem{{
		Name: `<script>alert("xss")</script>`, Path: "safe.txt", URL: "/f/safe.txt",
	}}}

	require.NoError(t, newRenderer().Render(&body, data))
	assert.NotContains(t, body.String(), `<script>alert("xss")</script>`)
	assert.Contains(t, body.String(), "&lt;script&gt;")
}
