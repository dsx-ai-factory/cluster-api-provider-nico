# CAPI Provider NICo Helm Chart

This is the native Helm distribution of the Cluster API infrastructure
provider for NICo. It installs the controller, ServiceAccount, RBAC, metrics
Service, and five CAPNICo CRDs without embedding a pre-rendered Kustomize
manifest.

## Install from a checkout

Install cert-manager in the management cluster before installing this chart.
The chart creates the certificate resources for its validating webhook but
does not install cert-manager. `clusterctl init` installs cert-manager when
required.

Keep `webhook.enabled` and `certManager.enabled` set to `true`. The chart rejects
disabled settings because template validation and webhook certificates are required.
External webhook certificates are not supported.

```bash
helm upgrade --install capi-provider-nico ./chart \
  --namespace capnico-system \
  --create-namespace \
  --set manager.image.repository=ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller \
  --set manager.image.tag=v0.0.45 \
  --wait
```

The controller expects its NICo credentials Secret to exist independently of
the chart. See the repository [README](../README.md) for the Secret layout and
provider-level credential flags.

## Published variants

Releases publish the same chart with registry-specific image defaults:

| Variant | Chart location | Controller image |
|---|---|---|
| GHCR | `oci://ghcr.io/dsx-ai-factory/cluster-api-provider-nico/charts/capi-provider-nico` | Promoted GHCR image |
| DSX NGC | `<DSX_NGC_ORG>/<DSX_NGC_TEAM>/capi-provider-nico` | DSX NVCR image |
| NKE | `oci://nvcr.io/j7sbcjl3qgta/capi-provider-nico` | NKE NVCR image |

For example:

```bash
helm upgrade --install capi-provider-nico \
  oci://ghcr.io/dsx-ai-factory/cluster-api-provider-nico/charts/capi-provider-nico \
  --version <VERSION> \
  --namespace capnico-system \
  --create-namespace \
  --wait
```

The NKE package defaults `imagePullSecrets` to
`svc-nke-ngc-imagepull`. Other variants leave pull secrets empty.

If the GHCR packages are not anonymously readable, authenticate both clients
involved: use `helm registry login` for the workstation pulling the chart and
create a Kubernetes registry Secret for kubelet to pull the controller image.

## Configuration

| Value | Default | Purpose |
|---|---|---|
| `manager.replicas` | `2` | Controller Deployment replicas; keep at least `2` for webhook availability |
| `manager.podDisruptionBudget.enabled` | `true` | Install a PodDisruptionBudget when `manager.replicas` is greater than `1` |
| `manager.image.repository` | `controller` | Controller image repository |
| `manager.image.tag` | chart `appVersion` | Controller image tag |
| `manager.image.pullPolicy` | `IfNotPresent` | Image pull policy |
| `manager.args` | `--leader-elect` | Controller arguments |
| `manager.env` | `POD_NAMESPACE` | Controller environment |
| `manager.envOverrides` | `{}` | Named environment overrides |
| `manager.resources` | requests and limits | Controller resources |
| `manager.imagePullSecrets` | `[]` | Manager pull secrets |
| `imagePullSecrets` | `[]` | Backward-compatible pull-secret alias |
| `manager.affinity` | `{}` | Pod affinity |
| `manager.nodeSelector` | `{}` | Pod node selector |
| `manager.tolerations` | `[]` | Pod tolerations |
| `manager.topologySpreadConstraints` | soft spread across nodes | Topology spreading; set to `[]` to disable |
| `manager.priorityClassName` | unset | Pod priority class |
| `manager.strategy` | unset | Deployment update strategy |
| `serviceAccount.enabled` | `true` | Create the controller ServiceAccount |
| `serviceAccount.name` | unset | Existing ServiceAccount when creation is disabled |
| `rbac.helpers.enabled` | `true` | Install CRD admin/editor/viewer helper roles |
| `crd.enabled` | `true` | Install provider CRDs |
| `crd.keep` | `true` | Retain CRDs during Helm uninstall |
| `metrics.enabled` | `true` | Install the HTTP metrics Service |
| `metrics.port` | `8080` | Metrics Service port |
| `webhook.enabled` | `true` | Required template validation webhook. |
| `webhook.port` | `9443` | Webhook server port. |
| `certManager.enabled` | `true` | Required webhook certificate resources. |
| `prometheus.enabled` | `false` | Install a ServiceMonitor |
| `networkPolicy.enabled` | `false` | Restrict metrics ingress |

`manager.imagePullSecrets` takes precedence when both pull-secret values are
set. The top-level value remains supported for upgrades from the former
manifest-wrapper chart.

CAPNICo watches infrastructure resources cluster-wide, so leave
`rbac.namespaced` set to `false`. CAPNICo currently serves metrics over HTTP;
leave the generator-provided `metrics.secure` setting at `false`.

## Webhook Availability

The `NicoMachineTemplate` validating webhook uses `failurePolicy: Fail`. While
no controller pod is ready, the API server rejects every `NicoMachineTemplate`
create and update with a
`failed calling webhook "validation.nicomachinetemplate.infrastructure.cluster.x-k8s.io"`
error.

Every replica serves the webhook, and only the elected leader reconciles. The
chart therefore runs two replicas, prefers to place them on different nodes,
and installs a PodDisruptionBudget with `maxUnavailable: 1`. With these
defaults, a node drain or a controller rollout keeps at least one replica
serving the webhook.

The defaults have the following limits:

* The spread constraint is soft. A single-node cluster still schedules both
  replicas, and losing that node still stops the webhook.
* The budget allows one voluntary eviction at a time. It always allows
  evicting a pod that is not ready, so an unready controller never blocks a
  node drain.
* Setting `manager.replicas` to `1` removes the budget and restores the single
  point of failure.

The `clusterctl` provider manifest, `infrastructure-components.yaml`, ships the
same two replicas, spread constraint, and budget.

## Upgrading to the High-Availability Defaults

The second replica doubles the total controller resource requests to `200m`
CPU and `256Mi` memory, and the total limits to `1000m` CPU and `1Gi` memory.

If you already ship a PodDisruptionBudget that selects
`control-plane: controller-manager`, set `manager.podDisruptionBudget.enabled`
to `false`. The eviction API refuses to evict a pod that more than one budget
selects, so two budgets block every drain of a node that runs the controller.

`helm upgrade --reuse-values` keeps the replica count from your previous
release. Pass `--set manager.replicas=2`, or use `--reset-then-reuse-values`,
to adopt the new default.

## Upgrade compatibility

Upgrade an existing wrapper-chart release with the same Helm release name and
namespace. The native chart deliberately preserves the historical Deployment,
ServiceAccount, Service, RBAC, Namespace, and selector identities.

```bash
helm upgrade capi-provider-nico <native-chart> \
  --namespace capnico-system \
  --wait
```

CRDs and the provider Namespace carry `helm.sh/resource-policy: keep`. Helm
uninstall removes the controller and RBAC resources but leaves CRDs and their
custom resources intact. Remove retained CRDs explicitly only when their data
is no longer needed.

The chart retains fixed cluster-scoped RBAC names for upgrade compatibility;
install only one CAPNICo release in a management cluster.
