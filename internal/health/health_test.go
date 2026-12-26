package health

import (
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func object(t *testing.T, manifest string) *unstructured.Unstructured {
	t.Helper()
	data, err := yaml.YAMLToJSON([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	result := &unstructured.Unstructured{}
	if err := result.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	return result
}

const helmReleaseReady = `
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata: {name: app, namespace: media, uid: hr}
status: {conditions: [{type: Ready, status: "True"}]}`

const deployment = `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: app
  uid: deploy
  annotations: {deployment.kubernetes.io/revision: "2"}
  labels: {helm.toolkit.fluxcd.io/name: app, helm.toolkit.fluxcd.io/namespace: media}
spec: {replicas: 1}
status:
  replicas: 1
  updatedReplicas: 1
  readyReplicas: 1
  availableReplicas: 1
  conditions: [{type: Available, status: "True"}]`

func replicaSet(revision string) string {
	return `
apiVersion: apps/v1
kind: ReplicaSet
metadata:
  name: app-` + revision + `
  uid: rs-` + revision + `
  annotations: {deployment.kubernetes.io/revision: "` + revision + `"}
  ownerReferences: [{uid: deploy}]`
}

func crashingPod(replicaSetRevision string) string {
	return `
apiVersion: v1
kind: Pod
metadata: {name: app-pod, uid: pod, ownerReferences: [{uid: rs-` + replicaSetRevision + `}]}
status:
  phase: Running
  containerStatuses:
  - {name: main, restartCount: 3, state: {waiting: {reason: CrashLoopBackOff}}}`
}

func TestReadyHelmReleaseWithCrashingPodFails(t *testing.T) {
	snapshot := Evaluate(1,
		[]*unstructured.Unstructured{object(t, helmReleaseReady)},
		[]*unstructured.Unstructured{object(t, deployment), object(t, replicaSet("2")), object(t, crashingPod("2"))})

	if !snapshot.Has(Failed) {
		t.Fatalf("want a failure, got %+v", snapshot.States)
	}
	logs := snapshot.States[len(snapshot.States)-1].Logs
	if len(logs) != 1 || !logs[0].Previous {
		t.Fatalf("want the logs of the previous container, got %+v", logs)
	}
}

func TestPodOfOldReplicaSetIsIgnored(t *testing.T) {
	snapshot := Evaluate(1,
		[]*unstructured.Unstructured{object(t, deployment)},
		[]*unstructured.Unstructured{object(t, replicaSet("1")), object(t, replicaSet("2")), object(t, crashingPod("1"))})

	if snapshot.Has(Failed) || snapshot.Has(Waiting) {
		t.Fatalf("want ready, got %+v", snapshot.States)
	}
}

func TestFailedJobPodCountsOnlyWhenJobFailed(t *testing.T) {
	const failedPod = `
apiVersion: v1
kind: Pod
metadata: {name: app-pod, uid: pod, ownerReferences: [{uid: job}]}
status: {phase: Failed, containerStatuses: [{name: main, state: {terminated: {exitCode: 1, reason: Error}}}]}`
	job := func(condition string) string {
		return `
apiVersion: batch/v1
kind: Job
metadata: {name: app, uid: job}
status: {startTime: "2026-12-26T00:00:00Z", conditions: [{type: ` + condition + `, status: "True"}]}`
	}
	evaluateJob := func(condition string) Snapshot {
		return Evaluate(1, []*unstructured.Unstructured{object(t, job(condition))}, []*unstructured.Unstructured{object(t, failedPod)})
	}

	if snapshot := evaluateJob("Complete"); snapshot.Has(Failed) {
		t.Fatalf("a retry succeeded, got %+v", snapshot.States)
	}
	if states := evaluateJob("Failed").States; len(states) != 2 || len(states[1].Logs) != 1 {
		t.Fatalf("want the logs of the failed pod, got %+v", states)
	}
}

func TestMissingTargetWaits(t *testing.T) {
	if !Evaluate(1, nil, nil).Has(Waiting) {
		t.Fatal("want a wait for the missing target")
	}
}

func TestPhaseOfSingleObject(t *testing.T) {
	kustomization := func(status, reason string) string {
		return `
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata: {name: app, uid: ks, generation: 2}
status: {conditions: [{type: Ready, status: "` + status + `", reason: ` + reason + `, observedGeneration: 2}]}`
	}
	pod := func(status string) string {
		return "apiVersion: v1\nkind: Pod\nmetadata: {name: app, uid: pod}\nstatus: " + status
	}
	job := func(status string) string {
		return "apiVersion: batch/v1\nkind: Job\nmetadata: {name: app, uid: job}\nstatus: " + status
	}
	backup := func(status string) string {
		return "apiVersion: volsync.backube/v1alpha1\nkind: ReplicationSource\nmetadata: {name: app, uid: backup}\n" +
			"spec: {trigger: {manual: second}}\nstatus: " + status
	}
	readyPod := func(age time.Duration) string {
		return pod(`{phase: Running, conditions: [{type: Ready, status: "True", lastTransitionTime: "` +
			time.Now().Add(-age).UTC().Format(time.RFC3339) + `"}]}`)
	}
	tests := map[string]struct {
		manifest string
		want     Phase
	}{
		"flux ready":            {kustomization("True", "ReconciliationSucceeded"), Ready},
		"flux in progress":      {kustomization("Unknown", "Progressing"), Waiting},
		"flux build failed":     {kustomization("False", "BuildFailed"), Failed},
		"flux dependency waits": {kustomization("False", "DependencyNotReady"), Waiting},
		"flux failure is old": {
			strings.Replace(kustomization("False", "BuildFailed"), "observedGeneration: 2", "observedGeneration: 1", 1), Waiting},
		"flux reconcile is not done": {
			strings.Replace(kustomization("True", "ReconciliationSucceeded"), "generation: 2",
				`generation: 2, annotations: {reconcile.fluxcd.io/requestedAt: "1"}`, 1), Waiting},
		"backup runs":        {backup("{lastManualSync: first, lastSyncTime: a, latestMoverStatus: {result: Failed}}"), Waiting},
		"backup done":        {backup("{lastManualSync: second, lastSyncTime: a, latestMoverStatus: {result: Successful}}"), Ready},
		"backup failed":      {backup("{lastManualSync: second, lastSyncTime: a, latestMoverStatus: {result: Failed}}"), Failed},
		"unknown kind":       {"apiVersion: example.com/v1\nkind: Widget\nmetadata: {name: app, uid: widget}", Failed},
		"pod succeeded":      {pod("{phase: Succeeded}"), Ready},
		"pod failed":         {pod("{phase: Failed}"), Failed},
		"pod ready":          {readyPod(time.Minute), Ready},
		"pod ready just now": {readyPod(0), Waiting},
		"job runs":           {job(`{startTime: "2026-12-26T00:00:00Z", active: 1}`), Waiting},
		"job complete": {
			job(`{startTime: "2026-12-26T00:00:00Z", succeeded: 1, conditions: [{type: Complete, status: "True"}]}`), Ready},
		"job failed": {
			job(`{startTime: "2026-12-26T00:00:00Z", failed: 1, conditions: [{type: Failed, status: "True"}]}`), Failed},
		"container exited": {
			pod("{phase: Running, containerStatuses: [{name: main, state: {terminated: {exitCode: 3, reason: Error}}}]}"), Failed},
		"container creating": {
			pod("{phase: Pending, containerStatuses: [{name: main, state: {waiting: {reason: ContainerCreating}}}]}"), Waiting},
		"image pull error": {
			pod("{phase: Pending, containerStatuses: [{name: main, state: {waiting: {reason: ImagePullBackOff}}}]}"), Failed},
		"init container crash": {
			pod("{phase: Pending, initContainerStatuses: [{name: init, state: {waiting: {reason: CrashLoopBackOff}}}]}"), Failed},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := evaluate(object(t, test.manifest)); got.Phase != test.want {
				t.Fatalf("got %+v, want %s", got, test.want)
			}
		})
	}
}
