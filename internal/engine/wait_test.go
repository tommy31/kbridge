package engine

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"kbridge/internal/outbound"
)

const waitBlock = `          body: '{"name": spec.name, "size": spec.size}'
          wait:
            when: has(response.body.task)
            params:
              task: string(response.body.task)
            path: /tasks/{task}
            done: response.body.state == "done"
            failed: response.body.state == "done" && response.body.result != "OK"
            message: string(response.body.result)
            interval: 5ms
            timeout: TIMEOUT
`

// taskAPI creates a widget through a task that reports each scripted state in turn, then the last one for ever.
type taskAPI struct {
	mu     sync.Mutex
	states []map[string]any
	polls  int
	noTask bool
}

// ServeHTTP starts a task on POST and reports its state on GET.
func (a *taskAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && a.noTask:
		writeJSON(w, http.StatusCreated, map[string]any{"id": 1})
	case r.Method == http.MethodPost:
		writeJSON(w, http.StatusCreated, map[string]any{"id": 1, "task": "T:1"})
	case r.URL.Path == "/tasks/T:1":
		state := a.states[min(a.polls, len(a.states)-1)]
		a.polls++
		writeJSON(w, http.StatusOK, state)
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{"message": "task service down"})
	}
}

// createWaiting creates a widget through api with the given wait timeout.
func createWaiting(ctx context.Context, t *testing.T, api *taskAPI, timeout string) (string, error) {
	t.Helper()
	resource := replaceOnce(t, testResource, `          body: '{"name": spec.name, "size": spec.size}'`+"\n", strings.Replace(waitBlock, "TIMEOUT", timeout, 1))
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, api), 1), resource)
	return New(outbound.New(insecureTransport(), insecureTransport())).Create(ctx, newCall(r, map[string]any{"name": "w", "size": int64(1)}, ""))
}

func TestWaitPollsUntilDone(t *testing.T) {
	api := &taskAPI{states: []map[string]any{{"state": "running"}, {"state": "running"}, {"state": "done", "result": "OK"}}}
	id, err := createWaiting(context.Background(), t, api, "5s")
	if err != nil || id != "1" || api.polls != 3 {
		t.Fatalf("Create() = %q, %v after %d polls, want 1 after 3 polls", id, err, api.polls)
	}
}

func TestWaitSkippedWithoutTask(t *testing.T) {
	api := &taskAPI{noTask: true}
	if id, err := createWaiting(context.Background(), t, api, "5s"); err != nil || id != "1" || api.polls != 0 {
		t.Fatalf("Create() = %q, %v after %d polls, want no poll", id, err, api.polls)
	}
}

func TestWaitFailures(t *testing.T) {
	tests := []struct {
		name    string
		states  []map[string]any
		timeout string
		want    string
	}{
		{"failed task", []map[string]any{{"state": "done", "result": "disk full"}}, "5s", "create step post: wait: disk full"},
		{"timeout", []map[string]any{{"state": "running"}}, "30ms", "wait: not over after 30ms"},
		{"bad poll body", []map[string]any{{"nope": true}}, "5s", "wait"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := createWaiting(context.Background(), t, &taskAPI{states: tt.states}, tt.timeout)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestWaitStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	start := time.Now()
	_, err := createWaiting(ctx, t, &taskAPI{states: []map[string]any{{"state": "running"}}}, "1m")
	if err == nil || !strings.Contains(err.Error(), "context canceled") || time.Since(start) > 5*time.Second {
		t.Fatalf("error = %v after %s, want a prompt cancellation", err, time.Since(start))
	}
}

func TestWaitPollError(t *testing.T) {
	resource := replaceOnce(t, testResource, `          body: '{"name": spec.name, "size": spec.size}'`+"\n",
		strings.Replace(strings.Replace(waitBlock, "TIMEOUT", "5s", 1), "path: /tasks/{task}", "path: /jobs/{task}", 1))
	r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, &taskAPI{}), 1), resource)
	_, err := New(outbound.New(insecureTransport(), insecureTransport())).Create(context.Background(), newCall(r, map[string]any{"name": "w", "size": int64(1)}, ""))
	if err == nil || !strings.Contains(err.Error(), "wait: HTTP 502: task service down") {
		t.Fatalf("error = %v, want the poll failure", err)
	}
}

func TestWaitFailureMessages(t *testing.T) {
	message := "            message: string(response.body.result)\n"
	tests := map[string]string{
		"": "wait: the awaited work failed",
		"            message: string(response.body.missing)\n": "wait: message expression failed",
	}
	for replacement, want := range tests {
		block := replaceOnce(t, strings.Replace(waitBlock, "TIMEOUT", "5s", 1), message, replacement)
		resource := replaceOnce(t, testResource, `          body: '{"name": spec.name, "size": spec.size}'`+"\n", block)
		api := &taskAPI{states: []map[string]any{{"state": "done", "result": "disk full"}}}
		r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, api), 1), resource)
		_, err := New(outbound.New(insecureTransport(), insecureTransport())).Create(context.Background(), newCall(r, map[string]any{"name": "w", "size": int64(1)}, ""))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
}
