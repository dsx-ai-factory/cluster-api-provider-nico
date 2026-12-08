# Getting Started

CAPNICo is a Cluster API infrastructure provider. It turns each Cluster API
`Machine` into one NICo instance on bare metal. It does not install Kubernetes
and it does not join nodes. The kubeadm bootstrap and control-plane providers do
that, and CAPNICo carries their cloud-init to the instance as user data.

This page covers three paths. Start with Path A even if you have hardware,
because it is the fastest way to learn what a healthy reconcile looks like, and
you want that baseline when Path C misbehaves.

| Path | Needs | Gets you |
|---|---|---|
| [Path A, the in-repo fake](#path-a-the-built-in-fake) | Docker and kind. | The full reconcile loop in about 5 minutes, with no NICo at all. |
| [Path B, a local NICo](#path-b-against-a-real-nico) | Docker, kind, and the infra-controller repository. | The real NICo REST API, against mock hosts. |
| [Path C, production](#path-c-production-against-an-existing-nico-site) | An existing NICo site with real hardware. | Machines that actually boot. |

## Before You Start

Clone this repository, because every path below runs `make` and reads files from
the checkout.

```bash
git clone https://github.com/dsx-ai-factory/cluster-api-provider-nico
cd cluster-api-provider-nico
```

Install the tools in the following table. `make tilt-up` calls `ctlptl`, `tilt`,
and `helm` directly and does not install them for you.

| Tool | Used for |
|---|---|
| [Docker](https://docs.docker.com/engine/install/) | Builds and the kind node. |
| [ctlptl](https://github.com/tilt-dev/ctlptl) | Creates the kind cluster and its local registry. |
| [kind](https://kind.sigs.k8s.io/) | Runs the local cluster. `ctlptl` invokes this binary directly. |
| [tilt](https://docs.tilt.dev/install.html) | Runs the development loop. |
| [helm](https://helm.sh/docs/intro/install/) | Installs the provider chart. |
| `kubectl` | Applies manifests and inspects cluster resources. |
| [Go](https://go.dev/dl/) | Builds the manager and the codegen tools. |
| [clusterctl](https://cluster-api.sigs.k8s.io/user/quick-start) | Paths B and C only. |
| [devspace](https://www.devspace.sh) | Path B only, where it deploys the local NICo stack. |

Ports `10352` for the Tilt UI and `5006` for the local registry must be free.

## Path A: The Built-In Fake

The repository ships a fake NICo endpoint, so you need no hardware and no NICo
access.

In the first terminal, start the loop and leave it running. `Ctrl-C` stops the
loop, and `make tilt-down` deletes the cluster.

```bash
make tilt-up     # kind + CAPI core + kubeadm providers + CAPNICo + fake NICo
```

The Tilt UI is on `localhost:10352`, deliberately not Tilt's default 10350, so
this can run beside another Cluster API environment. `make run-fake` serves the
fake alone on `:8090`.

In the second terminal, wait for the provider to be up before you apply
anything. On a cold start, Tilt is still building images, and the CRDs and the
`capnico-system` namespace do not exist yet.

```bash
export KUBECONFIG=~/.kube/capnico.kubeconfig

kubectl wait --for=condition=Established --timeout=5m \
  crd/nicomachines.infrastructure.cluster.x-k8s.io
kubectl -n capnico-system rollout status deploy -l control-plane=controller-manager --timeout=5m

kubectl apply -f examples/cluster-fake.yaml
kubectl get nicoclusters,nicomachines -A
```

`examples/cluster-fake.yaml` creates CAPI `Machine` objects directly with
ready-made bootstrap Secrets, because CAPNICo provisions infrastructure and
nothing else.

Watch a machine converge:

```bash
kubectl describe nicomachine demo-cp-0
```

Both machines should end with a provider ID and `Provisioned`. The worker
briefly shows `ControlPlanePriorityDeferred`, and that is correct, because
workers wait behind control-plane machines competing for the same instance type.

`status.conditions` is where the answer is. Every stall has a named reason, such
as `WaitingForBootstrapData`, `InstanceTypeUnavailable`,
`WaitingForIdentitySecret`, `ControlPlanePriorityDeferred`, and
`InstanceNotReady`.

## Path B: Against a Real NICo

### What Must Already Exist

CAPNICo creates instances, and it creates nothing else. Before it can work, the
NICo side needs four things.

- A site, which goes on `NicoCluster.spec.siteID`.
- A VPC, which goes on `NicoMachine.spec.vpcID`, not on the cluster.
- A subnet, one per interface attachment. Sites with Native Networking enabled
  use `vpcPrefixID` instead of `subnetID`.
- An instance type for control-plane and worker machines.

For a local NICo, `hack/local-nico-seed.sh` creates all of these, as described
in [Seed Test Resources](#seed-test-resources) below.

### Standing Up a Local NICo

[NVIDIA/infra-controller](https://github.com/NVIDIA/infra-controller) runs
locally with mock hosts, which is enough to exercise CAPNICo against the real
REST API.

<Warning>
`bootstrap-prereqs.sh` operates on the current Kubernetes context. Set
`KUBECONFIG` to a dedicated local kind cluster before you run the script. Do not
use the Path A cluster or a shared or remote cluster.
</Warning>

Create that dedicated cluster first. The bootstrap script assumes an empty
cluster and does not create one. The deploy step loads locally built images into
contexts named `kind-<cluster>`, so create the cluster with `kind`:

```bash
kind create cluster --name nico --kubeconfig ~/.kube/nico.kubeconfig
export KUBECONFIG=~/.kube/nico.kubeconfig
```

From that repository, run the following two commands:

```bash
dev/deployment/devspace/bootstrap-prereqs.sh   # cert-manager, PostgreSQL, Vault, Temporal, Keycloak
devspace deploy -n nico-system                 # Core + REST + machine-a-tron (the mock hosts)
```

Both build a full Rust and Go workspace plus several images, so plan for two
constraints.

- Docker needs 8 CPUs, 12 GB of RAM, and 100 GB of free disk, at minimum.
- The final verification step of `devspace deploy` runs 15 to 20 minutes with no
  output. That is expected, and it is not a hang.

For a real site instead, refer to that repository's `helm-prereqs/setup.sh`.

Keep the REST API and Keycloak reachable:

```bash
kubectl -n nico-rest port-forward service/nico-rest-api 18388:8388
kubectl -n nico-rest port-forward service/keycloak     18082:8082
```

### Seed Test Resources

A fresh local site has mock hosts but no VPC, instance type, or allocation yet.
[Create a Cluster](#create-a-cluster) below needs all three, and nothing up to
this point creates them. The seed script is safe to re-run, because it reuses
what already exists rather than duplicating it. It also extends the realm's
access-token lifespan from the 5-minute default.

```bash
hack/local-nico-seed.sh > /tmp/nico-env.sh
source /tmp/nico-env.sh
```

Mint a token and confirm the API answers:

```bash
TOKEN=$(curl -fsS -X POST http://localhost:18082/realms/nico-dev/protocol/openid-connect/token \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  -d 'client_id=nico-api' -d 'client_secret=nico-local-secret' \
  -d 'grant_type=password' \
  -d 'username=admin@example.com' -d 'password=adminpassword' | jq -r .access_token)

curl -fsS http://localhost:18388/v2/org/test-org/nico/tenant/current \
  -H "Authorization: Bearer ${TOKEN}" | jq
```

### The Credentials Secret

Two clusters are in play from here. NICo runs in the one `devspace deploy` just
built. CAPNICo runs in your management cluster, and the Path A kind cluster is
fine for that. If you started at Path B, or tore the Path A cluster down with
`make tilt-down`, create one now:

```bash
kind create cluster --name mgmt --kubeconfig ~/.kube/mgmt.kubeconfig
export KUBECONFIG=~/.kube/mgmt.kubeconfig
```

If you kept the Path A cluster, point `KUBECONFIG` back at it, because the
previous section left it set to the NICo cluster:

```bash
export KUBECONFIG=~/.kube/capnico.kubeconfig
```

The commands below target the management cluster, so point `KUBECONFIG` at it.

`endpoint` must be reachable from a pod in the management cluster, not from your
laptop. NICo and CAPNICo run in separate clusters here, so the NICo REST Service
needs exposing first. `nico-rest-api` is a ClusterIP Service, which no other
cluster can reach. Change it to a NodePort, and read the NICo node address off
the shared Docker network that kind places every cluster on:

```bash
KUBECONFIG=~/.kube/nico.kubeconfig \
  kubectl -n nico-rest patch svc nico-rest-api -p '{"spec":{"type":"NodePort"}}'

KUBECONFIG=~/.kube/nico.kubeconfig \
  kubectl -n nico-rest get svc nico-rest-api    # note the port mapped from 8388

docker inspect nico-control-plane \
  --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}'
```

That gives an endpoint of the form `http://<node-address>:<node-port>`. If you
install CAPNICo into the NICo cluster instead, use
`http://nico-rest-api.nico-rest.svc.cluster.local:8388`, because the in-cluster
DNS name resolves only within that cluster.

The Secret requires `endpoint` and `orgID`, then exactly one authentication
mode. Never supply both, because a token and OAuth keys together are rejected.

```bash
kubectl create namespace capnico-system --dry-run=client -o yaml | kubectl apply -f -

kubectl create secret generic nico-credentials -n capnico-system \
  --from-literal=endpoint=http://<node-address>:<node-port> \
  --from-literal=orgID=test-org \
  --from-literal=apiName=nico \
  --from-literal=token="${TOKEN}"
```

Check the endpoint from a pod, not a shell. A `401` confirms the request reached
NICo, which is what you want here. A connection error means it did not:

```bash
kubectl -n capnico-system run netcheck --rm -it --restart=Never \
  --image=curlimages/curl -- \
  curl -sv http://<node-address>:<node-port>/v2/org/test-org/nico/tenant/current
```

Clients are cached per Secret `resourceVersion`, so an external rotation is
picked up on the next reconcile with no manager restart.

### Install the Provider

Install Cluster API:

```bash
clusterctl init --bootstrap kubeadm --control-plane kubeadm
```

The chart also renders `capnico-system` as a Namespace, and the previous section
already created it for the credentials Secret. Give Helm ownership of that
namespace first, or the install fails with `invalid ownership metadata`:

```bash
kubectl label    namespace capnico-system app.kubernetes.io/managed-by=Helm --overwrite
kubectl annotate namespace capnico-system meta.helm.sh/release-name=capi-provider-nico --overwrite
kubectl annotate namespace capnico-system meta.helm.sh/release-namespace=capnico-system --overwrite
```

Then install the provider chart. Check the tag against the current releases
first, because a published release does not guarantee a published container
image:

```bash
helm upgrade --install capi-provider-nico ./chart \
  --namespace capnico-system \
  --set manager.image.repository=ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller \
  --set manager.image.tag=v0.0.45 --wait
```

You can also install from a published release with `clusterctl` by adding the
release asset URL to `~/.config/cluster-api/clusterctl.yaml`, then running
`clusterctl init --infrastructure nico:<version>`.

### Create a Cluster

Three templates live under `examples/kubeadm/`. List a template's variables with
`clusterctl generate cluster demo --from <template> --list-variables`.

| Template | Use when |
|---|---|
| `cluster.yaml` | A stable API endpoint already exists, such as DNS, an external load balancer, or your own kube-vip. |
| `cluster-kube-vip.yaml` | You want the template to bootstrap kube-vip as a static pod. |
| `cluster-single-control-plane-static-ip.yaml` | You are doing developer bring-up only, with a single control plane, a requested IP, and no high availability. |

For a local NICo, running `source /tmp/nico-env.sh` from
[Seed Test Resources](#seed-test-resources) above sets `NICO_SITE_ID`,
`NICO_VPC_ID`, the instance type IDs, `NICO_NETWORK_METHOD`, and
`NICO_NETWORK_ID`. Only the iPXE scripts and the control-plane endpoint stay as
placeholders, since nothing local boots them.

```bash
kubectl create namespace demo

source /tmp/nico-env.sh
NICO_CONTROL_PLANE_IPXE_SCRIPT='chain https://boot.example.com/ipxe/control-plane.ipxe' \
NICO_WORKER_IPXE_SCRIPT='chain https://boot.example.com/ipxe/worker.ipxe' \
CONTROL_PLANE_ENDPOINT_HOST=10.0.0.100 \
clusterctl generate cluster demo --from examples/kubeadm/cluster.yaml \
  --target-namespace demo --kubernetes-version v1.36.0 \
  --control-plane-machine-count 1 --worker-machine-count 1 | kubectl apply -f -
```

If reconciliation reports `401 Unauthorized` or `TenantResolutionFailed` partway
through, the static token from
[The Credentials Secret](#the-credentials-secret) has expired. Re-mint it and
update the Secret, the same way as before.

Against a local NICo, this is as far as Path B goes. When
`kubectl -n demo get nicomachine` reaches `PROVISIONED=true`, the integration
between CAPNICo and NICo works end to end. It does not reach a booted, `Ready`
node, because the iPXE URLs above are placeholders and `machine-a-tron` only
mocks the hardware, so nothing ever actually boots `kubeadm`.

Only the control-plane machine reaches `PROVISIONED=true`. Worker machines stay
on `WaitingForBootstrapData` for as long as the cluster exists. A worker needs a
join token, a join token needs an initialized control plane, and the control
plane never initializes because no node ever boots. That is expected here, not a
failure.

For a real boot chain, refer to
[What Has to Be in the OS Image](#what-has-to-be-in-the-os-image) below and to
Path C.

Nodes get their provider ID from the NICo metadata service. The templates read
`169.254.169.254:7777/latest/meta-data/instance-id` and patch kubelet with
`providerID: nico://<instance-id>`. That is how Cluster API matches a `Node`
back to its `Machine`.

## Path C: Production Against an Existing NICo Site

This path assumes the site is already installed, its machines are enrolled, and
someone can issue you a token. You are adding CAPNICo to it.

### 1. Collect Seven Values

Everything CAPNICo needs is an ID you look up. Install
[`nicocli`](https://github.com/NVIDIA/infra-controller/tree/main/rest-api/cli)
from the infra-controller repository by running `make nico-cli` and then
`nicocli init`, then read the values off the following table.

| Value | Where it goes | Find it with |
|---|---|---|
| API base URL | Secret `endpoint` | Your site operator |
| Org | Secret `orgID` | Your site operator |
| API name | Secret `apiName` | The path segment in a working URL |
| Site ID | `NicoCluster.spec.siteID` | `nicocli site list` |
| VPC ID | `NicoMachine.spec.vpcID` | `nicocli vpc list` |
| VPC prefix ID | `NICO_NETWORK_ID` | `nicocli vpc-prefix list` |
| Instance type IDs | `NICO_*_INSTANCE_TYPE_ID` | `nicocli instance-type list` |

You can optionally collect SSH key groups with `nicocli sshkeygroup list` for
Serial-over-LAN.

You also need an iPXE script URL per role that boots an OS image able to consume
kubeadm cloud-init. CAPNICo does not supply one.

### 2. Check the Instance Types Have Allocations

This is the failure that wastes the most time. CAPNICo does not create an
instance unless NICo reports free capacity for its instance type. Before every
create, it reads `allocationStats.unusedUsable` and treats zero as unavailable:

```
Instance type "…" has no unused usable allocations (total=0 used=0 unused=0 unusedUsable=0)
```

That figure comes from NICo allocations, which are a separate resource from the
instance type. An instance type with no allocation looks perfectly healthy in
`nicocli instance-type get` and provisions nothing. Machines sit in
`InstanceTypeUnavailable` and retry every 2 minutes, forever.

```bash
nicocli allocation list
nicocli instance-type get <instance-type-id>   # confirm allocationStats.unusedUsable > 0
```

If the response omits `allocationStats.unusedUsable` entirely, CAPNICo fails the
reconcile with an error naming that field rather than guessing.

The full dependency order is the site, then the site IP blocks, then the
instance types, then the allocations, then the VPCs, and finally the VPC
prefixes. NICo creates site IP blocks itself from fabric prefixes the site
reports, and the rest are yours. `nicocli site bootstrap --file <manifest>`
walks that chain in order and is the sanctioned way to create those resources,
as `rest-api/cli/examples/site-prerequisites.yaml` shows. The command never
creates the site itself.

### 3. Get a Machine-Usable Credential

CAPNICo supports a static `token` or OAuth client credentials. A token minted by
an interactive password grant works until it expires. For long-lived production
access, use OAuth client credentials.

```bash
kubectl create namespace capnico-system --dry-run=client -o yaml | kubectl apply -f -

kubectl create secret generic nico-credentials -n capnico-system \
  --from-literal=endpoint=https://nico.example.com \
  --from-literal=orgID=your-org \
  --from-literal=apiName=nico \
  --from-literal=tokenURL=https://issuer.example.com/token \
  --from-literal=clientID=<client-id> \
  --from-literal=clientSecret=<client-secret> \
  --from-literal=scope=<scope> \
  --from-file=ca.crt=/path/to/site-ca.pem
```

Never set `token` alongside the OAuth keys, because supplying both is rejected.

If your site's API uses a private CA, pass `ca.crt`. Prefer that over
`insecureSkipTLSVerify`. Two details of `ca.crt` catch people out:

- It replaces the system trust store rather than adding to it. With `ca.crt`
  set, the controller trusts only the certificates in that bundle.
- It applies to the OAuth `tokenURL` as well as to `endpoint`, because both
  calls share one HTTP client. If the token issuer uses a public CA or a
  different private CA, put that CA in the same bundle, or the token request
  fails with `x509: certificate signed by unknown authority` even though the
  API itself verifies.

The management cluster must reach both service endpoints and pull the controller
image.

- Reach `endpoint`. Resolve and route it from a pod, not from your laptop.
- Pull the controller image. Releases publish it to GHCR, as step 4 describes.
  Mirror it into your own registry if the cluster cannot reach `ghcr.io`.
- Reach the OAuth `tokenURL`, which is often a different host from the API.

The identity behind this credential needs the `TENANT_ADMIN` role in the org
that `orgID` names. Failure-domain placement and `spec.machineID` also need the
`targetedInstanceCreation` tenant capability, and graceful reboot needs
`PROVIDER_ADMIN` in the provider org. Separate provider and tenant orgs are
supported through a second Secret. Before you request the client, read
[NICo Identity Requirements](#nico-identity-requirements) for the role per
operation, the token claims, and the capability.

If the management cluster reaches NICo through an HTTP proxy, set the standard
`HTTPS_PROXY`, `HTTP_PROXY`, and `NO_PROXY` variables on the controller. It reads
them from its environment, and they apply to both `endpoint` and `tokenURL`.
`NO_PROXY` must include the Kubernetes API server, either its Service IP or the
cluster's Service CIDR, along with `.svc` and `.cluster.local`. Otherwise, the
controller's calls to the Kubernetes API go through the proxy and usually fail.
Find the API server's Service IP with
`kubectl get svc kubernetes -n default -o jsonpath='{.spec.clusterIP}'`.

Put the variables in a values file that step 4 passes to Helm. `NO_PROXY` holds
commas, and a values file avoids escaping them for `--set`:

```yaml
# capnico-values.yaml
manager:
  envOverrides:
    HTTPS_PROXY: http://proxy.example.com:3128
    HTTP_PROXY: http://proxy.example.com:3128
    NO_PROXY: 10.96.0.1,10.96.0.0/12,.svc,.cluster.local,localhost,127.0.0.1
```

Skip this file if the cluster reaches NICo directly.

### 4. Install the Published Chart

Each release publishes a Helm chart and a multi-arch controller image to GHCR,
so you do not need a checkout or a build. Pick a version from the
[releases page](https://github.com/dsx-ai-factory/cluster-api-provider-nico/releases).
The chart version is the release tag without the leading `v`.

```bash
export VERSION=v0.0.45
export CHART=oci://ghcr.io/dsx-ai-factory/cluster-api-provider-nico/charts/capi-provider-nico
export IMAGE=ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller
```

Pin the controller image by digest, so the cluster runs the exact build you
reviewed even if a tag is later moved. The release workflow summary lists each
digest. You can also read it from the registry:

```bash
crane digest "${IMAGE}:${VERSION}"
# or: docker buildx imagetools inspect "${IMAGE}:${VERSION}" --format '{{json .Manifest.Digest}}'
```

```bash
export DIGEST=sha256:<digest-from-above>
```

Install Cluster API:

```bash
clusterctl init --bootstrap kubeadm --control-plane kubeadm
```

The chart renders `capnico-system` as a Namespace, and step 3 already created
it for the credentials Secret. Give Helm ownership of that namespace first, or
the install fails with `invalid ownership metadata`:

```bash
kubectl label    namespace capnico-system app.kubernetes.io/managed-by=Helm --overwrite
kubectl annotate namespace capnico-system meta.helm.sh/release-name=capi-provider-nico --overwrite
kubectl annotate namespace capnico-system meta.helm.sh/release-namespace=capnico-system --overwrite
```

Then install the provider. A `repository` value that contains `@` is used as is,
so the chart ignores the tag and pulls by digest. Drop the `--values` line if
you skipped the proxy file in step 3:

```bash
helm upgrade --install capi-provider-nico "${CHART}" \
  --version "${VERSION#v}" \
  --namespace capnico-system \
  --set manager.image.repository="${IMAGE}@${DIGEST}" \
  --values capnico-values.yaml \
  --wait
```

For GitOps, keep the same inputs in the values file and commit it. The chart
version and the image digest together pin the whole install:

```yaml
# capnico-values.yaml
manager:
  image:
    repository: ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller@sha256:<digest>
```

If the management cluster cannot reach `ghcr.io`, copy both artifacts into your
own registry. `crane copy` preserves the digest, so the pin stays valid. Log
both tools in to your registry first if it needs authentication. Each keeps its
own credentials, and neither uses a Kubernetes pull Secret. Read the token
without echoing it, so it stays out of your shell history:

```bash
printf 'Registry token: '; read -rs REGISTRY_TOKEN; echo
printf '%s' "${REGISTRY_TOKEN}" | crane auth login <your-registry> -u <user> --password-stdin
printf '%s' "${REGISTRY_TOKEN}" | helm registry login <your-registry> -u <user> --password-stdin

crane copy "${IMAGE}@${DIGEST}" "<your-registry>/cluster-api-provider-nico/controller:${VERSION}"
helm pull "${CHART}" --version "${VERSION#v}"
helm push "capi-provider-nico-${VERSION#v}.tgz" oci://<your-registry>/charts
```

Then point `CHART` and `IMAGE` at your registry. If that registry needs
authentication, the `helm registry login` above covers Helm pulling the chart.
The kubelet pulls the controller image separately, so also create a pull Secret
in the same namespace and name it on the release:

```bash
kubectl create secret docker-registry regcred -n capnico-system \
  --docker-server=<your-registry> \
  --docker-username=<user> --docker-password="${REGISTRY_TOKEN}"
unset REGISTRY_TOKEN

helm upgrade --install capi-provider-nico "${CHART}" \
  --version "${VERSION#v}" \
  --namespace capnico-system \
  --set manager.image.repository="${IMAGE}@${DIGEST}" \
  --set-json 'imagePullSecrets=[{"name":"regcred"}]' \
  --values capnico-values.yaml \
  --wait
```

To run an unreleased build instead, build and push it from a checkout with
`make docker-buildx IMG=<your-registry>/cluster-api-provider-nico/controller:<tag> PLATFORMS=linux/amd64,linux/arm64`,
then point `manager.image.repository` and `manager.image.tag` at that image.

Released deployments log structured JSON, and `--zap-devel` is a local-only
value.

Credentials can be provider-level, meaning one Secret in `capnico-system` used
by every cluster, or per-cluster through `NicoCluster.spec.identityRef` in the
`NicoCluster`'s namespace, naming a Secret or a `NicoIdentity` that names one.
Use per-cluster credentials when one management cluster drives several sites or
tenants.

### 5. Prove the Credentials Before Creating Machines

Readiness on a `NicoCluster` is a validation check that asks whether this
identity can reach NICo and resolve a tenant, and it provisions nothing. A
throwaway `NicoCluster` is therefore a free credential test that cannot cost you
hardware.

A `NicoCluster` only starts reconciling after a CAPI `Cluster` sets an owner
reference on it. A bare `NicoCluster` with no owning `Cluster` sits forever
logging `Waiting for Cluster controller to set OwnerRef on NicoCluster` and
never even attempts the credential check. Apply both objects:

```bash
kubectl create namespace demo

kubectl apply -f - <<EOF
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: NicoCluster
metadata:
  name: credcheck
  namespace: demo
spec:
  siteID: "<site-id>"
---
apiVersion: cluster.x-k8s.io/v1beta2
kind: Cluster
metadata:
  name: credcheck
  namespace: demo
spec:
  infrastructureRef:
    apiGroup: infrastructure.cluster.x-k8s.io
    kind: NicoCluster
    name: credcheck
EOF

kubectl -n demo describe nicocluster credcheck | sed -n '/Conditions/,$p'
```

Ready means the identity resolved a tenant, so auth, TLS, routing, and org are
all correct. Not ready names the failure: `WaitingForIdentitySecret` for a
missing or misnamed Secret, `IdentityConfigurationFailed` for one the provider
cannot parse, `TLSVerifyFailed` for certificate verification failures, and
`EndpointUnreachable` for network failures before an HTTP response. Other tenant
lookup failures use `TenantResolutionFailed`. Step 7 covers these reasons.

Fix this before you create a single Machine, then clean up. Delete the `Cluster`
first, as described in [Common Pitfalls](#common-pitfalls) below:

```bash
kubectl -n demo delete cluster credcheck
```

### 6. First Cluster With One Control Plane and One Worker

This is the smallest thing that proves the path end to end. Use `cluster.yaml`
with an endpoint you already control, so the first run does not also debug
kube-vip.

```bash
NICO_SITE_ID=<site-id> \
NICO_VPC_ID=<vpc-id> \
NICO_CONTROL_PLANE_INSTANCE_TYPE_ID=<cp-type-id> \
NICO_WORKER_INSTANCE_TYPE_ID=<worker-type-id> \
NICO_NETWORK_METHOD=vpcPrefixID \
NICO_NETWORK_ID=<vpc-prefix-id> \
NICO_CONTROL_PLANE_IPXE_SCRIPT='chain https://boot.example.com/ipxe/control-plane.ipxe' \
NICO_WORKER_IPXE_SCRIPT='chain https://boot.example.com/ipxe/worker.ipxe' \
CONTROL_PLANE_ENDPOINT_HOST=<stable-api-endpoint> \
clusterctl generate cluster demo --from examples/kubeadm/cluster.yaml \
  --target-namespace demo --kubernetes-version v1.36.0 \
  --control-plane-machine-count 1 --worker-machine-count 1 | kubectl apply -f -
```

Watch it in the order things actually happen:

```bash
kubectl -n demo get nicocluster,nicomachine          # NicoCluster ready, then instance IDs appear
nicocli instance list --status provisioned           # the same IDs, from NICo's side
clusterctl describe cluster demo -n demo             # CAPI's view
kubectl --kubeconfig <(clusterctl get kubeconfig demo -n demo) get nodes
```

A node appearing means the whole chain worked. CAPNICo created the instance, it
booted the iPXE image, cloud-init ran kubeadm, and kubelet picked up
`providerID: nico://<instance-id>` from the metadata service.

⚠️ **The `NICO_*_IPXE_SCRIPT` values above are placeholders** —
`boot.example.com` does not exist. Replace them with your own site's real,
working iPXE chain (boot-loader URL + image URL) before expecting a node to
actually appear. CAPNICo will still create the instance and report
`Provisioned` against a placeholder script — that step only proves CAPNICo's
own job is done, not that anything booted. See "What has to be in the OS
image" below for what that chain needs to deliver.

#### Validating without the kubeadm providers

The templates above need the kubeadm bootstrap and control-plane providers
installed on the management cluster, which step 4 does with
`clusterctl init --bootstrap kubeadm --control-plane kubeadm`. Not every real
site has them, because some run a different orchestrator on top of CAPNICo
instead of vanilla kubeadm CAPI.

If yours does not, you can still validate CAPNICo on its own by creating a
`Machine` and `NicoMachine` directly instead of going through
`KubeadmControlPlane`, following the pattern in `examples/cluster-fake.yaml`.
That proves CAPNICo's own create-then-status behavior against the real REST API
and real hardware without depending on kubeadm at all.

### 7. When It Stalls

`status.conditions` on the `NicoMachine` names the reason. Read it first,
because every stall in the following table is a distinct, named reason, not a
generic timeout.

| Reason | Means |
|---|---|
| `WaitingForIdentitySecret` | The Secret is missing or misnamed. |
| `WaitingForNicoIdentity` | The `NicoIdentity` that `identityRef` names is missing or misnamed. |
| `TenantResolutionFailed` | The tenant lookup failed. Check the org, `apiName`, and authentication configuration against your site operator's requirements. |
| `TLSVerifyFailed` | The NICo API connection failed TLS certificate verification. Check the certificate's validity, hostname, and trust chain with your site operator. |
| `EndpointUnreachable` | The NICo API request failed before receiving an HTTP response. Check DNS, routing, firewall rules, and NICo availability from the management cluster. |
| `InstanceTypeNotFound` | The instance type ID is wrong, or the org is wrong. |
| `InstanceTypeUnavailable` | There is no free allocation, which step 2 covers. |
| `ControlPlanePriorityDeferred` | A control-plane machine is waiting on this type, so workers wait. |
| `WaitingForBootstrapData` | The kubeadm provider has not written the Secret yet. |
| `InstanceCreateFailed` | NICo rejected the create, and the message carries its error. |
| `InstanceNotReady` | The instance exists and is booting, which is normal for several minutes. With phone-home enabled, it stays `Provisioning` until cloud-init finishes on the host. |

Nothing here polls faster than it needs to. The intervals are 15 seconds on the
fast path, 30 seconds while an instance boots or tears down, 2 minutes when
capacity is exhausted, and about 5 minutes after the object is ready, jittered
up to a minute per object so a large cluster does not requeue in lockstep.

If an instance is created but no node ever appears, CAPNICo has done its job and
the problem is below it, in the iPXE image, cloud-init, or network reachability
to the control-plane endpoint.

## NICo Identity Requirements

Use this section to request a client from your identity team and a tenant setup
from your site operator. It lists what the NICo REST API checks on each call
CAPNICo makes. NICo enforces all of it, and CAPNICo only reports the result.

NICo authorizes a request in three layers. A missing capability returns HTTP
403. A missing role returns 403, or 401 when the roles come from a token claim
and the token carries no role for the org.

- A role in the org. The token must give the identity a role in the org that the
  Secret's `orgID` names. The identity provider and the NICo issuer
  configuration decide this.
- Access to the site. The tenant of that org needs an allocation at the site,
  which [step 2](#2-check-the-instance-types-have-allocations) covers.
- A tenant capability. `targetedInstanceCreation` is a setting on the tenant
  account. It is not a role, and no token claim carries it.

### Role and Capability per Operation

NICo has three roles: `PROVIDER_ADMIN`, `PROVIDER_VIEWER`, and `TENANT_ADMIN`.
The instance and VPC endpoints accept only `TENANT_ADMIN`, so a credential with
only a provider role cannot provision. The following table shows what each
CAPNICo operation needs.

| Operation | NICo API call | Role in the `orgID` org | Tenant capability |
|---|---|---|---|
| Readiness check on `NicoCluster` | Get current tenant | `TENANT_ADMIN` | None |
| Capacity check before create | Get instance type | `TENANT_ADMIN` | None |
| Site and VPC lookups | List sites, get VPC | `TENANT_ADMIN` | None |
| Create an instance | Create instance | `TENANT_ADMIN` | None |
| Create in a failure domain, or with `spec.machineID` | Create instance with `machineLabelSelector` or `machineId` | `TENANT_ADMIN` | `targetedInstanceCreation` at the site |
| Find, read, and label an instance | List, get, and update instance | `TENANT_ADMIN` | None |
| Hard reboot | Update instance with `triggerReboot` | `TENANT_ADMIN` | None |
| Delete and repair | Delete instance | `TENANT_ADMIN` | None |
| Read the machine behind an instance | Get machine | `TENANT_ADMIN` | None. For a tenant-only identity without `targetedInstanceCreation`, NICo omits the attached DPU, so `status.primaryDPUMachineID` stays empty. |
| Discover failure domains | List machines | `TENANT_ADMIN` | `targetedInstanceCreation` at the site |
| Graceful reboot | Machine power control | `PROVIDER_ADMIN` | None |

The readiness check also creates the tenant record for the org on first use, so
the org does not need a tenant before you start.

A provider role in the same org, for a provider that owns the site, also lets
the identity list machines and read the attached DPU. It does not replace the
capability on create. CAPNICo then publishes the failure domains, and NICo
rejects every create that requests one. Grant `targetedInstanceCreation`
whenever you set `NicoCluster.spec.failureDomainLabelKey`.

A provider role in the tenant org can also remove access. When the identity has
one, NICo checks machine reads against the org's provider and ignores the
capability. If that provider does not own the site, listing machines at the site
and reading a machine both return 403. Do not add a provider role to the tenant
identity unless the org's provider owns the site.

### Token Claims

NICo does not read one fixed set of claims. The `issuers` block of the NICo REST
API configuration decides how a token maps to an org and its roles. Ask your
site operator which mapping applies to your issuer. Every token needs the
following.

- A signature that the issuer's JWKS validates, and an `iss` claim that matches
  the configured issuer exactly.
- A `sub` claim. NICo keys the caller's user record on it.
- An `aud` claim with at least one of the audiences the issuer configuration
  lists, when it lists any. A mismatch returns 401. A mapping can also require
  an audience for its org, and a mismatch there returns 403.
- Every scope the issuer configuration requires, when it requires any. NICo
  reads `scope`, `scopes`, or `scp`, and a missing scope returns 403. Put the
  scopes to request in the Secret's `scope` key.
- Membership of the `orgID` org with the role from the previous table.

How the org and role reach NICo depends on the mapping the operator configured.
The following table shows the four cases.

| Issuer mapping | What the token must carry |
|---|---|
| Static org and static roles | No org or role claim. The operator maps the issuer, and optionally an audience, to the org and its roles. |
| Static org marked as a service account | No org or role claim. NICo gives the identity `PROVIDER_ADMIN` and `TENANT_ADMIN` in the org. This is a dual-role credential, so the notes on a provider role in the same org apply. |
| Roles, or org and roles, read from claims | The claim paths the operator names in `rolesAttribute` and `orgAttribute`. Roles are an array or a space-separated string. |
| Keycloak | Realm roles in `realm_access.roles`, each named `<org>:<ROLE>`, for example `your-org:TENANT_ADMIN`. Assign the realm role to the client's service-account user. |

NICo compares org names in lowercase on some paths and exactly on others, so use
a lowercase org name and the same value in `orgID`. Role names also match with a
legacy prefix, such as `NICO_TENANT_ADMIN`. Use the unprefixed form for new
roles.

For the issuer configuration and the Keycloak commands, refer to the
[issuer configuration guide](https://github.com/dsx-ai-factory/infra-controller/blob/main/rest-api/auth/README.md),
[organization and permissions](https://github.com/dsx-ai-factory/infra-controller/blob/main/docs/configuration/org-permissions.md),
and
[tenant management with Keycloak](https://github.com/dsx-ai-factory/infra-controller/blob/main/docs/configuration/tenant-management-keycloak.md)
in the infra-controller repository.

### The Tenant Capability

`targetedInstanceCreation` gates three CAPNICo features: failure-domain
discovery, failure-domain placement, and `NicoMachine.spec.machineID`. A NICo
Provider Admin grants it on the tenant account, for all sites of the provider or
per site. NICo resolves it for the site of each request. Refer to
[granting targeted instance creation](https://github.com/dsx-ai-factory/infra-controller/blob/main/docs/configuration/tenant_management.md#granting-targeted-instance-creation)
in the infra-controller repository for the command.

The site depends on the operation.

- Failure-domain discovery always lists the machines at
  `NicoCluster.spec.siteID`, with the cluster's credential.
- Creating an instance uses `NicoCluster.spec.siteID` and the cluster's
  credential, unless the `NicoMachine` sets `spec.siteID`. That machine is
  created at its own site, with the Secret in its `spec.identityRef` or the
  provider-level Secret, and with its own `spec.failureDomainLabelKey`.

A per-site grant for the cluster site does not cover a machine with its own
`spec.siteID`. Grant the capability at that site too, to the tenant of the
credential the machine uses, or the create returns 403.

Without the capability, a tenant-only identity still provisions, without
placement. The following table shows what you observe.

| Feature | Without the capability |
|---|---|
| Failure-domain discovery | With a tenant-only identity, `NicoCluster.status.failureDomains` stays empty, and the cluster provisions without placement. Only a debug-level log line records the 403. With a provider role in the same org, for a provider that owns the site, discovery succeeds and the next row applies. A provider role alone does not restore discovery: when the org's provider does not own the site, the list call returns 403 and the list stays empty. A 403 also clears a list that was already published, so revoking the capability removes the failure domains from `NicoCluster.status.failureDomains` on the next reconcile. |
| Create in a failure domain | `FailureDomainPlacementFailed` on the `NicoMachine`, retried on a long interval. |
| `spec.machineID` with no failure domain | `InstanceCreateFailed`, and the message carries the NICo 403. |

### The Optional Power-Control Credential

Graceful reboot calls the NICo machine power API, which accepts only
`PROVIDER_ADMIN`. `PROVIDER_VIEWER` and `TENANT_ADMIN` are rejected. The org
must have an infrastructure provider, and that provider must own the machine.
NICo answers 404 for a machine of another provider.

Choose one of the following two layouts.

- One org is both provider and tenant, which is common for a service-account
  org. Give the identity `TENANT_ADMIN` and `PROVIDER_ADMIN` in that org, and
  leave `powerControlIdentityRef` unset.
- The provider org and the tenant org differ. Create a second Secret with the
  same keys, set its `orgID` to the provider org, and name it in
  `NicoCluster.spec.powerControlIdentityRef.name`. Its identity needs
  `PROVIDER_ADMIN` in the provider org. It does not need `TENANT_ADMIN`. The
  second Secret can carry the same client ID and secret as the first when the
  issuer gives that client `PROVIDER_ADMIN` in the provider org.

A `NicoMachine` that sets `spec.siteID` does not read the `NicoCluster`, so it
ignores `NicoCluster.spec.powerControlIdentityRef`. Set
`NicoMachine.spec.powerControlIdentityRef.name` on that machine to a Secret in
the machine's namespace. When it is unset, the machine sends the graceful
request with its ordinary credential, the one that creates the instance. Set
the field before the instance exists. It is immutable after `spec.providerID`
is set.

You can skip this credential. When NICo rejects the graceful request, the
default `nico.nvidia.com/reboot` annotation falls back to a hard reboot, which
needs only `TENANT_ADMIN`. The `nico.nvidia.com/reboot-soft` annotation has no
fallback. Refer to the
[machine reboot](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/README.md#machine-reboot)
section of the README.

### What to Ask For

Send the following list to your identity team and your site operator.

1. An OAuth client that supports the client credentials grant, with its token
   URL, client ID, client secret, and any required scope and audience.
2. `TENANT_ADMIN` for that client in the tenant org, delivered through the
   mapping the NICo issuer configuration uses.
3. An allocation at the site for each instance type the cluster provisions.
4. `targetedInstanceCreation` for the tenant at the site, if you use failure
   domains or `spec.machineID`.
5. `PROVIDER_ADMIN` in the provider org, if you want graceful reboot. When one
   org is both provider and tenant, the same client and the same Secret serve
   both. When the orgs differ, you need a second Secret with the provider
   `orgID`. It can reuse the same client if the issuer gives that client
   `PROVIDER_ADMIN` in the provider org. Otherwise ask for a second client.

Then build the Secret as
[step 3](#3-get-a-machine-usable-credential) shows, and prove it with the
throwaway cluster in
[step 5](#5-prove-the-credentials-before-creating-machines).

## What Has to Be in the OS Image

CAPNICo hands NICo an iPXE script URL and a blob of cloud-init user data, and
then stops. Everything after the machine powers on is the image's job, and
nothing in this repository builds one. A wrong image gives you a created
instance and a node that never registers, and CAPNICo reports `Ready` and is
right to do so.

### The Contract

The following table lists six requirements. All of them come from the two things
CAPNICo actually sets on the create request, a boot source (`ipxeScript` or
`operatingSystemId`) and `userData`, where `buildInstanceCreateRequest` in
`controllers/nicomachine_controller.go` sets the latter.

| Number | Requirement | Why |
|---|---|---|
| 1 | It boots from your iPXE script or registered operating system. | `NicoMachine.spec.ipxeScript` is chained verbatim, and CAPNICo does not host it. Set `spec.operatingSystemID` instead to boot an operating system already registered in NICo. |
| 2 | It runs cloud-init, reading NICo's datasource. | The kubeadm bootstrap provider writes a `#cloud-config`, and CAPNICo passes it through untouched as instance user data. With phone-home enabled, NICo adds a `phone_home` block to it. |
| 3 | It has `kubeadm`, `kubelet`, and a container runtime. | The cloud-config runs `kubeadm init` or `kubeadm join`. It does not install them. |
| 4 | It has `curl`. | `preKubeadmCommands` shells out to it before kubeadm runs. |
| 5 | It can route to `169.254.169.254:7777`. | This is the metadata service, served by the DPU agent, and the provider ID comes from here. |
| 6 | It has a CNI plan. | The templates install none, so nodes stay `NotReady` until something does. |

The `preKubeadmCommands` block at `examples/kubeadm/cluster.yaml`, lines 98 to
104, covers requirements 4 and 5:

```bash
iid=$(curl -fsS --max-time 2 169.254.169.254:7777/latest/meta-data/instance-id || true)
```

That is guarded with `|| true`, so a missing metadata service degrades quietly.
The node joins with no provider ID, and Cluster API never matches it to its
`Machine`. That is the usual cause of a cluster that looks half-built while its
nodes look healthy.

`cluster-kube-vip.yaml` is stricter. Its first `preKubeadmCommands` entry runs
`/usr/local/bin/configure-kube-vip.sh`, which sets `set -euo pipefail` and reads
the peer ASN without `|| true`, at `cluster-kube-vip.yaml:105,118`:

```bash
bgp_peer_as=$(curl -fsS --max-time 2 169.254.169.254:7777/latest/meta-data/asn)
```

A metadata error there aborts the whole step instead of degrading quietly. That
template also needs `ip` from iproute2, a writable `/etc/kubernetes/manifests`,
and the ability to pull `ghcr.io/kube-vip/kube-vip`.

### Which Datasource

NICo serves cloud-init two ways, and a production image is normally configured
for the first with the second as fallback.

- NoCloud, at `http://carbide-pxe.forge/api/v0/cloud-init/`.
- EC2, at `http://169.254.169.254:7777`.

`nico-pxe` in the infra-controller repository is the service that serves both the
iPXE script and the cloud-init data, and `pxe/ipxe/` and `pxe/templates/` are the
files it renders.

### Things You Do Not Bake

Instance identity arrives at first boot, never at build time. That includes the
hostname, join tokens, SPIRE or other trust material, and anything
site-specific. CAPNICo sets `hostname`, `preserve_hostname: false`, and
`manage_etc_hosts` into the cloud-config itself when
`spec.cloudInitInjectHostname` is true, at `internal/nico/userdata.go:13-30`, so
the image must not override them.

A build that bakes identity produces machines that are all the same machine.
Whatever recipe you use, end it with `cloud-init clean` so the next boot is a
real first boot.

### Recipes You Can Copy

Nothing in the following table is a dependency. These are worked examples of the
same contract.

| Source | What it gives you |
|---|---|
| [Image Builder](https://github.com/kubernetes-sigs/image-builder) | The upstream Cluster API way to bake kubeadm, kubelet, and a container runtime into an image. It covers requirement 3, and its output is the normal starting point. |
| [cloud-init datasource docs](https://cloudinit.readthedocs.io/en/latest/reference/datasources.html) | How to pin NoCloud and EC2 so the image reads NICo's datasource, and only NICo's. |
| `pxe/` in the infra-controller repository | `nico-pxe` itself, covering how the iPXE script and the cloud-init payload are served, and the templates it renders. |

The usual shape is Image Builder for the Kubernetes layer, then a small
provisioning step of your own for the datasource configuration and anything
site-specific.

### Installing kubeadm and a CNI at boot instead

If your image doesn't have requirement 3 baked in yet, `preKubeadmCommands`
can install it at boot instead of through Image Builder. Worked example,
validated against a real site — plain kubeadm/kubelet/containerd from
`pkgs.k8s.io`, no site-specific packaging:

```yaml
preKubeadmCommands:
  - |
    set -eux
    cat <<MOD | tee /etc/modules-load.d/k8s.conf
    overlay
    br_netfilter
    MOD
    modprobe overlay
    modprobe br_netfilter
    cat <<SYSCTL | tee /etc/sysctl.d/k8s.conf
    net.bridge.bridge-nf-call-iptables  = 1
    net.bridge.bridge-nf-call-ip6tables = 1
    net.ipv4.ip_forward                 = 1
    SYSCTL
    sysctl --system
    apt-get update
    apt-get install -y ca-certificates curl gpg
    apt-get install -y containerd
    mkdir -p /etc/containerd
    containerd config default | tee /etc/containerd/config.toml
    sed -i 's/SystemdCgroup = false/SystemdCgroup = true/' /etc/containerd/config.toml
    systemctl restart containerd
    mkdir -p /etc/apt/keyrings
    curl -fsSL https://pkgs.k8s.io/core:/stable:/v1.36/deb/Release.key | gpg --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg
    echo 'deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] https://pkgs.k8s.io/core:/stable:/v1.36/deb/ /' | tee /etc/apt/sources.list.d/kubernetes.list
    apt-get update
    apt-get install -y kubelet kubeadm kubectl
    apt-mark hold kubelet kubeadm
    systemctl enable --now kubelet
```

This needs real internet egress from the instance's VPC to reach
`pkgs.k8s.io` — that's a site/VPC network-policy question, not something
CAPNICo or this template controls. If `apt-get update` can't reach it, check
with whoever manages your site's networking before assuming the image itself
is broken.

Requirement 6 (a CNI) can go in the control plane's `postKubeadmCommands` the
same way, applied once `kubeadm init` has actually run:

```yaml
postKubeadmCommands:
  - |
    export KUBECONFIG=/etc/kubernetes/admin.conf
    curl -fsSL -o /tmp/kube-flannel.yml https://github.com/flannel-io/flannel/releases/latest/download/kube-flannel.yml
    pod_cidr='192.168.0.0/16'
    sed -i "s#10.244.0.0/16#${pod_cidr}#" /tmp/kube-flannel.yml
    kubectl apply -f /tmp/kube-flannel.yml
```

Flannel's manifest defaults to `10.244.0.0/16`. The `sed` command above
replaces it with `192.168.0.0/16`, matching `examples/kubeadm/cluster.yaml`.
Set `pod_cidr` to the same cluster-wide Pod CIDR used by
`Cluster.spec.clusterNetwork.pods.cidrBlocks` and kubeadm's
`networking.podSubnet`. Do not use `Node.spec.podCIDR`, which contains only
one node's assigned subnet. Flannel's network must contain the Pod subnets
assigned to every node.

Flannel is just an example, not a recommendation — pin a version rather than
`latest` for anything beyond a one-off test, and match whatever CNI your
production images actually use. Until something applies a CNI, nodes join
and stay `NotReady`, same as requirement 6 in the contract table above.

### Proving an image before you trust it

Boot one instance by hand, with no Cluster API, and check the four things in
order. Each failure looks like a different problem one layer up.

```bash
cloud-init status --wait                                  # 2: datasource reachable, user data applied
curl -fsS 169.254.169.254:7777/latest/meta-data/instance-id   # 5: metadata service
command -v kubeadm kubelet curl                           # 3, 4: tools present
```

Then, after it has joined, run
`kubectl get node <name> -o jsonpath='{.spec.providerID}'`. It must print
`nico://<instance-id>`. An empty value means requirement 5 failed silently.

## Common Pitfalls

### The Spec Freezes After the Provider ID Is Set

CAPNICo builds the create request from the spec and never applies later changes
to a live instance, so CEL rules reject the edit outright. To change machine
infrastructure, make a new `NicoMachineTemplate` and repoint the
`KubeadmControlPlane` or `MachineDeployment`. Cluster API then does a
replacement rollout.

### Delete the Cluster and Let It Finish Before Deleting the Namespace

Deleting the namespace first can remove a per-cluster credentials Secret before
the finalizers run, which strands machines in deletion and leaves NICo instances
to clean up by hand.

### Two Operations Are Annotations on the CAPI Machine, Not CRD Fields

Both annotations in the following table ignore an empty value.

| Annotation | Effect |
|---|---|
| `nico.nvidia.com/reboot` | Try `GracefulRestart`, then hard reboot after 30 minutes without a confirmed workload Node boot ID change. Configure the key with `--reboot-annotation`. |
| `nico.nvidia.com/reboot-soft` | Try `GracefulRestart` without a hard fallback. |
| `nico.nvidia.com/reboot-hard` | Trigger the existing hard instance reboot immediately. |
| `nico.nvidia.com/machine-health-issue` | Forwarded to NICo as context on the delete request. The value parses as JSON in the form `{"category","summary","details"}`, and otherwise is treated as a plain summary with category `Other`. Configure the key with `--repair-annotation`, and set it empty to disable. |

The support level for this provider is Experimental.

## Related Information

- [Architecture](architecture.md) is what to read before you change controller
  behavior.
- [Development](development.md) walks through the local kind, Tilt, Helm, and
  fake-NICo loop.
- The [README](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/README.md)
  has the install steps, the Secret layout, and the full worked examples.
- [Troubleshooting](troubleshooting.md) handles symptom lookup beyond the stall
  table above.
- The [NICo documentation](https://docs.nvidia.com/infra-controller/) describes
  the platform itself.
