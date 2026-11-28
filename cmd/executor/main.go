package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/dev1-alexwei-net/guava/conversations"
	"github.com/dev1-alexwei-net/guava/executor"
	"github.com/dev1-alexwei-net/guava/launchsettings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "executor:", err)
		os.Exit(1)
	}
}

func run() error {
	flags := flag.NewFlagSet("executor", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)

	databasePath := flags.String("database", "", "path to the fileexplorer SQLite database (required)")
	rootPath := flags.String("root", "", "filesystem root for paths in the database (required)")
	subdirectory := flags.String("subdirectory", "", "optional folder under -root to scope the run to (default: the whole root)")
	instructionsPath := flags.String("instructions", "instructions.md", "fallback instructions file when no indexed ancestor instructions.md exists")
	gatewayURL := flags.String("gateway-url", "http://127.0.0.1:18789", "OpenClaw Gateway base URL")
	fileExplorerURL := flags.String("fileexplorer-url", "http://127.0.0.1:8080", "fileexplorer base URL for refreshing the file index")
	agentID := flags.String("agent-id", "main", "OpenClaw agent ID")
	verifyTLS := flags.Bool("verify-tls", false, "verify the Gateway TLS certificate and hostname (default: skipped)")
	logLevel := flags.String("log-level", "info", "logging verbosity: trace, debug, info, warn, or error")

	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "Run an OpenClaw executor conversation for each indexed file.\n\nUsage: %s [flags]\n\nFlags:\n", os.Args[0])
		flags.PrintDefaults()
	}

	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(flags.Args(), " "))
	}
	parsedLogLevel, err := executor.ParseLogLevel(*logLevel)
	if err != nil {
		return err
	}

	runner, err := executor.New(executor.Config{
		Settings: launchsettings.Settings{
			DatabasePath: *databasePath, RootPath: *rootPath, Subdirectory: *subdirectory,
			GatewayURL: *gatewayURL, FileExplorerURL: *fileExplorerURL, AgentID: *agentID,
		},
		InstructionsPath: *instructionsPath,
		AuthToken:        os.Getenv("OPENCLAW_AUTH_TOKEN"),
		HTTPClient:       newGatewayHTTPClient(*verifyTLS),
		Logger:           newLogger(os.Stderr, parsedLogLevel),
		CLIArgs:          strings.Join(os.Args, " "),
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runner.Run(ctx); err != nil {
		return fmt.Errorf("run failed: %w", err)
	}
	return nil
}

func parseLogLevel(value string) (slog.Level, error) {
	return executor.ParseLogLevel(value)
}

func newLogger(output io.Writer, level slog.Level) *slog.Logger {
	return executor.NewTextLogger(output, level)
}

func newGatewayHTTPClient(verifyTLS bool) *http.Client {
	return conversations.NewGatewayHTTPClient(verifyTLS)
}
