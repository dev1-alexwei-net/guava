package executor

import (
	"context"
	"errors"

	"github.com/dev1-alexwei-net/guava/conversations"
	"github.com/dev1-alexwei-net/guava/tasks"
)

type managedTaskProvider interface {
	conversations.TaskProvider
	Close() error
}

// taskLifecycleProvider keeps setup, per-task progress, iteration, and cleanup
// at one boundary. conversations.Service remains responsible for run summaries
// and task execution; its Tasks call ensures setup failures are summarized too.
type taskLifecycleProvider struct {
	initialize func() (managedTaskProvider, error)
	report     func(taskID string, completed bool)
}

func (p taskLifecycleProvider) Tasks(fn func(conversations.Task) error) (err error) {
	provider, err := p.initialize()
	if err != nil {
		return err
	}
	if provider == nil {
		return errors.New("task provider initialization returned nil")
	}
	defer func() { err = errors.Join(err, provider.Close()) }()

	return provider.Tasks(func(task conversations.Task) error {
		err := fn(task)
		if p.report != nil {
			p.report(task.ID(), err == nil)
		}
		return err
	})
}

// Run opens the configured file task source and delegates task processing,
// conversation lifecycle, and summaries to the conversations service.
func (e *Executor) Run(ctx context.Context) error {
	if e == nil {
		return errors.New("executor is nil")
	}
	if ctx == nil {
		return errors.New("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.conversationService == nil {
		return errors.New("conversation service is not configured")
	}
	provider := taskLifecycleProvider{
		report: e.config.OnFileProgress,
		initialize: func() (managedTaskProvider, error) {
			if err := initializeConstants(ctx, e.config.DatabasePath); err != nil {
				return nil, err
			}
			return tasks.NewFileProvider(ctx, tasks.FileProviderConfig{
				DatabasePath:     e.config.DatabasePath,
				RootPath:         e.config.RootPath,
				InstructionsPath: e.config.InstructionsPath,
				FileExplorerURL:  e.config.FileExplorerURL,
				Subdirectory:     e.config.Subdirectory,
				CompletedPaths:   e.config.CompletedPaths,
				InitialPending:   e.config.InitialPending,
				HTTPClient:       e.config.HTTPClient,
				Logger:           e.config.Logger,
				OnPendingFiles:   e.config.OnPendingFiles,
			})
		},
	}
	return e.conversationService.Run(ctx, provider)
}

// SessionSummary returns the conversation service's session snapshot.
func (e *Executor) SessionSummary() conversations.Summary {
	if e == nil || e.conversationService == nil {
		return conversations.Summary{Status: conversations.StatusIdle}
	}
	return e.conversationService.SessionSummary()
}
