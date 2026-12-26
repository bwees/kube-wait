package health

import (
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

// A container without a readiness probe is ready as soon as it starts, also when it crashes seconds later.
const readyHold = 10 * time.Second

var failedWaitingReasons = []string{
	"CrashLoopBackOff",
	"CreateContainerConfigError",
	"CreateContainerError",
	"ErrImageNeverPull",
	"ErrImagePull",
	"ImageInspectError",
	"ImagePullBackOff",
	"InvalidImageName",
	"RunContainerError",
}

func evaluatePod(object *unstructured.Unstructured, state State) State {
	var pod corev1.Pod
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &pod); err != nil {
		state.Message = err.Error()
		return state
	}
	if pod.Status.Phase == corev1.PodFailed {
		state.Phase = Failed
	}
	if state.Phase == Ready {
		return holdNewlyReady(pod, state)
	}
	var problems []string
	for _, container := range slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses) {
		problem := describe(container)
		if problem == "" {
			continue
		}
		problems = append(problems, container.Name+": "+problem)
		waiting := container.State.Waiting
		if container.State.Terminated != nil || waiting != nil && slices.Contains(failedWaitingReasons, waiting.Reason) {
			state.Phase = Failed
		}
		if waiting == nil || container.RestartCount > 0 {
			state.Logs = append(state.Logs, LogSource{Pod: pod.Name, Container: container.Name, Previous: waiting != nil})
		}
	}
	if len(problems) > 0 {
		state.Message = strings.Join(problems, "; ")
	}
	return state
}

func holdNewlyReady(pod corev1.Pod, state State) State {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue &&
			time.Since(condition.LastTransitionTime.Time) < readyHold {
			state.Phase = Waiting
			state.Message = fmt.Sprintf("ready for less than %s", readyHold)
		}
	}
	return state
}

func describe(container corev1.ContainerStatus) string {
	switch {
	case container.State.Waiting != nil:
		return strings.TrimSuffix(container.State.Waiting.Reason+": "+container.State.Waiting.Message, ": ")
	case container.State.Terminated != nil && container.State.Terminated.ExitCode != 0:
		return fmt.Sprintf("%s, exit code %d", container.State.Terminated.Reason, container.State.Terminated.ExitCode)
	case container.State.Running != nil && !container.Ready:
		return "running, not ready"
	}
	return ""
}
