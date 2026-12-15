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

func TestRenderEntryTypeIconsKeepAccessibleLabels(t *testing.T) {
	var body bytes.Buffer
	data := pageData{Items: []pageItem{{Name: "docs", IsDir: true}, {Name: "notes.txt"}}}
	require.NoError(t, newRenderer().Render(&body, data))
	assert.Contains(t, body.String(), `<span class="visually-hidden">Folder</span>`)
	assert.Contains(t, body.String(), `<span class="visually-hidden">File</span>`)
	assert.Contains(t, body.String(), `aria-hidden="true"`)
}

func TestFormatFileSize(t *testing.T) {
	for _, test := range []struct {
		size int64
		want string
	}{{0, "0 B"}, {1, "1 B"}, {1023, "1023 B"}, {1024, "1.0 KiB"}, {1536, "1.5 KiB"}, {1048576, "1.0 MiB"}} {
		assert.Equal(t, test.want, formatFileSize(test.size))
	}
}

func TestRenderFileSizesKeepExactBytesAccessible(t *testing.T) {
	var body bytes.Buffer
	data := pageData{Items: []pageItem{{Name: "large.bin", Size: 1048576}}}
	require.NoError(t, newRenderer().Render(&body, data))
	assert.Contains(t, body.String(), `<span aria-hidden="true">1.0 MiB</span>`)
	assert.Contains(t, body.String(), `<span class="visually-hidden">1048576 bytes</span>`)
}
