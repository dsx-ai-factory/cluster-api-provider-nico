// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	eventsv1 "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/internal/fake"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/pkg/test/fixture"
)

const (
	timeout          = 60 * time.Second
	testMachine      = "nicomachine-1"
	testOwnerMachine = "machine-1"
)

func nicoMachineCaseSet(description, dirPrefix string, defineSteps func(*fixture.Case, fixture.CaseSet)) fixture.CaseSet {
	reconcileLocks := make(map[*fixture.Case]*sync.RWMutex)
	return fixture.CaseSet{
		Description:          description,
		DirPrefix:            dirPrefix,
		MaskExpectedMetadata: true,
		SchemeFn:             newScheme,
		EnvironmentFn:        newEnvironment,
		CompareObjects: func() []client.ObjectList {
			return []client.ObjectList{
				&infrav1.NicoClusterList{},
				&infrav1.NicoMachineList{},
				&eventsv1.EventList{},
			}
		},
		Setup: func(ctx ginkgo.SpecContext, tc *fixture.Case, _ fixture.CaseSet) {
			tc.IncludeEvent = func(event eventsv1.Event) bool {
				return event.ReportingController == "nicomachine-controller" &&
					((event.Regarding.Kind == "Machine" && event.Regarding.Name == testOwnerMachine) ||
						(event.Regarding.Kind == "NicoMachine" && event.Regarding.Name == testMachine))
			}
			tc.Client = client.WithFieldOwner(tc.Client, "capnico-envtest")
			gomega.Expect(tc.CreateObjects(ctx)).To(gomega.Succeed())
			gomega.Expect(applyMachineStatusFixture(ctx, tc)).To(gomega.Succeed())
			gomega.Expect(applyNicoMachineStatusFixture(ctx, tc)).To(gomega.Succeed())
			workloadFactory, workloadClient, err := seedWorkloadClient(tc)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			if tc.HasInput("input_workload_objects.yaml") {
				tc.AddGolden("expected_workload_objects.yaml", func(ctx context.Context) (string, error) {
					return dumpWorkloadNodes(ctx, workloadClient)
				})
			}
			if input, ok := tc.Input("input_machine_annotation_key.txt"); ok {
				annotation := strings.TrimSpace(input)
				tc.AddGolden("expected_machine_annotation.txt", func(ctx context.Context) (string, error) {
					machine := &clusterv1.Machine{}
					if err := tc.Client.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: testOwnerMachine}, machine); err != nil {
						return "", err
					}
					return machine.Annotations[annotation] + "\n", nil
				})
			}
			gomega.Expect(wireOwnerReferences(ctx, tc.Client, tc.Scheme)).To(gomega.Succeed())

			server := fake.New()
			caseFakes.Store(tc.Name, server)
			gomega.Expect(seedFakeResources(tc, server)).To(gomega.Succeed())
			tc.AddGolden("expected_nico.yaml", func(context.Context) (string, error) {
				return server.Dump()
			})

			endpoint := startFakeForCase(server, tc)
			gomega.Expect(pointIdentitySecretsAtFake(ctx, tc.Client, endpoint)).To(gomega.Succeed())

			lock := new(sync.RWMutex)
			reconcileLocks[tc] = lock
			// Read the result after the fixture acquires the reconcile lock. The
			// same machine key is processed serially by its controller.
			var reconcileResult string
			resultMachine, captureResult := tc.Input("input_capture_reconcile_result.txt")
			resultMachine = strings.TrimSpace(resultMachine)
			if captureResult {
				tc.AddGolden("expected_reconcile_result.yaml", func(context.Context) (string, error) {
					return reconcileResult, nil
				})
			}
			wrap := func(next reconcile.Reconciler) reconcile.Reconciler {
				return reconcile.Func(func(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
					// Try to grab the write lock, if we can not we know
					// we have a golden file comparison happening so we should do nothing
					// and wait for shutdown
					if !lock.TryRLock() {
						<-ctx.Done()
						return reconcile.Result{}, ctx.Err()
					}
					defer lock.RUnlock()

					result, err := next.Reconcile(ctx, req)
					if captureResult && req.Namespace == testNamespace && req.Name == resultMachine {
						reconcileResult = fmt.Sprintf("error: %t\nrequeueAfter: %s\n", err != nil, result.RequeueAfter)
					}
					return result, err
				})
			}
			startReconcilers(ctx, tc, workloadFactory, wrap)
		},
		DefineSteps: func(tc *fixture.Case, set fixture.CaseSet) {
			defineSteps(tc, set)
			ginkgo.It("waits for reconciliation to complete", func() {
				// Block until the current reconciles, if any, completes to ensure all
				// writes to the object under test have completed
				reconcileLocks[tc].Lock()
			})
		},
	}
}

// IMPORTANT: Read docs/writing-tests.md. There is ZERO reason that you should
// have to add or update a case set.
// Represents a provisioned CR at generation 2 after CAPNICo sets providerID.
var _ = fixture.DescribeCaseSet(nicoMachineCaseSet(
	"NicoMachine create reconciliation ending provisioned",
	"nicomachine-create-provisioned-",
	func(tc *fixture.Case, _ fixture.CaseSet) {
		ginkgo.It("reconciles the initial NicoMachine", func(ctx ginkgo.SpecContext) {
			gomega.Eventually(func(g gomega.Gomega) {
				nicoMachine := &infrav1.NicoMachine{}
				g.Expect(tc.Client.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: testMachine}, nicoMachine)).To(gomega.Succeed())
				provisioned := conditions.Get(nicoMachine, infrav1.MachineProvisionedCondition)
				g.Expect(provisioned).NotTo(gomega.BeNil())
				g.Expect(provisioned.Status).To(gomega.Equal(metav1.ConditionTrue), "condition: %+v", provisioned)
				g.Expect(nicoMachine.Generation).To(gomega.BeNumerically(">", 1))
				g.Expect(provisioned.ObservedGeneration).To(gomega.Equal(nicoMachine.Generation))
			}).WithTimeout(timeout).WithPolling(time.Second).Should(gomega.Succeed())
		})
	},
))

// IMPORTANT: Read docs/writing-tests.md. There is ZERO reason that you should
// have to add or update a case set.
// Represents an unprovisioned CR at generation 1.
var _ = fixture.DescribeCaseSet(nicoMachineCaseSet(
	"NicoMachine create reconciliation ending not provisioned",
	"nicomachine-create-not-provisioned-",
	func(tc *fixture.Case, _ fixture.CaseSet) {
		ginkgo.It("reconciles the initial NicoMachine", func(ctx ginkgo.SpecContext) {
			gomega.Eventually(func(g gomega.Gomega) {
				nicoMachines := &infrav1.NicoMachineList{}
				g.Expect(tc.Client.List(ctx, nicoMachines)).To(gomega.Succeed())
				for i := range nicoMachines.Items {
					provisioned := conditions.Get(&nicoMachines.Items[i], infrav1.MachineProvisionedCondition)
					g.Expect(provisioned).NotTo(gomega.BeNil())
					g.Expect(provisioned.Status).To(gomega.Equal(metav1.ConditionFalse))
					g.Expect(provisioned.ObservedGeneration).To(gomega.Equal(nicoMachines.Items[i].Generation))
				}

				nicoMachine := &infrav1.NicoMachine{}
				g.Expect(tc.Client.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: testMachine}, nicoMachine)).To(gomega.Succeed())
				g.Expect(nicoMachine.Generation).To(gomega.Equal(int64(1)))
			}).WithTimeout(timeout).WithPolling(time.Second).Should(gomega.Succeed())
		})
	},
))

// IMPORTANT: Read docs/writing-tests.md. There is ZERO reason that you should
// have to add or update a case set.
// Represents a provisioned CR at generation 2 after a spec update.
var _ = fixture.DescribeCaseSet(nicoMachineCaseSet(
	"NicoMachine update reconciliation ending provisioned",
	"nicomachine-update-provisioned-",
	func(tc *fixture.Case, _ fixture.CaseSet) {
		ginkgo.It("reconciles the initial NicoMachine", func(ctx ginkgo.SpecContext) {
			gomega.Eventually(func(g gomega.Gomega) {
				nicoMachine := &infrav1.NicoMachine{}
				g.Expect(tc.Client.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: testMachine}, nicoMachine)).To(gomega.Succeed())
				provisioned := conditions.Get(nicoMachine, infrav1.MachineProvisionedCondition)
				g.Expect(provisioned).NotTo(gomega.BeNil())
				g.Expect(provisioned.Status).NotTo(gomega.Equal(metav1.ConditionUnknown))
				g.Expect(provisioned.ObservedGeneration).To(gomega.Equal(nicoMachine.Generation))
			}).WithTimeout(timeout).WithPolling(time.Second).Should(gomega.Succeed())
		})

		ginkgo.It("applies the NicoMachine update", func(ctx ginkgo.SpecContext) {
			gomega.Expect(tc.PatchObjects(ctx, "input_update.yaml")).To(gomega.Succeed())
		})

		ginkgo.It("reconciles the updated NicoMachine", func(ctx ginkgo.SpecContext) {
			gomega.Eventually(func(g gomega.Gomega) {
				nicoMachine := &infrav1.NicoMachine{}
				g.Expect(tc.Client.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: testMachine}, nicoMachine)).To(gomega.Succeed())

				provisioned := conditions.Get(nicoMachine, infrav1.MachineProvisionedCondition)
				g.Expect(provisioned).NotTo(gomega.BeNil())
				g.Expect(provisioned.Status).To(gomega.Equal(metav1.ConditionTrue))

				g.Expect(nicoMachine.Generation).To(gomega.BeNumerically(">", 2))
				g.Expect(provisioned.ObservedGeneration).To(gomega.Equal(nicoMachine.Generation))
			}).WithTimeout(timeout).WithPolling(time.Second).Should(gomega.Succeed())
		})
	},
))

// IMPORTANT: Read docs/writing-tests.md. There is ZERO reason that you should
// have to add or update a case set.
var _ = fixture.DescribeCaseSet(nicoMachineCaseSet(
	"NicoMachine delete reconciliation",
	"nicomachine-delete-",
	func(tc *fixture.Case, _ fixture.CaseSet) {
		var deletedObjects []client.Object

		ginkgo.It("reconciles the initial NicoMachine", func(ctx ginkgo.SpecContext) {
			gomega.Eventually(func(g gomega.Gomega) {
				nicoMachine := &infrav1.NicoMachine{}
				g.Expect(tc.Client.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: testMachine}, nicoMachine)).To(gomega.Succeed())
				provisioned := conditions.Get(nicoMachine, infrav1.MachineProvisionedCondition)
				g.Expect(provisioned).NotTo(gomega.BeNil())
				g.Expect(provisioned.Status).NotTo(gomega.Equal(metav1.ConditionUnknown))
				g.Expect(provisioned.ObservedGeneration).To(gomega.Equal(nicoMachine.Generation))
			}).WithTimeout(timeout).WithPolling(time.Second).Should(gomega.Succeed())
		})

		ginkgo.It("deletes the selected objects", func(ctx ginkgo.SpecContext) {
			var err error
			deletedObjects, err = tc.DeleteObjects(ctx, "input_delete.yaml")
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
		})

		ginkgo.It("reconciles the object deletion", func(ctx ginkgo.SpecContext) {
			gomega.Eventually(func(g gomega.Gomega) {
				for _, object := range deletedObjects {
					actual := object.DeepCopyObject().(client.Object)
					err := tc.Client.Get(ctx, client.ObjectKeyFromObject(object), actual)
					g.Expect(apierrors.IsNotFound(err)).To(gomega.BeTrue())
				}
			}).WithTimeout(timeout).WithPolling(time.Second).Should(gomega.Succeed())
		})
	},
))
