// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e
// +build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/dsx-ai-factory/cluster-api-provider-nico/test/utils"
)

// Environment owns the provider and fake infrastructure in the Makefile-managed Kind cluster.
type Environment struct {
	Context                  string
	shouldCleanupCertManager bool
}

func (e *Environment) Kubectl(args ...string) *exec.Cmd {
	return exec.Command("kubectl", append([]string{"--context", e.Context}, args...)...)
}

func (e *Environment) Start() {
	By("building the manager image")
	cmd := exec.Command("make", "docker-build", fmt.Sprintf("IMG=%s", managerImage))
	_, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Failed to build the manager image")

	By("loading the manager image on Kind")
	Expect(utils.LoadImageToKindClusterWithName(managerImage)).To(Succeed())
	configureKubectlKubeRC()
	e.setupCertManager()
	By("building the fake NICo image")
	cmd = exec.Command("docker", "build", "-f", "Dockerfile.fake", "-t", fakeDockerImage, ".")
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to build the fake NICo image")

	By("loading the fake NICo image on Kind")
	Expect(utils.LoadImageToKindClusterWithName(fakeDockerImage)).To(Succeed())

	// clusterctl init does not wait for its webhook deployments to become available.
	By("waiting for the Cluster API webhooks to be ready")
	for _, deployment := range []struct{ namespace, name string }{
		{"capi-system", "capi-controller-manager"},
		{"capi-kubeadm-bootstrap-system", "capi-kubeadm-bootstrap-controller-manager"},
		{"capi-kubeadm-control-plane-system", "capi-kubeadm-control-plane-controller-manager"},
	} {
		cmd = e.Kubectl("wait", "deployment/"+deployment.name,
			"-n", deployment.namespace, "--for", "condition=Available", "--timeout", "2m")
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), fmt.Sprintf("%s did not become available", deployment.name))
	}

	By("creating the manager namespace")
	_, err = utils.Run(e.Kubectl("create", "namespace", namespace))
	Expect(err).NotTo(HaveOccurred())
	_, err = utils.Run(e.Kubectl("label", "namespace", namespace,
		"pod-security.kubernetes.io/enforce=restricted"))
	Expect(err).NotTo(HaveOccurred())

	By("installing CRDs")
	cmd = exec.Command("make", "install")
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to install CRDs")

	By("deploying the controller-manager")
	cmd = exec.Command("make", "deploy", "DEPLOY_CONFIG="+managerKustomizationPath)
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to deploy the controller-manager")

	By("waiting for the CAPNICo admission webhook to be ready")
	cmd = e.Kubectl("rollout", "status",
		"deployment/controller-manager", "-n", "capnico-system", "--timeout=2m")
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "CAPNICo controller-manager did not become ready")

	By("deploying the fake NICo API")
	cmd = e.Kubectl("apply", "-f", "hack/tilt/fake-nico-api.yaml")
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to deploy the fake NICo API")

	By("switching the fake NICo API to the docker backend")
	nodeImage := os.Getenv("KIND_NODE_IMAGE")
	Expect(nodeImage).NotTo(BeEmpty(), "KIND_NODE_IMAGE is required")
	dockerBackendPatch, err := json.Marshal([]map[string]string{
		{"op": "add", "path": "/spec/template/spec/containers/0/args/-", "value": "--backend=docker"},
		{"op": "add", "path": "/spec/template/spec/containers/0/args/-", "value": "--docker-image=" + nodeImage},
	})
	Expect(err).NotTo(HaveOccurred())
	cmd = e.Kubectl("patch", "deployment", "fake-nico-api",
		"-n", "fake-nico-api", "--type=json",
		"-p", string(dockerBackendPatch))
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to switch the fake NICo API to the docker backend")

	By("giving the fake NICo API access to the host's Docker socket")
	cmd = e.Kubectl("patch", "deployment", "fake-nico-api",
		"-n", "fake-nico-api", "--type=strategic", "-p", dockerSocketPatch)
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to mount the Docker socket into the fake NICo API")

	By("waiting for the fake NICo API to be available")
	cmd = e.Kubectl("wait", "deployment/fake-nico-api",
		"-n", "fake-nico-api", "--for", "condition=Available", "--timeout", "2m")
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "fake NICo API did not become available")
	By("installing shared e2e resources")
	_, err = utils.Run(e.Kubectl("apply", "-f", sharedResourcesPath))
	Expect(err).NotTo(HaveOccurred())
}

func (e *Environment) Stop() {
	By("deleting the fake NICo API")
	_, _ = utils.Run(e.Kubectl("delete", "-f", "hack/tilt/fake-nico-api.yaml", "--ignore-not-found"))
	By("undeploying the controller-manager")
	_, _ = utils.Run(exec.Command("make", "undeploy", "DEPLOY_CONFIG="+managerKustomizationPath, "ignore-not-found=true"))
	By("uninstalling CRDs")
	_, _ = utils.Run(exec.Command("make", "uninstall", "ignore-not-found=true"))
	By("deleting the manager namespace")
	_, _ = utils.Run(e.Kubectl("delete", "namespace", namespace, "--ignore-not-found", "--timeout=1m"))
	e.teardownCertManager()
}

func (e *Environment) WriteDiagnostics() {
	for _, args := range [][]string{
		{"logs", "deployment/controller-manager", "-n", namespace},
		{"logs", "curl-metrics", "-n", namespace},
		{"get", "events", "-n", namespace, "--sort-by=.lastTimestamp"},
	} {
		output, err := utils.Run(e.Kubectl(args...))
		if err != nil {
			_, _ = fmt.Fprintf(GinkgoWriter, "Environment diagnostics failed: %s\n", err)
			continue
		}
		_, _ = fmt.Fprintln(GinkgoWriter, output)
	}
	By("fetching fake NICo backend errors")
	logs, err := utils.Run(e.Kubectl("logs", "deployment/fake-nico-api", "-n", "fake-nico-api"))
	if err != nil {
		_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get fake NICo API logs: %s\n", err)
		return
	}
	_, _ = fmt.Fprintf(GinkgoWriter, "Fake NICo backend errors:\n%s\n", backendFailureLogs(logs))
}

const (
	sharedResourcesPath         = "test/e2e/testdata/shared-resources.yaml"
	fakeDockerImage             = "fake-nico-api-server"
	controlPlaneProxyImage      = "haproxy:3.2.23-alpine@sha256:1ed7048482a1550aaea61d886dcbefcb70a60f5612b2a1ead2171cef860c94fc"
	controlPlaneProxyConfigPath = "test/e2e/testdata/haproxy.cfg"
	managerKustomizationPath    = "test/e2e/config/manager"
)

const dockerSocketPatch = `
spec:
  template:
    spec:
      securityContext:
        runAsUser: 0
        runAsNonRoot: false
      containers:
      - name: api
        securityContext:
          readOnlyRootFilesystem: false
          runAsNonRoot: false
        env:
        - name: DOCKER_HOST
          value: unix:///var/run/docker.sock
        volumeMounts:
        - name: docker-sock
          mountPath: /var/run/docker.sock
      volumes:
      - name: docker-sock
        hostPath:
          path: /var/run/docker.sock
          type: Socket
`

func kindContext() string {
	cluster := "kind"
	if v, ok := os.LookupEnv("KIND_CLUSTER"); ok {
		cluster = v
	}
	return "kind-" + cluster
}

func createControlPlaneProxy(proxyName, hostname string) (string, error) {
	_, _ = utils.Run(exec.Command("docker", "rm", "-f", proxyName))

	cmd := exec.Command("docker", "create", "--name", proxyName, "--network", "kind", controlPlaneProxyImage)
	if _, err := utils.Run(cmd); err != nil {
		return "", fmt.Errorf("create control-plane proxy: %w", err)
	}
	DeferCleanup(func() {
		_, err := utils.Run(exec.Command("docker", "rm", "-f", proxyName))
		Expect(err).NotTo(HaveOccurred())
	})

	config, err := os.ReadFile(controlPlaneProxyConfigPath)
	if err != nil {
		return "", fmt.Errorf("read proxy configuration: %w", err)
	}
	configPath := filepath.Join(GinkgoT().TempDir(), "haproxy.cfg")
	if err := os.WriteFile(configPath, []byte(strings.ReplaceAll(string(config), controlPlaneHostnamePlaceholder, hostname)), 0o644); err != nil {
		return "", fmt.Errorf("render proxy configuration: %w", err)
	}
	cmd = exec.Command("docker", "cp", configPath,
		proxyName+":/usr/local/etc/haproxy/haproxy.cfg")
	if _, err := utils.Run(cmd); err != nil {
		return "", fmt.Errorf("configure control-plane proxy: %w", err)
	}
	if _, err := utils.Run(exec.Command("docker", "start", proxyName)); err != nil {
		return "", fmt.Errorf("start control-plane proxy: %w", err)
	}
	if _, err := utils.Run(exec.Command("docker", "exec", proxyName,
		"haproxy", "-c", "-f", "/usr/local/etc/haproxy/haproxy.cfg")); err != nil {
		return "", fmt.Errorf("validate running control-plane proxy: %w", err)
	}

	cmd = exec.Command("docker", "inspect", "--format", "{{(index .NetworkSettings.Networks \"kind\").IPAddress}}", proxyName)
	output, err := utils.Run(cmd)
	if err != nil {
		return "", fmt.Errorf("inspect control-plane proxy: %w", err)
	}
	endpoint := strings.TrimSpace(output)
	if endpoint == "" {
		return "", fmt.Errorf("control-plane proxy has no IPv4 address")
	}
	return endpoint, nil
}

func backendFailureLogs(logs string) string {
	const timestampLayout = "2006/01/02 15:04:05"

	var filtered strings.Builder
	include := false
	for _, line := range strings.Split(logs, "\n") {
		if len(line) >= len(timestampLayout) {
			if _, err := time.Parse(timestampLayout, line[:len(timestampLayout)]); err == nil {
				include = strings.Contains(line, " fake: backend ") || strings.Contains(line, " fake/docker: ")
			}
		}
		if include {
			filtered.WriteString(line)
			filtered.WriteByte('\n')
		}
	}
	return strings.TrimSpace(filtered.String())
}

func writeWorkloadNodeDiagnostics(cluster string) {
	const kubeProxyStatus = `id=$(crictl ps -a --name '^kube-proxy$' --latest -q); if [ -n "$id" ]; then crictl inspect --output go-template --template 'exitCode={{.status.exitCode}} reason={{.status.reason}}' "$id"; else printf 'kube-proxy container not found'; fi`
	const cniConfigStatus = `if [ -f /etc/cni/net.d/10-kindnet.conflist ]; then printf 'cniConfig=present\n'; else printf 'cniConfig=missing\n'; fi`

	By("fetching workload node diagnostics")
	output, err := utils.Run(exec.Command("docker", "ps", "-a", "--filter", "label=capnico-fake/cluster="+cluster,
		"--format", "{{.Names}}\t{{.Status}}"))
	if err != nil {
		_, _ = fmt.Fprintf(GinkgoWriter, "Failed to list workload node containers: %s\n", err)
		return
	}

	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		_, _ = fmt.Fprintf(GinkgoWriter, "Workload node %s\n", line)
		for _, command := range [][]string{
			{"systemctl", "show", "capnico-bootstrap.service", "--no-pager",
				"--property=ActiveState,SubState,Result,ExecMainStatus"},
			{"systemctl", "show", "containerd.service", "--no-pager",
				"--property=ActiveState,SubState,Result,ExecMainStatus,NRestarts"},
			{"systemctl", "show", "kubelet.service", "--no-pager",
				"--property=ActiveState,SubState,Result,ExecMainStatus"},
			{"crictl", "ps", "-a", "--output", "table"},
			{"sh", "-c", kubeProxyStatus},
			{"sh", "-c", cniConfigStatus},
		} {
			diagnostic, diagnosticErr := utils.Run(exec.Command("docker", append([]string{"exec", parts[0]}, command...)...))
			if diagnosticErr != nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "%s failed: %s\n", strings.Join(command, " "), diagnosticErr)
				continue
			}
			_, _ = fmt.Fprintf(GinkgoWriter, "$ %s\n%s\n", strings.Join(command, " "), diagnostic)
		}
	}
}

// Disable kubectl kuberc by default for test isolation.
// This prevents local kubectl configurations from affecting test behavior.
// To enable kuberc, set: KUBECTL_KUBERC=true
func configureKubectlKubeRC() {
	if os.Getenv("KUBECTL_KUBERC") != "true" {
		By("disabling kubectl kuberc for test isolation")
		err := os.Setenv("KUBECTL_KUBERC", "false")
		ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Failed to disable kubectl kuberc")
		_, _ = fmt.Fprintf(GinkgoWriter,
			"kubectl kuberc disabled for consistent test behavior (override with KUBECTL_KUBERC=true)\n")
	} else {
		_, _ = fmt.Fprintf(GinkgoWriter, "kubectl kuberc enabled (KUBECTL_KUBERC=true)\n")
	}
}

// setupCertManager installs CertManager if needed for webhook tests.
// Skips installation if CERT_MANAGER_INSTALL_SKIP=true or if already present.
func (e *Environment) setupCertManager() {
	if os.Getenv("CERT_MANAGER_INSTALL_SKIP") == "true" {
		_, _ = fmt.Fprintf(GinkgoWriter, "Skipping CertManager installation (CERT_MANAGER_INSTALL_SKIP=true)\n")
		return
	}

	By("checking if CertManager is already installed")
	if utils.IsCertManagerCRDsInstalled() {
		_, _ = fmt.Fprintf(GinkgoWriter, "CertManager is already installed. Skipping installation.\n")
		return
	}

	// Mark for cleanup before installation to handle interruptions and partial installs.
	e.shouldCleanupCertManager = true

	By("installing CertManager")
	Expect(utils.InstallCertManager()).To(Succeed(), "Failed to install CertManager")
}

// teardownCertManager uninstalls CertManager if it was installed by setupCertManager.
// This ensures we only remove what we installed.
func (e *Environment) teardownCertManager() {
	if !e.shouldCleanupCertManager {
		_, _ = fmt.Fprintf(GinkgoWriter, "Skipping CertManager cleanup (not installed by this suite)\n")
		return
	}

	By("uninstalling CertManager")
	utils.UninstallCertManager()
}
