// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
)

func nicoMachineWithStatus(namespace, name string, status map[string]any) *unstructured.Unstructured {
	machine := &unstructured.Unstructured{Object: map[string]any{}}
	machine.SetGroupVersionKind(infrav1.GroupVersion.WithKind("NicoMachine"))
	machine.SetNamespace(namespace)
	machine.SetName(name)
	if status != nil {
		machine.Object["status"] = status
	}
	return machine
}

func TestMigrateFailureDomainStatus(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		status    map[string]any
		want      any
	}{
		{name: "scalar becomes observed", namespace: "a", status: map[string]any{"failureDomain": "fd-a"}, want: map[string]any{"observed": "fd-a"}},
		{name: "empty scalar is removed", namespace: "a", status: map[string]any{"failureDomain": ""}},
		{name: "object is untouched", namespace: "a", status: map[string]any{"failureDomain": map[string]any{"attempted": "fd-b"}}, want: map[string]any{"attempted": "fd-b"}},
		{name: "missing status is untouched", namespace: "a"},
		{name: "other namespace is skipped", namespace: "b", status: map[string]any{"failureDomain": "fd-a"}, want: "fd-a"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The scheme stays empty so the fake client keeps objects unstructured.
			// A typed scheme would fail to decode the scalar, as the manager does.
			machine := nicoMachineWithStatus(tc.namespace, "m", tc.status)
			c := crfake.NewClientBuilder().WithScheme(runtime.NewScheme()).WithObjects(machine).WithStatusSubresource(machine).Build()

			for range 2 { // The second pass checks idempotence.
				if err := MigrateFailureDomainStatus(context.Background(), c, "a"); err != nil {
					t.Fatalf("MigrateFailureDomainStatus() error = %v", err)
				}
			}

			got := nicoMachineWithStatus("", "", nil)
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(machine), got); err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			value, _, _ := unstructured.NestedFieldNoCopy(got.Object, "status", "failureDomain")
			if !reflect.DeepEqual(value, tc.want) {
				t.Fatalf("status.failureDomain = %#v, want %#v", value, tc.want)
			}
		})
	}
}

// TestMigrateFailureDomainStatusUpgrade runs the migration against a real API
// server that holds a stored scalar status.failureDomain, as after an upgrade
// from an earlier release.
func TestMigrateFailureDomainStatusUpgrade(t *testing.T) {
	ctx := t.Context()
	environment := &envtest.Environment{UseExistingCluster: new(false)}
	config, err := environment.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, environment.Stop()) })

	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", "infrastructure.cluster.x-k8s.io_nicomachines.yaml"))
	require.NoError(t, err)
	current := &unstructured.Unstructured{}
	require.NoError(t, yaml.Unmarshal(raw, &current.Object))

	// The earlier release's CRD differs only in status.failureDomain being a string.
	earlier := current.DeepCopy()
	versions, _, err := unstructured.NestedSlice(earlier.Object, "spec", "versions")
	require.NoError(t, err)
	version := versions[0].(map[string]any)
	require.NoError(t, unstructured.SetNestedField(version, map[string]any{"type": "string"},
		"schema", "openAPIV3Schema", "properties", "status", "properties", "failureDomain"))
	require.NoError(t, unstructured.SetNestedSlice(earlier.Object, versions, "spec", "versions"))

	scheme := runtime.NewScheme()
	require.NoError(t, infrav1.AddToScheme(scheme))
	c, err := client.New(config, client.Options{Scheme: scheme})
	require.NoError(t, err)
	require.NoError(t, c.Create(ctx, earlier))

	machine := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": infrav1.GroupVersion.String(),
		"kind":       "NicoMachine",
		"metadata":   map[string]any{"name": "machine-1", "namespace": "default"},
		"spec":       map[string]any{"vpcID": "vpc-1", "machineID": "machine-1", "autoNetwork": true},
	}}
	require.Eventually(t, func() bool { return c.Create(ctx, machine) == nil }, 30*time.Second, 200*time.Millisecond)
	machine.Object["status"] = map[string]any{"failureDomain": "fd-a"}
	require.NoError(t, c.Status().Update(ctx, machine))

	// Install the CRD of this release over the earlier one.
	stored := &unstructured.Unstructured{}
	stored.SetGroupVersionKind(earlier.GroupVersionKind())
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(earlier), stored))
	current.SetResourceVersion(stored.GetResourceVersion())
	require.NoError(t, c.Update(ctx, current))

	// A typed read cannot decode the stored scalar, which is why the migration reads unstructured.
	key := client.ObjectKeyFromObject(machine)
	require.Error(t, c.Get(ctx, key, &infrav1.NicoMachine{}))

	// The patch passes validation only after the new schema is served, so retry until then.
	require.Eventually(t, func() bool {
		return MigrateFailureDomainStatus(ctx, c, "") == nil
	}, 30*time.Second, 500*time.Millisecond)

	migrated := &infrav1.NicoMachine{}
	require.NoError(t, c.Get(ctx, key, migrated))
	require.Equal(t, "fd-a", migrated.Status.FailureDomain.Observed)
	require.NoError(t, MigrateFailureDomainStatus(ctx, c, ""), "second pass")
}
