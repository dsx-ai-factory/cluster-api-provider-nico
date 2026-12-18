// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"net/http"
	"net/http/httptest"

	nicosdk "github.com/NVIDIA/infra-controller/rest-api/sdk/standard"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/cluster-api/util/conditions"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/internal/fake"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/internal/nico"
)

// A status snapshot cannot tell whether the controller requested another reconciliation.
var _ = ginkgo.It("retries instance type inspection before importing a NICo instance", func(ctx ginkgo.SpecContext) {
	defaultNicoClientCache = nico.NewClientCache()
	server := fake.New()
	server.SeedToken("test-token")
	instance := nicosdk.NewInstance()
	instance.SetId("seeded-1")
	instance.SetVpcId("vpc-1")
	instance.SetInstanceTypeId("type-1")
	instance.SetStatus(nicosdk.INSTANCESTATUS_READY)
	server.SeedInstance("org-1", instance, 0)
	api := httptest.NewServer(server.Handler())
	defer api.Close()

	secret := &corev1.Secret{Name: "import-credentials", Namespace: testNamespace}
	secret.Data = map[string][]byte{"endpoint": []byte(api.URL), "orgID": []byte("org-1"), "token": []byte("test-token")}
	cluster := &clusterv1.Cluster{Name: testWorkloadCluster, Namespace: testNamespace}
	cluster.Annotations = map[string]string{skipNodeProviderIDReconciliationAnnotation: "true"}
	owner := &clusterv1.Machine{Name: testOwnerMachine, Namespace: testNamespace, UID: "owner"}
	owner.Labels = map[string]string{clusterv1.ClusterNameLabel: cluster.Name}
	owner.Spec.ClusterName = cluster.Name
	machine := &infrav1.NicoMachine{Name: testMachine, Namespace: testNamespace, UID: "machine"}
	machine.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(owner, clusterv1.GroupVersion.WithKind("Machine"))}
	machine.Finalizers = []string{nicoMachineFinalizer}
	machine.Spec.SiteID = "site-1"
	machine.Spec.AutoNetwork = true
	machine.Spec.IdentityRef.Name = secret.Name
	machine.Spec.ProviderID = nico.ProviderID(instance.GetId())
	machine.Spec.VPCID = instance.GetVpcId()
	machine.Spec.InstanceTypeID = instance.GetInstanceTypeId()

	scheme := newScheme()
	c := crfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(machine).WithObjects(secret, cluster, owner, machine).Build()
	r := &NicoMachineReconciler{Client: c, Scheme: scheme}
	req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(machine)}

	server.SeedInstanceType("org-1", nil, http.StatusServiceUnavailable)
	for range 2 {
		_, err := r.Reconcile(ctx, req)
		gomega.Expect(c.Get(ctx, req.NamespacedName, machine)).To(gomega.Succeed())
		gomega.Expect(machine.Status.InstanceID).To(gomega.BeEmpty())
		condition := conditions.Get(machine, infrav1.MachineProvisionedCondition)
		gomega.Expect(condition).NotTo(gomega.BeNil())
		gomega.Expect(condition.Reason).To(gomega.Equal(clusterv1.InspectionFailedReason))
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring("failed to inspect instance type")))
	}

	server.SeedInstanceType("org-1", nil, http.StatusNotFound)
	result, err := r.Reconcile(ctx, req)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(result.RequeueAfter).To(gomega.Equal(instanceTypeUnavailableWait))
	gomega.Expect(c.Get(ctx, req.NamespacedName, machine)).To(gomega.Succeed())
	gomega.Expect(machine.Status.InstanceID).To(gomega.BeEmpty())

	server.SeedInstanceType("org-1", nil, 0)
	_, err = r.Reconcile(ctx, req)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(c.Get(ctx, req.NamespacedName, machine)).To(gomega.Succeed())
	gomega.Expect(machine.Status.InstanceID).To(gomega.Equal(instance.GetId()))
	gomega.Expect(conditions.IsTrue(machine, infrav1.MachineProvisionedCondition)).To(gomega.BeTrue())
})
