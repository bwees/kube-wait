package health

import (
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

// ReconcileRequest asks a Flux controller to reconcile. The controller copies the value to the status when it is done.
const ReconcileRequest = "reconcile.fluxcd.io/requestedAt"

const (
	fluxGroupSuffix          = ".fluxcd.io"
	conditionReady           = "Ready"
	reasonDependencyNotReady = "DependencyNotReady"
)

func IsFlux(object *unstructured.Unstructured) bool {
	return strings.HasSuffix(object.GroupVersionKind().Group, fluxGroupSuffix)
}

func evaluateFlux(object *unstructured.Unstructured, state State) State {
	var flux struct {
		Status struct {
			Conditions             []metav1.Condition `json:"conditions"`
			LastHandledReconcileAt string             `json:"lastHandledReconcileAt"`
		} `json:"status"`
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &flux); err != nil {
		state.Message = err.Error()
		return state
	}
	ready := meta.FindStatusCondition(flux.Status.Conditions, conditionReady)
	if ready != nil && ready.ObservedGeneration >= object.GetGeneration() {
		state.Message = ready.Reason + ": " + ready.Message
		if ready.Status == metav1.ConditionFalse && ready.Reason != reasonDependencyNotReady {
			state.Phase = Failed
		}
	}
	if requested := object.GetAnnotations()[ReconcileRequest]; requested != "" && requested != flux.Status.LastHandledReconcileAt {
		state.Phase = Waiting
		state.Message = "reconcile requested; last state: " + state.Message
	}
	return state
}
