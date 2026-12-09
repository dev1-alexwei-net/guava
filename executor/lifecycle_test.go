package executor

import (
	"context"
	"errors"
	"testing"

	"github.com/dev1-alexwei-net/guava/conversations"
	"github.com/go-openapi/testify/v2/assert"
	"github.com/go-openapi/testify/v2/require"
)

type lifecycleTestTask struct {
	id        string
	promptErr error
}

func (task lifecycleTestTask) ID() string              { return task.id }
func (task lifecycleTestTask) Prompt() (string, error) { return "", task.promptErr }

type lifecycleTestProvider struct {
	tasks      []conversations.Task
	closeErr   error
	closeCalls int
}

func (p *lifecycleTestProvider) Tasks(fn func(conversations.Task) error) error {
	for _, task := range p.tasks {
		if err := fn(task); err != nil {
			return err
		}
	}
	return nil
}

func (p *lifecycleTestProvider) Close() error {
	p.closeCalls++
	return p.closeErr
}

func lifecycleTestService(t *testing.T) *conversations.Service {
	t.Helper()
	service, err := conversations.New(conversationConfig(validConfig(), nil))
	require.NoError(t, err)
	return service
}

func TestTaskLifecycleInitializationFailureUpdatesSummary(t *testing.T) {
	initErr := errors.New("initialization failed")
	provider := taskLifecycleProvider{
		initialize: func() (managedTaskProvider, error) { return nil, initErr },
	}
	service := lifecycleTestService(t)

	assert.ErrorIs(t, service.Run(context.Background(), provider), initErr)
	assert.Equal(t, conversations.StatusFailed, service.SessionSummary().Status)
}

func TestTaskLifecycleReportsFailedAttemptAndClosesProvider(t *testing.T) {
	taskErr, closeErr := errors.New("task failed"), errors.New("close failed")
	files := &lifecycleTestProvider{
		tasks:    []conversations.Task{lifecycleTestTask{id: "a.txt", promptErr: taskErr}},
		closeErr: closeErr,
	}
	var reports []string
	provider := taskLifecycleProvider{
		initialize: func() (managedTaskProvider, error) { return files, nil },
		report: func(id string, completed bool) {
			assert.False(t, completed)
			reports = append(reports, id)
		},
	}

	err := lifecycleTestService(t).Run(context.Background(), provider)
	assert.ErrorIs(t, err, taskErr)
	assert.ErrorIs(t, err, closeErr)
	assert.Equal(t, []string{"a.txt"}, reports)
	assert.Equal(t, 1, files.closeCalls)
}

func TestTaskLifecycleReportsSuccessfulTasksOnce(t *testing.T) {
	files := &lifecycleTestProvider{
		tasks: []conversations.Task{lifecycleTestTask{id: "a.txt"}, lifecycleTestTask{id: "b.txt"}},
	}
	var reports []string
	provider := taskLifecycleProvider{
		initialize: func() (managedTaskProvider, error) { return files, nil },
		report: func(id string, completed bool) {
			if completed {
				reports = append(reports, id)
			}
		},
	}

	require.NoError(t, provider.Tasks(func(conversations.Task) error { return nil }))
	assert.Equal(t, []string{"a.txt", "b.txt"}, reports)
	assert.Equal(t, 1, files.closeCalls)
}
