package wait

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/bwees/kube-wait/internal/health"
)

const (
	reportTimeout = 15 * time.Second
	maxMessage    = 300
	maxEvents     = 6
	maxLogSources = 3
	maxLogLines   = 15
)

func lines(snapshot health.Snapshot, err error) map[string]string {
	if err != nil {
		return map[string]string{"cluster": "Waiting  " + shorten(err.Error())}
	}
	result := map[string]string{}
	for _, state := range snapshot.States {
		result[state.Name] = string(state.Phase) + "  " + shorten(state.Message)
	}
	return result
}

func (w Waiter) printChanges(elapsed time.Duration, before, after map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if before[name] != after[name] {
			fmt.Fprintf(w.Output, "%4.0fs  %s  %s\n", elapsed.Seconds(), name, after[name])
		}
	}
}

func (w Waiter) stop(ctx context.Context, outcome Outcome, snapshot health.Snapshot) Outcome {
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	w.printEvents(ctx, snapshot)
	w.printLogs(ctx, snapshot)
	fmt.Fprintln(w.Output, "\nnot ready:")
	for _, state := range snapshot.States {
		if state.Phase != health.Ready {
			fmt.Fprintf(w.Output, "  %s  %s  %s\n", state.Name, state.Phase, shorten(state.Message))
		}
	}
	return outcome
}

func (w Waiter) printResult(outcome Outcome, start time.Time) {
	if outcome != "" {
		fmt.Fprintf(w.Output, "\nresult: %s after %.0fs\n", outcome, time.Since(start).Seconds())
	}
}

func (w Waiter) printEvents(ctx context.Context, snapshot health.Snapshot) {
	events, err := w.Cluster.Events(ctx)
	if err != nil {
		fmt.Fprintf(w.Output, "\nevents: %s\n", shorten(err.Error()))
		return
	}
	events = slices.DeleteFunc(events, func(event corev1.Event) bool {
		return event.Type != corev1.EventTypeWarning || !snapshot.Contains(event.InvolvedObject.UID)
	})
	slices.SortFunc(events, func(a, b corev1.Event) int { return lastSeen(a).Compare(lastSeen(b)) })
	if len(events) == 0 {
		return
	}
	fmt.Fprintln(w.Output, "\nwarning events:")
	for _, event := range events[max(0, len(events)-maxEvents):] {
		fmt.Fprintf(w.Output, "  %s ago  %s/%s  %s: %s\n", time.Since(lastSeen(event)).Round(time.Second),
			event.InvolvedObject.Kind, event.InvolvedObject.Name, event.Reason, shorten(event.Message))
	}
}

func lastSeen(event corev1.Event) time.Time {
	return slices.MaxFunc([]time.Time{event.LastTimestamp.Time, event.EventTime.Time, event.CreationTimestamp.Time}, time.Time.Compare)
}

func (w Waiter) printLogs(ctx context.Context, snapshot health.Snapshot) {
	var sources []health.LogSource
	for _, state := range snapshot.States {
		sources = append(sources, state.Logs...)
	}
	for _, source := range sources[:min(len(sources), maxLogSources)] {
		output, err := w.Cluster.Logs(ctx, source.Pod, source.Container, source.Previous, maxLogLines)
		if err != nil {
			output = err.Error()
		}
		fmt.Fprintf(w.Output, "\nlogs %s/%s:\n", source.Pod, source.Container)
		for line := range strings.Lines(cmp.Or(output, "(empty)")) {
			fmt.Fprintf(w.Output, "  %s\n", shorten(line))
		}
	}
}

func shorten(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxMessage {
		return string(runes[:maxMessage]) + "..."
	}
	return text
}
