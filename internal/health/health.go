package health

import (
	"fmt"
	"slices"

	"github.com/fluxcd/cli-utils/pkg/kstatus/status"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

type Phase string

const (
	Ready   Phase = "Ready"
	Waiting Phase = "Waiting"
	Failed  Phase = "Failed"
)

const (
	kindJob        = "Job"
	kindPod        = "Pod"
	kindReplicaSet = "ReplicaSet"

	revisionAnnotation   = "deployment.kubernetes.io/revision"
	conditionJobComplete = "Complete"
	conditionJobFailed   = "Failed"
)

type LogSource struct {
	Pod       string
	Container string
	Previous  bool
}

type State struct {
	Name    string
	Phase   Phase
	Message string
	Logs    []LogSource
}

type Snapshot struct {
	States  []State
	members map[types.UID]bool
}

func (s Snapshot) Has(phase Phase) bool {
	for _, state := range s.States {
		if state.Phase == phase {
			return true
		}
	}
	return false
}

func (s Snapshot) Contains(uid types.UID) bool { return s.members[uid] }

func Evaluate(wanted int, targets, objects []*unstructured.Unstructured) Snapshot {
	snapshot := Snapshot{members: map[types.UID]bool{}}
	if len(targets) < wanted {
		message := fmt.Sprintf("%d of %d found", len(targets), wanted)
		snapshot.States = append(snapshot.States, State{Name: "targets", Phase: Waiting, Message: message})
	}
	queue := append([]*unstructured.Unstructured{}, targets...)
	for len(queue) > 0 {
		object := queue[0]
		queue = queue[1:]
		if snapshot.members[object.GetUID()] {
			continue
		}
		snapshot.members[object.GetUID()] = true
		if object.GetKind() != kindReplicaSet {
			snapshot.States = append(snapshot.States, evaluate(object))
		}
		for _, candidate := range objects {
			if isActiveChild(object, candidate) {
				queue = append(queue, candidate)
			}
		}
	}
	return snapshot
}

func isActiveChild(parent, child *unstructured.Unstructured) bool {
	if child.GetDeletionTimestamp() != nil || !isOwned(parent, child) {
		return false
	}
	switch child.GetKind() {
	case kindReplicaSet:
		return child.GetAnnotations()[revisionAnnotation] == parent.GetAnnotations()[revisionAnnotation]
	case kindPod:
		if parent.GetKind() == kindJob && hasJobCondition(parent, conditionJobFailed) {
			return true
		}
		phase, _, _ := unstructured.NestedString(child.Object, "status", "phase")
		return phase != string(corev1.PodFailed) && phase != string(corev1.PodSucceeded)
	}
	return true
}

func isOwned(parent, child *unstructured.Unstructured) bool {
	for _, owner := range child.GetOwnerReferences() {
		if owner.UID == parent.GetUID() {
			return true
		}
	}
	group := parent.GroupVersionKind().Group
	labels := child.GetLabels()
	return IsFlux(parent) &&
		labels[group+"/name"] == parent.GetName() &&
		labels[group+"/namespace"] == parent.GetNamespace()
}

func evaluate(object *unstructured.Unstructured) State {
	state := State{Name: object.GetKind() + "/" + object.GetName(), Phase: Waiting}
	result, err := status.Compute(object)
	if err != nil {
		state.Message = err.Error()
		return state
	}
	state.Message = result.Message
	switch result.Status {
	case status.CurrentStatus:
		state.Phase = Ready
	case status.FailedStatus:
		state.Phase = Failed
	}
	if object.GetKind() == kindPod {
		return evaluatePod(object, state)
	}
	if IsFlux(object) {
		return evaluateFlux(object, state)
	}
	if object.GroupVersionKind().Group == volSyncGroup {
		return evaluateVolSync(object, state)
	}
	if state.Phase == Ready && !hasReadyState(object) {
		state.Phase = Failed
		state.Message = "kube-wait does not know when this kind is ready"
	}
	if object.GetKind() == kindJob && state.Phase == Ready && !hasJobCondition(object, conditionJobComplete) {
		state.Phase = Waiting
	}
	return state
}

func hasReadyState(object *unstructured.Unstructured) bool {
	withConditions, err := status.GetObjectWithConditions(object.Object)
	return err == nil && (status.GetLegacyConditionsFn(object) != nil || len(withConditions.Status.Conditions) > 0)
}

func hasJobCondition(object *unstructured.Unstructured, name string) bool {
	withConditions, err := status.GetObjectWithConditions(object.Object)
	return err == nil && slices.ContainsFunc(withConditions.Status.Conditions, func(condition status.BasicCondition) bool {
		return condition.Type == name && condition.Status == corev1.ConditionTrue
	})
}
