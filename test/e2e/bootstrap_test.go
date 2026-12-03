// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e
// +build e2e

package e2e

import . "github.com/onsi/ginkgo/v2"

var _ = Describe("Bootstrap", Serial, func() {
	It("bootstraps a real workload cluster via KubeadmControlPlane", func() {
		cluster := environment.CreateWorkloadCluster("capnico-bootstrap")
		cluster.WaitForHealthy()
	})
})
