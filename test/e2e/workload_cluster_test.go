// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/test/utils"
)

// WorkloadCluster owns the resources created by one scenario.
type WorkloadCluster struct {
	environment *Environment
	Name        string
	Namespace   string
}

const (
	templateRevisionLabel           = "capnico-fake/revision"
	bootstrapManifestPath           = "test/e2e/testdata/cluster-bootstrap.yaml"
	clusterNamePlaceholder          = "${CLUSTER_NAME}"
	kubernetesVersionPlaceholder    = "${KUBERNETES_VERSION}"
	controlPlaneEndpointPlaceholder = "${CONTROL_PLANE_ENDPOINT}"
	controlPlaneHostnamePlaceholder = "${CONTROL_PLANE_HOSTNAME}"
)

func (e *Environment) CreateWorkloadCluster(name string) *WorkloadCluster {
	c := &WorkloadCluster{environment: e, Name: name, Namespace: name}
	By("creating the workload control-plane proxy")
	endpoint, err := createControlPlaneProxy("capnico-fake-"+name+"-proxy", c.ControlPlaneName())
	Expect(err).NotTo(HaveOccurred())
	// Ginkgo runs this cleanup before the proxy cleanup registered during creation.
	DeferCleanup(func() {
		if CurrentSpecReport().Failed() {
			c.WriteDiagnostics()
		}
		c.Delete()
	})
	manifest, err := renderWorkloadManifest(name, endpoint)
	Expect(err).NotTo(HaveOccurred())
	By("creating workload cluster " + name)
	cmd := e.Kubectl("apply", "-f", "-")
	cmd.Stdin = bytes.NewReader(manifest)
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred())
	By("creating the kindnet ConfigMap")
	_, err = utils.Run(e.Kubectl("create", "configmap", "cni-kindnet", "-n", c.Namespace,
		"--from-file=kindnet.yaml=test/e2e/testdata/kindnet.yaml"))
	Expect(err).NotTo(HaveOccurred())
	return c
}

func (c *WorkloadCluster) Delete() {
	// Keep the namespace and provider available until instance deletion finishes.
	By("deleting workload cluster " + c.Name)
	_, err := utils.Run(c.environment.Kubectl("delete", "cluster", c.Name, "-n", c.Namespace,
		"--ignore-not-found", "--wait=true", "--timeout=3m"))
	Expect(err).NotTo(HaveOccurred())
	By("deleting the remaining workload resources")
	_, err = utils.Run(c.environment.Kubectl("delete", "namespace", c.Namespace,
		"--ignore-not-found", "--wait=true", "--timeout=1m"))
	Expect(err).NotTo(HaveOccurred())
}

func (c *WorkloadCluster) ControlPlaneName() string { return c.Name + "-control-plane" }
func (c *WorkloadCluster) WorkersName() string      { return c.Name + "-workers" }
func (c *WorkloadCluster) machineSelector() string  { return "cluster.x-k8s.io/cluster-name=" + c.Name }
func (c *WorkloadCluster) controlPlaneSelector() string {
	return c.machineSelector() + ",cluster.x-k8s.io/control-plane"
}
func (c *WorkloadCluster) workerSelector() string {
	return c.machineSelector() + ",!cluster.x-k8s.io/control-plane"
}

func (c *WorkloadCluster) waitForCondition(resource, name, condition string, timeout time.Duration) {
	By("waiting for " + resource + "/" + name + " to report " + condition)
	Eventually(func(g Gomega) {
		output, err := utils.Run(c.environment.Kubectl("get", resource, name, "-n", c.Namespace,
			"-o", "jsonpath={.status.conditions[?(@.type=='"+condition+"')].status}"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(output).To(Equal("True"))
	}, timeout, 5*time.Second).Should(Succeed())
}

func (c *WorkloadCluster) WaitForHealthy() (machineSnapshot, machineSnapshot) {
	c.waitForCondition("kubeadmcontrolplane", c.ControlPlaneName(), "Initialized", 10*time.Minute)
	c.waitForCondition("machinedeployment", c.WorkersName(), "Available", 8*time.Minute)
	c.waitForCondition("cluster", c.Name, "Available", 8*time.Minute)
	return c.SnapshotMachines()
}

func (c *WorkloadCluster) SnapshotMachines() (machineSnapshot, machineSnapshot) {
	var controlPlane, worker machineSnapshot
	By("recording the ready Machines, Nodes, and NICo instances")
	Eventually(func(g Gomega) {
		var machines clusterv1.MachineList
		c.Get(g, &machines, "machines", "-l", c.machineSelector())
		g.Expect(machines.Items).To(HaveLen(2))
		controlPlane, worker = machineSnapshot{}, machineSnapshot{}
		for _, machine := range machines.Items {
			expectMachineReady(g, machine)
			var infra infrav1.NicoMachine
			c.Get(g, &infra, "nicomachine", machine.Spec.InfrastructureRef.Name)
			g.Expect(infra.Status.InstanceID).NotTo(BeEmpty())
			snapshot := machineSnapshot{machine: machine, infra: infra}
			if _, ok := machine.Labels[clusterv1.MachineControlPlaneLabel]; ok {
				controlPlane = snapshot
			} else {
				worker = snapshot
			}
		}
		g.Expect(controlPlane.machine.Name).NotTo(BeEmpty())
		g.Expect(worker.machine.Name).NotTo(BeEmpty())
	}, 5*time.Minute, 5*time.Second).Should(Succeed())
	return controlPlane, worker
}

func (c *WorkloadCluster) RotateControlPlaneTemplate(template string) {
	c.patchReference("kubeadmcontrolplane", c.ControlPlaneName(),
		fmt.Sprintf(`{"spec":{"machineTemplate":{"spec":{"infrastructureRef":{"name":%q}}}}}`, template))
}

func (c *WorkloadCluster) RotateWorkerTemplate(template string) {
	c.patchReference("machinedeployment", c.WorkersName(),
		fmt.Sprintf(`{"spec":{"template":{"spec":{"infrastructureRef":{"name":%q}}}}}`, template))
}

func (c *WorkloadCluster) WaitForControlPlaneReplacement(old machineSnapshot, revision string) {
	Eventually(func(g Gomega) {
		c.expectReplacement(g, old, c.controlPlaneSelector(), revision)
		c.expectRollout(g, "kubeadmcontrolplane", c.ControlPlaneName())
	}, 12*time.Minute, 5*time.Second).Should(Succeed())
}

func (c *WorkloadCluster) WaitForWorkerReplacement(old machineSnapshot, revision string) {
	Eventually(func(g Gomega) {
		c.expectReplacement(g, old, c.workerSelector(), revision)
		c.expectRollout(g, "machinedeployment", c.WorkersName())
	}, 10*time.Minute, 5*time.Second).Should(Succeed())
}

func (c *WorkloadCluster) ExpectAllMachinesReplaced(controlPlane, worker machineSnapshot, revision string) {
	Eventually(func(g Gomega) {
		c.expectReplacement(g, controlPlane, c.controlPlaneSelector(), revision)
		c.expectReplacement(g, worker, c.workerSelector(), revision)
		var infra infrav1.NicoMachineList
		c.Get(g, &infra, "nicomachines", "-l", c.machineSelector())
		g.Expect(infra.Items).To(HaveLen(2))
		var cluster clusterv1.Cluster
		c.Get(g, &cluster, "cluster", c.Name)
		g.Expect(meta.IsStatusConditionTrue(cluster.Status.Conditions, "Available")).To(BeTrue())
	}, 2*time.Minute, 5*time.Second).Should(Succeed())
}

type machineSnapshot struct {
	machine clusterv1.Machine
	infra   infrav1.NicoMachine
}

type upgradeRollout struct {
	metav1.ObjectMeta `json:"metadata"`
	Status            struct {
		ObservedGeneration int64              `json:"observedGeneration"`
		Replicas           *int32             `json:"replicas"`
		ReadyReplicas      *int32             `json:"readyReplicas"`
		UpToDateReplicas   *int32             `json:"upToDateReplicas"`
		Conditions         []metav1.Condition `json:"conditions"`
	} `json:"status"`
}

func (c *WorkloadCluster) expectRollout(g Gomega, resource, name string) {
	var rollout upgradeRollout
	c.Get(g, &rollout, resource, name)
	g.Expect(rollout.Status.ObservedGeneration).To(Equal(rollout.Generation))
	g.Expect(rollout.Status.Replicas).To(HaveValue(Equal(int32(1))))
	g.Expect(rollout.Status.ReadyReplicas).To(HaveValue(Equal(int32(1))))
	g.Expect(rollout.Status.UpToDateReplicas).To(HaveValue(Equal(int32(1))))
	g.Expect(meta.IsStatusConditionTrue(rollout.Status.Conditions, "Available")).To(BeTrue())
}

func (c *WorkloadCluster) Get(g Gomega, target any, args ...string) {
	cmdArgs := []string{"get"}
	cmdArgs = append(cmdArgs, args...)
	cmdArgs = append(cmdArgs, "-n", c.Namespace, "-o", "json")
	output, err := utils.Run(c.environment.Kubectl(cmdArgs...))
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(json.Unmarshal([]byte(output), target)).To(Succeed())
}

func expectMachineReady(g Gomega, machine clusterv1.Machine) {
	g.Expect(machine.DeletionTimestamp).To(BeNil())
	g.Expect(machine.Status.NodeRef.Name).NotTo(BeEmpty())
	g.Expect(meta.IsStatusConditionTrue(machine.Status.Conditions, clusterv1.MachineNodeReadyCondition)).To(BeTrue(),
		"Machine %s must have a ready Node", machine.Name)
	g.Expect(meta.IsStatusConditionTrue(machine.Status.Conditions, clusterv1.MachineReadyCondition)).To(BeTrue(),
		"Machine %s must be ready", machine.Name)
}

func (c *WorkloadCluster) CreateTemplateRevision(originalName, revision string) string {
	var template infrav1.NicoMachineTemplate
	c.Get(Default, &template, "nicomachinetemplate", originalName)
	template.ObjectMeta = metav1.ObjectMeta{Name: originalName + "-v" + revision, Namespace: c.Namespace}
	if template.Spec.Template.Spec.Labels == nil {
		template.Spec.Template.Spec.Labels = map[string]string{}
	}
	template.Spec.Template.Spec.Labels[templateRevisionLabel] = revision
	data, err := json.Marshal(template)
	Expect(err).NotTo(HaveOccurred())
	cmd := c.environment.Kubectl("create", "-f", "-")
	cmd.Stdin = bytes.NewReader(data)
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred())
	return template.Name
}

func (c *WorkloadCluster) patchReference(resource, name, patch string) {
	_, err := utils.Run(c.environment.Kubectl("patch", resource, name,
		"-n", c.Namespace, "--type=merge", "-p", patch))
	Expect(err).NotTo(HaveOccurred())
}

func (c *WorkloadCluster) expectReplacement(g Gomega, old machineSnapshot, selector, revision string) {
	var machines clusterv1.MachineList
	c.Get(g, &machines, "machines", "-l", selector)
	g.Expect(machines.Items).To(HaveLen(1), "rollout must finish with one Machine and no terminating originals")
	machine := machines.Items[0]
	expectMachineReady(g, machine)
	g.Expect(machine.UID).NotTo(Equal(old.machine.UID))
	g.Expect(machine.Status.NodeRef.Name).NotTo(Equal(old.machine.Status.NodeRef.Name))
	g.Expect(machine.Spec.Version).To(Equal(old.machine.Spec.Version))

	var infra infrav1.NicoMachine
	c.Get(g, &infra, "nicomachine", machine.Spec.InfrastructureRef.Name)
	g.Expect(infra.UID).NotTo(Equal(old.infra.UID))
	g.Expect(infra.Status.InstanceID).NotTo(BeEmpty())
	g.Expect(infra.Status.InstanceID).NotTo(Equal(old.infra.Status.InstanceID))
	g.Expect(infra.Spec.Labels).To(HaveKeyWithValue(templateRevisionLabel, revision))

	var remaining infrav1.NicoMachineList
	c.Get(g, &remaining, "nicomachines", "-l", c.machineSelector())
	for _, item := range remaining.Items {
		g.Expect(item.UID).NotTo(Equal(old.infra.UID), "original NicoMachine must be deleted")
	}
	output, err := utils.Run(exec.Command("docker", "ps", "-a", "--format", "{{.Names}}",
		"--filter", "name=^/capnico-fake-"+old.infra.Status.InstanceID+"$"))
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(strings.TrimSpace(output)).To(BeEmpty(), "original instance container must be deleted")
}

func renderWorkloadManifest(name, endpoint string) ([]byte, error) {
	version := os.Getenv("KUBERNETES_VERSION")
	if version == "" {
		return nil, fmt.Errorf("KUBERNETES_VERSION is required")
	}

	manifest, err := os.ReadFile(bootstrapManifestPath)
	if err != nil {
		return nil, fmt.Errorf("read bootstrap manifest: %w", err)
	}
	for _, placeholder := range []string{clusterNamePlaceholder, kubernetesVersionPlaceholder, controlPlaneEndpointPlaceholder, controlPlaneHostnamePlaceholder} {
		if !bytes.Contains(manifest, []byte(placeholder)) {
			return nil, fmt.Errorf("bootstrap manifest does not contain %s", placeholder)
		}
	}

	manifest = bytes.ReplaceAll(manifest, []byte(clusterNamePlaceholder), []byte(name))
	manifest = bytes.ReplaceAll(manifest, []byte(controlPlaneHostnamePlaceholder), []byte(name+"-control-plane"))
	manifest = bytes.ReplaceAll(manifest, []byte(kubernetesVersionPlaceholder), []byte(version))
	return bytes.ReplaceAll(manifest, []byte(controlPlaneEndpointPlaceholder), []byte(endpoint)), nil
}

func (c *WorkloadCluster) WriteDiagnostics() {
	writeWorkloadNodeDiagnostics(c.Name)
	By("fetching management resource diagnostics")
	cmd := c.environment.Kubectl("get",
		"clusters,machines,machinedeployments,kubeadmcontrolplanes", "-n", c.Namespace,
		"-o", "custom-columns=KIND:.kind,NAME:.metadata.name,CONDITIONS:.status.conditions[*].type,"+
			"STATUSES:.status.conditions[*].status,REASONS:.status.conditions[*].reason")
	output, err := utils.Run(cmd)
	if err != nil {
		_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get management resource diagnostics: %s\n", err)
		return
	}
	_, _ = fmt.Fprintf(GinkgoWriter, "Management resources:\n%s\n", output)

	cmd = c.environment.Kubectl("get", "machines", "-n", c.Namespace,
		"-o", `jsonpath={range .items[*]}{.metadata.name}{"\t"}{range .status.conditions[?(@.type=="NodeReady")]}{.reason}{": "}{.message}{"\n"}{end}{end}`)
	output, err = utils.Run(cmd)
	if err != nil {
		_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get Machine NodeReady messages: %s\n", err)
		return
	}
	_, _ = fmt.Fprintf(GinkgoWriter, "Machine NodeReady messages:\n%s\n", output)
}
