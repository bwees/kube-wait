package health

import (
	"cmp"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	volSyncGroup      = "volsync.backube"
	moverResultFailed = "Failed"
)

func evaluateVolSync(object *unstructured.Unstructured, state State) State {
	field := func(path ...string) string {
		value, _, _ := unstructured.NestedString(object.Object, path...)
		return value
	}
	requested := field("spec", "trigger", "manual")
	result := field("status", "latestMoverStatus", "result")
	state.Message = fmt.Sprintf("last sync %s: %s", cmp.Or(field("status", "lastSyncTime"), "never"), cmp.Or(result, "no result"))
	switch {
	case requested != "" && requested != field("status", "lastManualSync"):
		state.Phase = Waiting
		state.Message = "manual sync " + requested + " is not done; " + state.Message
	case result == moverResultFailed:
		state.Phase = Failed
	case field("status", "lastSyncTime") == "":
		state.Phase = Waiting
	}
	return state
}
