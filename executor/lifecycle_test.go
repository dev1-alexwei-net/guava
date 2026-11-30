package executor

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dev1-alexwei-net/guava/conversations"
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
	service, err := conversations.New(conversationConfig(validConfig()))
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestTaskLifecycleProviderInitializationFailureUpdatesSummary(t *testing.T) {
	initErr := errors.New("constants initialization failed")
	provider := taskLifecycleProvider{
		initialize: func() (managedTaskProvider, error) { return nil, initErr },
	}
	service := lifecycleTestService(t)

	err := service.Run(context.Background(), provider)
	if !errors.Is(err, initErr) {
		t.Fatalf("Run() error = %v, want initialization error", err)
	}
	if got := service.SessionSummary().Status; got != conversations.StatusFailed {
		t.Fatalf("summary status = %q, want %q", got, conversations.StatusFailed)
	}
}

func TestTaskLifecycleProviderReportsAttemptAndJoinsCloseError(t *testing.T) {
	taskErr := errors.New("task failed")
	closeErr := errors.New("provider close failed")
	fileProvider := &lifecycleTestProvider{
		tasks:    []conversations.Task{lifecycleTestTask{id: "a.txt", promptErr: taskErr}, lifecycleTestTask{id: "b.txt"}},
		closeErr: closeErr,
	}
	var reports []string
	provider := taskLifecycleProvider{
		initialize: func() (managedTaskProvider, error) { return fileProvider, nil },
		report: func(id string, completed bool) {
			reports = append(reports, id+":"+map[bool]string{true: "done", false: "pending"}[completed])
		},
	}
	service := lifecycleTestService(t)

	err := service.Run(context.Background(), provider)
	if !errors.Is(err, taskErr) || !errors.Is(err, closeErr) {
		t.Fatalf("Run() error = %v, want both task and close errors", err)
	}
	if got, want := reports, []string{"a.txt:pending"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("progress reports = %v, want %v", got, want)
	}
	if fileProvider.closeCalls != 1 {
		t.Fatalf("Close() calls = %d, want 1", fileProvider.closeCalls)
	}
	if got := service.SessionSummary().Status; got != conversations.StatusFailed {
		t.Fatalf("summary status = %q, want %q", got, conversations.StatusFailed)
	}
}

func TestTaskLifecycleProviderReportsEachSuccessfulTaskOnce(t *testing.T) {
	fileProvider := &lifecycleTestProvider{
		tasks: []conversations.Task{lifecycleTestTask{id: "a.txt"}, lifecycleTestTask{id: "b.txt"}},
	}
	var reports []string
	provider := taskLifecycleProvider{
		initialize: func() (managedTaskProvider, error) { return fileProvider, nil },
		report: func(id string, completed bool) {
			reports = append(reports, id+":"+map[bool]string{true: "done", false: "pending"}[completed])
		},
	}

	if err := provider.Tasks(func(conversations.Task) error { return nil }); err != nil {
		t.Fatalf("Tasks() error = %v", err)
	}
	if got, want := reports, []string{"a.txt:done", "b.txt:done"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("progress reports = %v, want %v", got, want)
	}
	if fileProvider.closeCalls != 1 {
		t.Fatalf("Close() calls = %d, want 1", fileProvider.closeCalls)
	}
}
