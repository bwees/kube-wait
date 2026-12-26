package wait

import (
	"context"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const controllerDelay = 5 * time.Second

type fluxCluster struct {
	objects   map[string]*unstructured.Unstructured
	requested *[]string
}

func (f fluxCluster) Get(_ context.Context, resources ...string) ([]*unstructured.Unstructured, error) {
	var found []*unstructured.Unstructured
	for _, resource := range resources {
		if object := f.objects[resource]; object != nil {
			found = append(found, object.DeepCopy())
		}
	}
	return found, nil
}

func (f fluxCluster) Annotate(_ context.Context, resource, key, value string) error {
	*f.requested = append(*f.requested, resource)
	object := f.objects[resource]
	object.SetAnnotations(map[string]string{key: value})
	time.AfterFunc(controllerDelay, func() {
		_ = unstructured.SetNestedField(object.Object, value, "status", "lastHandledReconcileAt")
	})
	return nil
}

func (fluxCluster) Events(context.Context) ([]corev1.Event, error) { return nil, nil }

func (fluxCluster) Logs(context.Context, string, string, bool, int) (string, error) { return "", nil }

func fluxObject(group, kind, name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": group + "/v1", "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": "flux-system", "uid": kind + name},
		"spec":     spec,
		"status":   map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	}}
}

func ref(kind, name string) map[string]any { return map[string]any{"kind": kind, "name": name} }

func TestReconcileStartsAtTheRootSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			git       = "gitrepository.source.toolkit.fluxcd.io/repo"
			generator = "artifactgenerator.source.extensions.fluxcd.io/cluster"
			artifact  = "externalartifact.source.toolkit.fluxcd.io/app"
			target    = "ks/app"
		)
		var requested []string
		cluster := fluxCluster{requested: &requested, objects: map[string]*unstructured.Unstructured{
			git:       fluxObject(sourceGroup, "GitRepository", "repo", nil),
			generator: fluxObject(generatorGroup, kindArtifactGenerator, "cluster", map[string]any{"sources": []any{ref("GitRepository", "repo")}}),
			artifact:  fluxObject(sourceGroup, kindExternalArtifact, "app", map[string]any{"sourceRef": ref(kindArtifactGenerator, "cluster")}),
			target:    fluxObject("kustomize.toolkit.fluxcd.io", kindKustomization, "app", map[string]any{"sourceRef": ref(kindExternalArtifact, "app")}),
		}}
		start := time.Now()
		waiter := Waiter{Cluster: cluster, Output: io.Discard, Idle: time.Minute, Timeout: time.Minute}

		outcome, err := waiter.Reconcile(t.Context(), func(string) Cluster { return cluster }, []string{target})

		if err != nil || outcome != Ready {
			t.Fatalf("got %s, %v", outcome, err)
		}
		if want := []string{git, generator, target}; !slices.Equal(requested, want) {
			t.Fatalf("got %v, want %v", requested, want)
		}
		if elapsed := time.Since(start); elapsed < 3*controllerDelay {
			t.Fatalf("did not wait for each controller, stopped after %s", elapsed)
		}
	})
}
