package executor

import (
	"net/http"
	"testing"

	"github.com/dev1-alexwei-net/guava/internal/launchsettings"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

func validConfig() Config {
	return Config{Settings: launchsettings.Settings{
		DatabasePath: "/tmp/files.sqlite", RootPath: "/tmp/files",
		GatewayURL: "http://127.0.0.1:18789/", FileExplorerURL: "http://127.0.0.1:8080/",
		AgentID: "default",
	}}
}

func TestConfigRequiresInputsAndRejectsEscapingSubdirectories(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Config)
		want   string
	}{
		{"database", func(c *Config) { c.DatabasePath = "" }, "database path is required"},
		{"absolute subdirectory", func(c *Config) { c.Subdirectory = "/outside" }, "inside the filesystem root"},
		{"traversal", func(c *Config) { c.Subdirectory = "../outside" }, "inside the filesystem root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := validConfig()
			tc.change(&config)
			err := config.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestWithSubdirectoryPreservesExecutorAndScopesOnlyTheRun(t *testing.T) {
	client := &http.Client{}
	base := validConfig()
	base.Subdirectory = "docs"
	base.CLIArgs = "executor -root /srv/files"
	base.HTTPClient = client
	base.CompletedPaths = []string{"done.txt"}
	called := false
	base.OnFileProgress = func(string, bool) { called = true }

	original, err := New(base)
	require.NoError(t, err)
	scoped, err := original.WithSubdirectory(" docs/deep/// ")
	require.NoError(t, err)

	assert.Equal(t, "docs/deep", scoped.Config().Subdirectory)
	assert.Equal(t, base.DatabasePath, scoped.Config().DatabasePath)
	assert.Equal(t, base.RootPath, scoped.Config().RootPath)
	assert.Equal(t, client, scoped.Config().HTTPClient)
	assert.Equal(t, []string{"done.txt"}, scoped.Config().CompletedPaths)
	assert.Equal(t, base.CLIArgs+" -subdirectory docs/deep", scoped.Config().CLIArgs)
	assert.Equal(t, "docs", original.Config().Subdirectory)
	assert.Equal(t, base.CLIArgs, original.Config().CLIArgs)

	scoped.Config().OnFileProgress("file.txt", true)
	assert.True(t, called)
}

func TestNewNormalizesBaseURLsAndSubdirectory(t *testing.T) {
	config := validConfig()
	config.GatewayURL = " http://127.0.0.1:18789/// "
	config.FileExplorerURL = " http://127.0.0.1:8080/// "
	config.Subdirectory = " docs/nested/// "
	executor, err := New(config)
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:18789", executor.Config().GatewayURL)
	assert.Equal(t, "http://127.0.0.1:8080", executor.Config().FileExplorerURL)
	assert.Equal(t, "docs/nested", executor.Config().Subdirectory)
	assert.Equal(t, http.DefaultClient, executor.Config().HTTPClient)
}
