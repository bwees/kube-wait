package wait

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type fakeCluster struct {
	start time.Time
	pod   func(elapsed time.Duration) (waitingReason string, err error)
}

func (f fakeCluster) Get(_ context.Context, resources ...string) ([]*unstructured.Unstructured, error) {
	if resources[0] == workloads {
		return nil, nil
	}
	reason, err := f.pod(time.Since(f.start))
	if err != nil {
		return nil, err
	}
	status := map[string]any{"phase": "Succeeded"}
	if reason != "" {
		waiting := map[string]any{"waiting": map[string]any{"reason": reason}}
		status = map[string]any{"phase": "Pending", "containerStatuses": []any{
			map[string]any{"name": "main", "restartCount": int64(1), "state": waiting}}}
	}
	return []*unstructured.Unstructured{{Object: map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "app", "uid": "pod"}, "status": status,
	}}}, nil
}

func (fakeCluster) Events(context.Context) ([]corev1.Event, error) {
	return []corev1.Event{{Type: corev1.EventTypeWarning, Reason: "BackOff",
		InvolvedObject: corev1.ObjectReference{UID: "pod"}}}, nil
}

func (fakeCluster) Logs(context.Context, string, string, bool, int) (string, error) {
	return "panic: no database", nil
}

func (fakeCluster) Annotate(context.Context, string, string, string) error { return nil }

func TestRun(t *testing.T) {
	const creating, crash = "ContainerCreating", "CrashLoopBackOff"
	tests := map[string]struct {
		pod     func(time.Duration) (string, error)
		want    Outcome
		wantFor time.Duration
	}{
		"ready after start": {func(e time.Duration) (string, error) {
			if e < 20*time.Second {
				return creating, nil
			}
			return "", nil
		}, Ready, 21 * time.Second},
		"stays failed": {func(time.Duration) (string, error) { return crash, nil }, Failed, 12 * time.Second},
		"short failure recovers": {func(e time.Duration) (string, error) {
			if e < 5*time.Second {
				return crash, nil
			}
			return "", nil
		}, Ready, 6 * time.Second},
		"no change": {func(time.Duration) (string, error) { return creating, nil }, NoChange, time.Minute},
		"always changes": {func(e time.Duration) (string, error) {
			return "Step" + e.String(), nil
		}, Timeout, 100 * time.Second},
		"cluster comes back": {func(e time.Duration) (string, error) {
			if e > 0 && e < 30*time.Second {
				return "", errors.New("connection refused")
			}
			if e == 0 {
				return creating, nil
			}
			return "", nil
		}, Ready, 30 * time.Second},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var output bytes.Buffer
				waiter := Waiter{Cluster: fakeCluster{start, test.pod}, Output: &output, Idle: time.Minute, Timeout: 100 * time.Second}

				got, err := waiter.Run(t.Context(), []string{"pod/app"})

				if err != nil || got != test.want || time.Since(start) != test.wantFor {
					t.Fatalf("got %s after %s, %v\n%s", got, time.Since(start), err, &output)
				}
				if got == Failed && !strings.Contains(output.String(), "panic: no database") {
					t.Fatalf("the report has no logs:\n%s", &output)
				}
			})
		})
	}
}

func TestFirstReadErrorStops(t *testing.T) {
	denied := errors.New("permission denied")
	waiter := Waiter{Cluster: fakeCluster{time.Now(), func(time.Duration) (string, error) { return "", denied }}, Timeout: time.Minute}
	if _, err := waiter.Run(t.Context(), []string{"pod/app"}); !errors.Is(err, denied) {
		t.Fatalf("got %v", err)
	}
}
