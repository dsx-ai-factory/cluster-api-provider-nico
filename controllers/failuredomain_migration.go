// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
)

const failureDomainMigrationPageSize = 500

// MigrateFailureDomainStatus rewrites the scalar status.failureDomain that
// earlier releases stored into the status.failureDomain.observed object.
//
// Call it before the manager starts. A typed read cannot decode a stored
// scalar, so the NicoMachine informer fails until every scalar is gone. The
// migration reads unstructured objects for that reason. It is idempotent and
// leaves objects that already use the object form untouched. An empty
// namespace migrates every namespace.
func MigrateFailureDomainStatus(ctx context.Context, c client.Client, namespace string) error {
	log := ctrl.LoggerFrom(ctx).WithName("failure-domain-migration")
	migrated := 0
	var continueToken string

	for {
		opts := []client.ListOption{client.Limit(failureDomainMigrationPageSize), client.Continue(continueToken)}
		if namespace != "" {
			opts = append(opts, client.InNamespace(namespace))
		}
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(infrav1.GroupVersion.WithKind("NicoMachineList"))
		if err := c.List(ctx, list, opts...); err != nil {
			return fmt.Errorf("listing NicoMachines: %w", err)
		}
		for i := range list.Items {
			machine := &list.Items[i]
			value, _, _ := unstructured.NestedFieldNoCopy(machine.Object, "status", "failureDomain")
			scalar, isScalar := value.(string)
			if !isScalar {
				continue
			}
			// A merge patch replaces the scalar with the object, or removes it when empty.
			var domain any
			if scalar != "" {
				domain = map[string]any{"observed": scalar}
			}
			patch, err := json.Marshal(map[string]any{"status": map[string]any{"failureDomain": domain}})
			if err != nil {
				return fmt.Errorf("building failure domain status patch: %w", err)
			}
			if err := c.Status().Patch(ctx, machine, client.RawPatch(types.MergePatchType, patch)); err != nil {
				return fmt.Errorf("migrating failure domain status of NicoMachine %s/%s: %w", machine.GetNamespace(), machine.GetName(), err)
			}
			migrated++
		}
		if continueToken = list.GetContinue(); continueToken == "" {
			break
		}
	}

	if migrated > 0 {
		log.Info("migrated NicoMachine failure domain status", "count", migrated)
	}
	return nil
}
