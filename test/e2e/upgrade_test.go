// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package e2e

import . "github.com/onsi/ginkgo/v2"

var _ = Describe("Template upgrade", Serial, func() {
	It("replaces every node when the infrastructure machine templates change", func() {
		const revision = "2"
		cluster := environment.CreateWorkloadCluster("capnico-upgrade")
		cluster.WaitForHealthy()
		controlPlane, worker := cluster.SnapshotMachines()

		By("creating revised infrastructure templates for the control plane and workers")
		controlPlaneTemplate := cluster.CreateTemplateRevision(cluster.ControlPlaneName(), revision)
		workerTemplate := cluster.CreateTemplateRevision(cluster.WorkersName(), revision)

		By("rotating the control plane infrastructure template")
		cluster.RotateControlPlaneTemplate(controlPlaneTemplate)
		cluster.WaitForControlPlaneReplacement(controlPlane, revision)

		By("rotating the worker infrastructure template")
		cluster.RotateWorkerTemplate(workerTemplate)
		cluster.WaitForWorkerReplacement(worker, revision)

		By("verifying that every original node is replaced and the cluster is available")
		cluster.ExpectAllMachinesReplaced(controlPlane, worker, revision)
	})
})
