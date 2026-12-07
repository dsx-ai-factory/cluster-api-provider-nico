// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e
// +build e2e

package e2e

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/dsx-ai-factory/cluster-api-provider-nico/test/utils"
)

// namespace where the project is deployed in
const namespace = "capnico-system"

// serviceAccountName created for the project
const serviceAccountName = "controller-manager"

// metricsServiceName is the name of the metrics service of the project
const metricsServiceName = "controller-manager-metrics-service"

// managerName names both the controller-manager Deployment and its PodDisruptionBudget.
const managerName = "controller-manager"

// managerPodSelector selects every controller-manager replica.
const managerPodSelector = "control-plane=controller-manager"

var _ = Describe("Manager", Ordered, func() {
	var controllerPodNames []string

	// Before running the tests, set up the environment by creating the namespace,
	// enforce the restricted security policy to the namespace, installing CRDs,
	// and deploying the controller.
	BeforeAll(func() {
		By("creating manager namespace")
		cmd := exec.Command("kubectl", "create", "ns", namespace)
		_, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to create namespace")

		By("labeling the namespace to enforce the restricted security policy")
		cmd = exec.Command("kubectl", "label", "--overwrite", "ns", namespace,
			"pod-security.kubernetes.io/enforce=restricted")
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to label namespace with restricted policy")

		By("installing CRDs")
		cmd = exec.Command("make", "install")
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to install CRDs")

		By("deploying the controller-manager")
		cmd = exec.Command("make", "deploy", "DEPLOY_CONFIG="+managerKustomizationPath)
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred(), "Failed to deploy the controller-manager")
	})

	// After all tests have been executed, clean up by undeploying the controller, uninstalling CRDs,
	// and deleting the namespace.
	AfterAll(func() {
		By("cleaning up the curl pod for metrics")
		cmd := exec.Command("kubectl", "delete", "pod", "curl-metrics", "-n", namespace)
		_, _ = utils.Run(cmd)

		By("undeploying the controller-manager")
		cmd = exec.Command("make", "undeploy", "DEPLOY_CONFIG="+managerKustomizationPath,
			"ignore-not-found=true")
		_, _ = utils.Run(cmd)

		By("uninstalling CRDs")
		cmd = exec.Command("make", "uninstall")
		_, _ = utils.Run(cmd)

		By("removing manager namespace")
		cmd = exec.Command("kubectl", "delete", "ns", namespace)
		_, _ = utils.Run(cmd)
	})

	// After each test, check for failures and collect logs, events,
	// and pod descriptions for debugging.
	AfterEach(func() {
		specReport := CurrentSpecReport()
		if specReport.Failed() {
			By("Fetching controller manager pod logs")
			cmd := exec.Command("kubectl", "logs", "-l", managerPodSelector, "-n", namespace,
				"--prefix", "--tail=-1")
			controllerLogs, err := utils.Run(cmd)
			if err == nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "Controller logs:\n %s", controllerLogs)
			} else {
				_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get Controller logs: %s", err)
			}

			By("Fetching Kubernetes events")
			cmd = exec.Command("kubectl", "get", "events", "-n", namespace, "--sort-by=.lastTimestamp")
			eventsOutput, err := utils.Run(cmd)
			if err == nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "Kubernetes events:\n%s", eventsOutput)
			} else {
				_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get Kubernetes events: %s", err)
			}

			By("Fetching curl-metrics logs")
			cmd = exec.Command("kubectl", "logs", "curl-metrics", "-n", namespace)
			metricsOutput, err := utils.Run(cmd)
			if err == nil {
				_, _ = fmt.Fprintf(GinkgoWriter, "Metrics logs:\n %s", metricsOutput)
			} else {
				_, _ = fmt.Fprintf(GinkgoWriter, "Failed to get curl-metrics logs: %s", err)
			}

			By("Fetching controller manager pod descriptions")
			cmd = exec.Command("kubectl", "describe", "pods", "-l", managerPodSelector, "-n", namespace)
			podDescription, err := utils.Run(cmd)
			if err == nil {
				fmt.Println("Pod description:\n", podDescription)
			} else {
				fmt.Println("Failed to describe controller pod")
			}
		}
	})

	SetDefaultEventuallyTimeout(2 * time.Minute)
	SetDefaultEventuallyPollingInterval(time.Second)

	Context("Manager", func() {
		It("should run successfully", func() {
			By("reading the desired controller-manager replica count")
			cmd := exec.Command("kubectl", "get", "deployment", managerName, "-n", namespace,
				"-o", "jsonpath={.spec.replicas}")
			output, err := utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Failed to read the controller-manager replica count")
			replicas, err := strconv.Atoi(output)
			Expect(err).NotTo(HaveOccurred())
			Expect(replicas).To(BeNumerically(">", 1),
				"the fail-closed NicoMachineTemplate webhook needs more than one serving replica")

			By("validating that every controller-manager pod is running as expected")
			verifyControllerUp := func(g Gomega) {
				By("getting the names of the controller-manager pods")
				cmd := exec.Command("kubectl", "get",
					"pods", "-l", managerPodSelector,
					"-o", "go-template={{ range .items }}"+
						"{{ if not .metadata.deletionTimestamp }}"+
						"{{ .metadata.name }}"+
						"{{ \"\\n\" }}{{ end }}{{ end }}",
					"-n", namespace,
				)

				podOutput, err := utils.Run(cmd)
				g.Expect(err).NotTo(HaveOccurred(), "Failed to retrieve controller-manager pod information")
				podNames := utils.GetNonEmptyLines(podOutput)
				g.Expect(podNames).To(HaveLen(replicas), "expected %d controller pods running", replicas)

				By("validating the pods' status")
				for _, podName := range podNames {
					g.Expect(podName).To(ContainSubstring("controller-manager"))
					cmd = exec.Command("kubectl", "get",
						"pods", podName, "-o", "jsonpath={.status.phase}",
						"-n", namespace,
					)
					output, err := utils.Run(cmd)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(output).To(Equal("Running"), "Incorrect status for controller-manager pod %s", podName)
				}
				controllerPodNames = podNames
			}
			Eventually(verifyControllerUp).Should(Succeed())
		})

		It("should ensure the metrics endpoint is serving metrics", func() {
			By("validating that the metrics service is available")
			cmd := exec.Command("kubectl", "get", "service", metricsServiceName, "-n", namespace)
			_, err := utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Metrics service should exist")

			By("ensuring every controller pod is ready")
			verifyControllerPodsReady := func(g Gomega) {
				for _, podName := range controllerPodNames {
					cmd := exec.Command("kubectl", "get", "pod", podName, "-n", namespace,
						"-o", "jsonpath={.status.conditions[?(@.type=='Ready')].status}")
					output, err := utils.Run(cmd)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(output).To(Equal("True"), "Controller pod %s not ready", podName)
				}
			}
			Eventually(verifyControllerPodsReady, 3*time.Minute, time.Second).Should(Succeed())

			By("verifying that every controller manager replica is serving the metrics server")
			verifyMetricsServerStarted := func(g Gomega) {
				for _, podName := range controllerPodNames {
					cmd := exec.Command("kubectl", "logs", podName, "-n", namespace)
					output, err := utils.Run(cmd)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(output).To(ContainSubstring("Serving metrics server"),
						"Metrics server not yet started in %s", podName)
				}
			}
			Eventually(verifyMetricsServerStarted, 3*time.Minute, time.Second).Should(Succeed())

			// +kubebuilder:scaffold:e2e-metrics-webhooks-readiness

			By("creating the curl-metrics pod to access the metrics endpoint")
			cmd = exec.Command("kubectl", "run", "curl-metrics", "--restart=Never",
				"--namespace", namespace,
				"--image=curlimages/curl:latest",
				"--overrides",
				fmt.Sprintf(`{
					"spec": {
						"containers": [{
							"name": "curl",
							"image": "curlimages/curl:latest",
							"command": ["/bin/sh", "-c"],
							"args": [
								"for i in $(seq 1 30); do curl -v http://%s.%s.svc.cluster.local:8080/metrics && exit 0 || sleep 2; done; exit 1"
							],
							"securityContext": {
								"readOnlyRootFilesystem": true,
								"allowPrivilegeEscalation": false,
								"capabilities": {
									"drop": ["ALL"]
								},
								"runAsNonRoot": true,
								"runAsUser": 1000,
								"seccompProfile": {
									"type": "RuntimeDefault"
								}
							}
						}],
						"serviceAccountName": "%s"
					}
				}`, metricsServiceName, namespace, serviceAccountName))
			_, err = utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred(), "Failed to create curl-metrics pod")

			By("waiting for the curl-metrics pod to complete.")
			verifyCurlUp := func(g Gomega) {
				cmd := exec.Command("kubectl", "get", "pods", "curl-metrics",
					"-o", "jsonpath={.status.phase}",
					"-n", namespace)
				output, err := utils.Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(output).To(Equal("Succeeded"), "curl pod in wrong status")
			}
			Eventually(verifyCurlUp, 5*time.Minute).Should(Succeed())

			By("getting the metrics by checking curl-metrics logs")
			verifyMetricsAvailable := func(g Gomega) {
				metricsOutput, err := getMetricsOutput()
				g.Expect(err).NotTo(HaveOccurred(), "Failed to retrieve logs from curl pod")
				g.Expect(metricsOutput).NotTo(BeEmpty())
				g.Expect(metricsOutput).To(ContainSubstring("< HTTP/1.1 200 OK"))
			}
			Eventually(verifyMetricsAvailable, 2*time.Minute).Should(Succeed())
		})

		// The webhook fails closed, so the replicas share the single e2e node and
		// the budget must stop a drain of that node at the last serving replica,
		// which must keep validating.
		It("should keep validating NicoMachineTemplates while a node drain evicts a replica", func() {
			By("waiting for the PodDisruptionBudget to allow exactly one eviction")
			verifyBudget := func(g Gomega) {
				cmd := exec.Command("kubectl", "get", "pdb", managerName, "-n", namespace,
					"-o", "jsonpath={.status.disruptionsAllowed}")
				output, err := utils.Run(cmd)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(output).To(Equal("1"), "PodDisruptionBudget does not allow exactly one eviction")
			}
			Eventually(verifyBudget).Should(Succeed())

			By("confirming the webhook rejects an invalid NicoMachineTemplate before the drain")
			verifyWebhookRejects := func(g Gomega) {
				output, err := dryRunNicoMachineTemplate("nico://e2e")
				g.Expect(err).To(HaveOccurred(), "an invalid NicoMachineTemplate was admitted")
				g.Expect(output).To(ContainSubstring("providerID must be empty"))
			}
			Eventually(verifyWebhookRejects).Should(Succeed())

			By("finding the node that runs the controller-manager pods")
			cmd := exec.Command("kubectl", "get", "pods", "-l", managerPodSelector, "-n", namespace,
				"-o", `jsonpath={range .items[*]}{.spec.nodeName}{"\n"}{end}`)
			output, err := utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred())
			nodes := utils.GetNonEmptyLines(output)
			Expect(nodes).NotTo(BeEmpty())
			for _, node := range nodes {
				Expect(node).To(Equal(nodes[0]),
					"the replicas must share the single e2e node, so the budget alone keeps one serving")
			}
			node := nodes[0]

			// The cleanup of an Ordered container's last spec runs after its
			// AfterAll has deleted the namespace, so it only uncordons the node,
			// which later specs need even when this one fails.
			DeferCleanup(func() {
				By("uncordoning the node")
				_, err := utils.Run(exec.Command("kubectl", "uncordon", node))
				Expect(err).NotTo(HaveOccurred())
			})

			By("draining the controller-manager pods from the node")
			cmd = exec.Command("kubectl", "drain", node, "--pod-selector", managerPodSelector, "--timeout=30s")
			output, err = utils.Run(cmd)
			Expect(err).To(HaveOccurred(), "the drain evicted every controller-manager replica")
			Expect(output).To(ContainSubstring("disruption budget"))

			By("confirming exactly one replica is still ready")
			cmd = exec.Command("kubectl", "get", "pods", "-l", managerPodSelector, "-n", namespace,
				"-o", `jsonpath={range .items[*]}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}`)
			output, err = utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.Count(output, "True")).To(Equal(1), "ready conditions: %q", output)

			By("confirming the remaining replica still rejects an invalid NicoMachineTemplate")
			output, err = dryRunNicoMachineTemplate("nico://e2e")
			Expect(err).To(HaveOccurred(), "an invalid NicoMachineTemplate was admitted")
			Expect(output).To(ContainSubstring("providerID must be empty"))

			By("confirming the remaining replica still admits a valid NicoMachineTemplate")
			output, err = dryRunNicoMachineTemplate("")
			Expect(err).NotTo(HaveOccurred(), "a valid NicoMachineTemplate was rejected: %s", output)

			By("uncordoning the node and waiting for the budget to allow one eviction again")
			_, err = utils.Run(exec.Command("kubectl", "uncordon", node))
			Expect(err).NotTo(HaveOccurred())
			Eventually(verifyBudget).Should(Succeed())
		})

		// +kubebuilder:scaffold:e2e-webhooks-checks

		// TODO: Customize the e2e test suite with scenarios specific to your project.
		// Consider applying sample/CR(s) and check their status and/or verifying
		// the reconciliation by using the metrics, i.e.:
		// metricsOutput, err := getMetricsOutput()
		// Expect(err).NotTo(HaveOccurred(), "Failed to retrieve logs from curl pod")
		// Expect(metricsOutput).To(ContainSubstring(
		//    fmt.Sprintf(`controller_runtime_reconcile_total{controller="%s",result="success"} 1`,
		//    strings.ToLower(<Kind>),
		// ))
	})
})

// dryRunNicoMachineTemplate creates a NicoMachineTemplate with a server-side
// dry run, which still calls the validating webhook, and returns kubectl's
// output. An empty providerID leaves the field unset, so the template is valid.
func dryRunNicoMachineTemplate(providerID string) (string, error) {
	providerIDField := ""
	if providerID != "" {
		providerIDField = fmt.Sprintf("      providerID: %q\n", providerID)
	}
	manifest := fmt.Sprintf(`apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: NicoMachineTemplate
metadata:
  name: e2e-webhook-availability
  namespace: %s
spec:
  template:
    spec:
%s      vpcID: vpc-e2e
      instanceTypeID: instance-type-e2e
      interfaces:
      - subnetID: subnet-e2e
`, namespace, providerIDField)
	cmd := exec.Command("kubectl", "create", "--dry-run=server", "-f", "-")
	cmd.Stdin = strings.NewReader(manifest)
	return utils.Run(cmd)
}

// getMetricsOutput retrieves and returns the logs from the curl pod used to access the metrics endpoint.
func getMetricsOutput() (string, error) {
	By("getting the curl-metrics logs")
	cmd := exec.Command("kubectl", "logs", "curl-metrics", "-n", namespace)
	return utils.Run(cmd)
}
