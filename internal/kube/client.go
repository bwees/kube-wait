package kube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const callTimeout = 20 * time.Second

// Client runs kubectl on Host through ssh. An empty Host runs it on this machine.
type Client struct {
	Host      string
	Kubectl   string
	Namespace string
}

func (c Client) Get(ctx context.Context, resources ...string) ([]*unstructured.Unstructured, error) {
	args := append([]string{"get"}, resources...)
	output, err := c.run(ctx, append(args, "--ignore-not-found", "-o", "json")...)
	if err != nil || len(bytes.TrimSpace(output)) == 0 {
		return nil, err
	}
	decoded, err := runtime.Decode(unstructured.UnstructuredJSONScheme, output)
	if err != nil {
		return nil, fmt.Errorf("decode the kubectl output: %w", err)
	}
	list, isList := decoded.(*unstructured.UnstructuredList)
	if !isList {
		return []*unstructured.Unstructured{decoded.(*unstructured.Unstructured)}, nil
	}
	objects := make([]*unstructured.Unstructured, len(list.Items))
	for i := range list.Items {
		objects[i] = &list.Items[i]
	}
	return objects, nil
}

func (c Client) Events(ctx context.Context) ([]corev1.Event, error) {
	objects, err := c.Get(ctx, "events")
	if err != nil {
		return nil, err
	}
	events := make([]corev1.Event, len(objects))
	for i, object := range objects {
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &events[i]); err != nil {
			return nil, fmt.Errorf("decode event %s: %w", object.GetName(), err)
		}
	}
	return events, nil
}

func (c Client) Logs(ctx context.Context, pod, container string, previous bool, lines int) (string, error) {
	output, err := c.run(ctx, "logs", pod, "-c", container,
		"--previous="+strconv.FormatBool(previous), "--tail="+strconv.Itoa(lines))
	return string(output), err
}

func (c Client) Annotate(ctx context.Context, resource, key, value string) error {
	_, err := c.run(ctx, "annotate", resource, "--overwrite", key+"="+value)
	return err
}

func (c Client) run(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	script := strings.Join(append([]string{c.Kubectl, "-n", c.Namespace}, args...), " ")
	command := exec.CommandContext(ctx, "sh", "-c", script)
	if c.Host != "" {
		command = exec.CommandContext(ctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "--", c.Host, script)
	}
	output, err := command.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("no answer from the cluster: %w", ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, errors.New(strings.TrimSpace(string(exit.Stderr)))
	}
	return output, err
}
