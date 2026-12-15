// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e
// +build e2e

package e2e

import (
	"fmt"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var (
	managerImage = "example.com/cluster-api-provider-nico:v0.0.1"
	environment  *Environment
)

// TestE2E runs the e2e test suite to validate the solution in an isolated environment.
// The default setup requires Kind and CertManager.
//
// To enable kubectl kuberc (use custom kubectl configurations), set: KUBECTL_KUBERC=true
// By default, kuberc is disabled to ensure consistent test behavior across different environments.
// To skip CertManager installation, set: CERT_MANAGER_INSTALL_SKIP=true
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	_, _ = fmt.Fprintf(GinkgoWriter, "Starting cluster-api-provider-nico e2e test suite\n")
	RunSpecs(t, "e2e suite")
}

var _ = SynchronizedBeforeSuite(func() {
	environment = &Environment{Context: kindContext()}
	environment.Start()
}, func() {
	if environment == nil {
		environment = &Environment{Context: kindContext()}
	}
	configureKubectlKubeRC()
})

var _ = SynchronizedAfterSuite(func() {}, func() {
	environment.Stop()
})

var _ = AfterEach(func() {
	if CurrentSpecReport().Failed() {
		environment.WriteDiagnostics()
	}
})
