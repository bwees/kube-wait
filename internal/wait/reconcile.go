package wait

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/bwees/kube-wait/internal/health"
)

const (
	kindArtifactGenerator = "ArtifactGenerator"
	kindExternalArtifact  = "ExternalArtifact"

	sourceGroup    = "source.toolkit.fluxcd.io"
	generatorGroup = "source.extensions.fluxcd.io"
)

type sourceRef struct {
	Kind      string
	Name      string
	Namespace string
}

func (s sourceRef) resource() string {
	group := sourceGroup
	if s.Kind == kindArtifactGenerator {
		group = generatorGroup
	}
	return strings.ToLower(s.Kind) + "." + group + "/" + s.Name
}

// Reconcile syncs the sources of the targets from the root to the last one, then the targets, and waits for each.
func (w Waiter) Reconcile(ctx context.Context, connect func(namespace string) Cluster, targets []string) (Outcome, error) {
	start := time.Now()
	objects, err := w.Cluster.Get(ctx, targets...)
	if err != nil {
		return "", err
	}
	if len(objects) < len(targets) {
		return "", fmt.Errorf("%d of %d resources found", len(objects), len(targets))
	}
	for _, object := range objects {
		if !health.IsFlux(object) {
			return "", fmt.Errorf("%s/%s is not a Flux object, --reconcile cannot sync it", object.GetKind(), object.GetName())
		}
	}
	sources, err := sourcesOf(ctx, connect, objects)
	if err != nil {
		return "", err
	}
	outcome := Ready
	for _, source := range sources {
		stage := w
		stage.Cluster = connect(source.Namespace)
		outcome, err = stage.sync(ctx, start, source.resource())
		if err != nil || outcome != Ready {
			break
		}
	}
	if err == nil && outcome == Ready {
		outcome, err = w.sync(ctx, start, targets...)
	}
	w.printResult(outcome, start)
	return outcome, err
}

func (w Waiter) sync(ctx context.Context, start time.Time, resources ...string) (Outcome, error) {
	request := start.UTC().Format(time.RFC3339Nano)
	for _, resource := range resources {
		if err := w.Cluster.Annotate(ctx, resource, health.ReconcileRequest, request); err != nil {
			return "", err
		}
	}
	w.Timeout -= time.Since(start)
	return w.watch(ctx, resources)
}

func sourcesOf(ctx context.Context, connect func(namespace string) Cluster, objects []*unstructured.Unstructured) ([]sourceRef, error) {
	var sources []sourceRef
	for _, object := range objects {
		for _, ref := range refsOf(object) {
			parents, err := connect(ref.Namespace).Get(ctx, ref.resource())
			if err != nil {
				return nil, err
			}
			upstream, err := sourcesOf(ctx, connect, parents)
			if err != nil {
				return nil, err
			}
			if ref.Kind != kindExternalArtifact {
				upstream = append(upstream, ref)
			}
			for _, source := range upstream {
				if !slices.Contains(sources, source) {
					sources = append(sources, source)
				}
			}
		}
	}
	return sources, nil
}

func refsOf(object *unstructured.Unstructured) []sourceRef {
	var raw []any
	switch object.GetKind() {
	case kindKustomization, kindExternalArtifact:
		ref, _, _ := unstructured.NestedMap(object.Object, "spec", "sourceRef")
		raw = []any{ref}
	case kindArtifactGenerator:
		raw, _, _ = unstructured.NestedSlice(object.Object, "spec", "sources")
	}
	var refs []sourceRef
	for _, item := range raw {
		fields, _ := item.(map[string]any)
		kind, _, _ := unstructured.NestedString(fields, "kind")
		name, _, _ := unstructured.NestedString(fields, "name")
		namespace, _, _ := unstructured.NestedString(fields, "namespace")
		if namespace == "" {
			namespace = object.GetNamespace()
		}
		if name != "" {
			refs = append(refs, sourceRef{Kind: kind, Name: name, Namespace: namespace})
		}
	}
	return refs
}
