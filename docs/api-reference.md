# API Reference

The following sections document every field of the five CRDs in
`infrastructure.cluster.x-k8s.io/v1alpha1`, one section per kind. Read
[Architecture](architecture.md) for why these fields exist and how they interact.
Read [Getting Started](getting-started.md) for how to use them.

The field descriptions mirror the Go doc comments in `api/v1alpha1/`. If they
ever drift, the Go source is authoritative.

## NicoIdentity

`NicoIdentity` is a namespaced API that names NICo credentials, checks them, and
can supply them to `NicoCluster` resources. Standard CAPNICo installations
include its CRD. The NicoIdentity controller periodically checks
the Secret each Identity names and records the result in status, reconciling
every Identity in the manager's scope the same way it reconciles NicoClusters.
Creating an Identity enrolls its Secret, and deleting the Identity stops the
checks. Status stays absent until a check completes, and Identities outside the
manager's scope are not checked. An Identity that leaves the scope keeps its
last published status, which then ages. Absence is not success.

The Identity describes credential health independently of tenant clusters. A
`NicoCluster` can also take its credentials from an Identity, through
`identityRef` with `kind: NicoIdentity`, as described in
[credentials through a NicoIdentity](#credentials-through-a-nicoidentity). The
Identity's status still never selects or blocks those credentials, and an
Identity does not protect its Secret from deletion. A cluster that names an
Identity does depend on the Identity itself, so the cluster and its machines
wait while the Identity is missing. To observe a Secret that a `NicoCluster`
names directly, create an Identity that names it in the same namespace.

### Spec

The required spec contains one reference. Connection and authentication settings
remain in the Secret.

| Field | Type | Meaning |
|---|---|---|
| `credentialsRef.name` | string, required | Name of a Secret in the Identity's namespace. Uses Kubernetes Secret-name syntax, with a maximum of 253 characters. You can change this reference, which changes the credentials of every `NicoCluster` that names the Identity. |

Admission validates the reference's shape, not whether the Secret exists or
contains usable credentials. The API has no cross-namespace reference field.

### Enabling the Observation

No flag is needed. The manager checks every Identity in its cache scope, as it
does NicoClusters: all namespaces, or only the namespace given by `--namespace`.
With `--watch-filter`, it checks only Identities whose
`cluster.x-k8s.io/watch-filter` label has that value. Changing or removing the
label stops the checks, and the last published status remains and ages. With
the chart's `rbac.namespaced=true`, set `--namespace` to the release namespace,
as NicoCluster and NicoMachine already require.

| Flag | Default | Meaning |
|---|---|---|
| `--provider-identity-validation-timeout` | `30s` | Maximum duration of one check, from token acquisition through the NICo read. Must be positive. |

The manager requires the NicoIdentity CRD, like the other CAPNICo CRDs, and
fails to start without it. The chart and the release bundle install it. If you
install CRDs separately (`crd.enabled=false`), apply the NicoIdentity CRD before
upgrading the manager.

To observe the provider-level credentials, create an Identity that names the
default Secret in its namespace, for example from the sample below. `Ready`
describes only the Secret the Identity names, which need not be the provider's
default.

A check runs when the Identity is created, when its spec or labels change, and
when the manager starts. Another runs four to five minutes after each completed
check, including failed ones, at the time that check publishes in
`nextCheckTime`. The interval is fixed, and each Identity gets a stable offset
within the last minute, so Identities do not all recheck at once. Creating,
changing or deleting a Secret triggers a check of the Identities in its
namespace that name it within seconds, so a check can come before
`nextCheckTime`, and the scheduled check still runs if that event is missed.
Checks run one at a time, so during a NICo outage, when each check can take the
full timeout, a round over many Identities takes proportionally longer. With
more Identities than the five-minute grace divided by the timeout, about ten at
the default `30s`, the last checks of a round can start more than five minutes
after their `nextCheckTime`, and readers see those Identities as overdue while
the manager is still running. Each check
acquires a new OAuth token, or uses the static token, and calls NICo's
current-tenant endpoint. That endpoint creates the organization's Tenant record
if none exists. Enabling the observation before any cluster exists can therefore
create the record that the first cluster would otherwise create.

### Status

The `/status` subresource holds the following observation fields. Only the
controller writes them.

| Field | Type | Meaning |
|---|---|---|
| `conditions` | list, up to 32 items | Standard Kubernetes conditions, keyed by `type`. `Ready` records the latest completed validation result. |
| `lastCheckedTime` | timestamp | Completion time of the reported attempt, including failures. Absent before a completed attempt. |
| `nextCheckTime` | timestamp | When the controller next checks the Identity on its own schedule: four to five minutes after `lastCheckedTime`. A change to the Identity or its Secret can start a check sooner. Absent before a completed attempt. |

For `Ready`, `True` means the completed credential check passed the NICo
current-tenant lookup baseline. `False` means a known configuration, credential,
or permission failure; `Unknown` means the result is inconclusive. This baseline
does not establish all provisioning permissions, capacity, or the intended
principal. Reasons can be extended; messages are diagnostic text for people.

| Ready | Reason | Meaning |
|---|---|---|
| `True` | `ValidationSucceeded` | Authentication and the current-tenant lookup succeeded. The message says so if TLS certificate verification is disabled. |
| `False` | `CredentialsNotFound` | The referenced Secret does not exist. |
| `False` | `InvalidConfiguration` | The Secret lacks required keys or has invalid values. |
| `False` | `AuthenticationFailed` | The token issuer answered with HTTP 400 or 401, or NICo rejected the access token. The message says the issuer "rejected the client credentials" for a 401 or a 400 with the `invalid_client` error code, and "rejected the token request" for any other 400, for example for a scope the client is not granted. |
| `False` | `AccessDenied` | NICo forbade the current-tenant lookup. |
| `Unknown` | `SecretReadFailed` | The controller could not read the Secret, for example because of RBAC. |
| `Unknown` | `ValidationFailed` | The check timed out, could not connect, failed TLS verification, or got a response that does not establish credential health, such as a server error, rate limit, or HTTP 403 or 404 from the token issuer. |

The controller classifies token issuer answers by HTTP status, so it does not
depend on the issuer sending an OAuth 2.0 error code. The message names the
status, for example "Token issuer rejected the client credentials with HTTP
401." It never includes the issuer's response body. Some issuers also answer a
request to an unknown path with HTTP 401, so for `AuthenticationFailed` from the
token issuer, check `tokenURL` as well as `clientID` and `clientSecret`.

Readers select `Ready` by type and compare its `observedGeneration` with
`metadata.generation`. The controller writes `Ready` in one request and
`lastCheckedTime` with `nextCheckTime` in the next, so for a moment after a
check the times can still show the previous one. Missing or outdated
observations do not establish current health. Condition `lastTransitionTime`
records a change in truth value, not the last check. Additional conditions must
not change those existing meanings.

Readers judge freshness by the controller's own schedule. The reported result is
overdue once the current time is more than five minutes past `nextCheckTime`.
Trust `nextCheckTime` only when it is later than `lastCheckedTime`: a controller
from before this field, for example after a rollback that keeps the current
CRD, advances `lastCheckedTime` and leaves an older `nextCheckTime` in place.
When `nextCheckTime` is absent or not later, the result is overdue once
`lastCheckedTime` is more than ten minutes old, the five-minute interval plus
the grace.

`nextCheckTime` is not a credential expiry. It says when CAPNICo plans to look
again, not when the credentials stop working. It comes from the manager's
clock, and readers compare it with their own. A reader clock ahead of the
manager's uses up part of the five-minute grace. A reader clock behind it, or a
manager clock that runs ahead, delays the overdue verdict for a stopped manager
by the difference.

The `kubectl get nicoidentities` columns show Ready, LastChecked, and Age, and
`-o wide` adds NextCheck. A stopped manager cannot mark its last result stale,
and `kubectl wait --for=condition=Ready` does not check age, so compare
NextCheck with the current time. For example, list every Identity with its
NextCheck, then with the soonest first:

```shell
kubectl get nicoidentities -A -o wide
kubectl get nicoidentities -A -o wide --sort-by=.status.nextCheckTime
```

A failed check updates status only; it raises no Event or alert. Deleting an
Identity does not delete its Secret or any NICo resource. It does stop the
reconciliation of every cluster that names it, and of their machines, until the
Identity is back. Refer to
[credentials through a NicoIdentity](#credentials-through-a-nicoidentity).

Use the desired-only
[`NicoIdentity sample`](../config/samples/infrastructure_v1alpha1_nicoidentity.yaml)
in the namespace containing the credentials Secret. Installation bundles do not
create an Identity or credential Secret. The `nicoidentity-viewer-role` helper
grants Identity reads without Secret access or permission to write spec/status.
The `nicoidentity-editor-role` and `nicoidentity-admin-role` helpers also grant
Identity writes. A holder can change an Identity's `credentialsRef`, and with
it the credentials of every `NicoCluster` that names the Identity.

## NicoCluster

`NicoCluster` is namespaced and uses the short name `nicoc`. Its `kubectl get`
output prints the Available, Synced, Provisioned, Site, and Age columns.

### Spec

The spec carries four fields, and only the site is required.

| Field | Type | Meaning |
|---|---|---|
| `siteID` | string, required | The site where this provider creates and looks up instances. |
| `identityRef` | object, optional | Names the cluster's NICo credentials, in the cluster's namespace. `name` alone, or with `kind: Secret`, names the Secret that holds the NICo endpoint and the authentication settings. `kind: NicoIdentity` names a `NicoIdentity`, and the cluster uses the Secret its `credentialsRef` names. `kind` requires `name`. An unset value or an empty `name` falls back to the provider-level credentials Secret in the manager's namespace. |
| `powerControlIdentityRef` | object, optional | Points to a Secret in the cluster namespace with provider credentials for NICo Machine power control. An unset value uses the regular `identityRef` credential. |
| `failureDomainLabelKey` | string, optional, 1 to 255 characters | The NICo Machine label key that carries the failure-domain name. The provider reads it to publish `status.failureDomains` and sends it as the machine label selector key when placing an instance. An unset value disables failure-domain support for this cluster, so no domains are published, and a Machine that requests one fails rather than being placed anywhere. Sites that follow the NICo convention use `failure_domain`. |

### Credentials Through a NicoIdentity

With `identityRef.kind: NicoIdentity`, cluster reconciliation, machine
reconciliation, and machine deletion read that `NicoIdentity` in the cluster's
namespace and use the Secret its `credentialsRef` names, in the same namespace.
The Identity's status is ignored: an Identity that has never been checked, or
whose `Ready` is `False`, still supplies credentials. In cluster and machine
reconciliation, a missing Identity sets the reason `WaitingForNicoIdentity`,
and a missing Secret sets `WaitingForIdentitySecret`. Machine deletion keeps the
finalizer and retries with exponential backoff until both exist. Its `Deleting`
condition keeps the reason `Deleting`, so only the manager log names the
missing object. None of these paths falls back to a Secret with the Identity's
name or to the provider-level Secret.

Creating, deleting, or changing an Identity's `credentialsRef`, and changing,
deleting, or recreating its Secret, reach the clusters that name the Identity,
and their machines, right away. The Identity controller's status updates do
not. With `--watch-filter`, the NicoCluster and NicoMachine controllers react
only to Identities and Secrets that carry the `cluster.x-k8s.io/watch-filter`
label with its value. A change to an unlabeled one reaches its clusters only on
their periodic requeue, every five to six minutes for a ready cluster. Adding
the label to a Secret requeues the clusters that use it, and their machines.
Adding the label to an Identity does not requeue its clusters by itself,
because a label change does not change the Identity's generation.

Changing a cluster's own `identityRef` reaches the cluster right away, but not
its machines: the machine controller does not watch `NicoCluster` objects, so
the machines pick up the new reference on their periodic requeue, every five to
six minutes for a ready machine.

Keep an Identity's credentials in the NICo organization that created its
clusters' instances. Machines look up their instances with the current
credentials. Pointing the Identity at another organization's Secret, or
changing its Secret's `orgID`, while its clusters have machines can orphan
instances. Deleting a machine can then find no instance in the new
organization, treat the machine as released, and leave the instance running in
the original organization. Delete the machines before you move a cluster to
another organization. The same applies to a Secret that a `NicoCluster` names
directly.

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: NicoIdentity
metadata:
  name: nico-credentials
  namespace: tenant-a
spec:
  credentialsRef:
    name: nico-credentials
---
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: NicoCluster
metadata:
  name: tenant-a
  namespace: tenant-a
spec:
  siteID: <site-id>
  identityRef:
    kind: NicoIdentity
    name: nico-credentials
```

To move a cluster from a Secret reference to an Identity:

1. Upgrade the CRDs and every CAPNICo manager first. An older manager reads
   `identityRef.name` as a Secret name.
2. Create a `NicoIdentity` in the cluster's namespace whose `credentialsRef`
   names the Secret the cluster already uses.
3. Set `identityRef` to `kind: NicoIdentity` and the Identity's name. The
   cluster keeps the same Secret, so it keeps the same NICo account and
   instances.

Before downgrading to a release without `identityRef.kind`, set every
`NicoCluster` and `NicoClusterTemplate` back to a Secret reference. Set
`kind: Secret` with the Secret's name, or remove `kind`. A JSON merge patch
that changes only `name` keeps `kind: NicoIdentity`, so the cluster would then
wait for an Identity with the Secret's name. The following patch sets both
fields:

```sh
kubectl patch nicocluster <name> -n <namespace> --type=merge \
  -p '{"spec":{"identityRef":{"kind":"Secret","name":"<secret-name>"}}}'
```

Then check that no cluster or template still names an Identity:

```sh
kubectl get nicoclusters -A -o jsonpath='{range .items[?(@.spec.identityRef.kind=="NicoIdentity")]}{.metadata.namespace}/{.metadata.name}{"\n"}{end}'
kubectl get nicoclustertemplates -A -o jsonpath='{range .items[?(@.spec.template.spec.identityRef.kind=="NicoIdentity")]}{.metadata.namespace}/{.metadata.name}{"\n"}{end}'
```

An older CRD drops `kind` when it reads a stored object, so an older manager
would treat the Identity's name as a Secret name and could use a different
Secret with that name. Naming the Identity after its Secret, as in the example,
makes that case harmless. Any write by the older release, including a status
update, stores the reference without `kind`, and upgrading again does not
restore it. After that upgrade, set `kind: NicoIdentity` on each cluster that
should use an Identity.

Deleting an Identity that a cluster uses stops that cluster's reconciliation,
including releasing machine instances, until the Identity is back, as deleting
its Secret does. Delete clusters before their namespace.

### Status

The status reports whether the provider can reach NICo and which placement
domains the cluster's site exposes.

| Field | Type | Meaning |
|---|---|---|
| `initialization.provisioned` | bool | True after the provider validates NICo access for this cluster. |
| `conditions` | list, up to 32 items | The current cluster state. Refer to [Condition Types and Reasons](#condition-types-and-reasons) below. |
| `ready` | bool | True after the provider can reach NICo and resolve tenant context for this cluster. |
| `failureDomains` | list, 1 to 100 items | The placement domains NICo exposes for this cluster's site. |

For a minimal manifest, refer to
[`infrastructure_v1alpha1_nicocluster.yaml`](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/config/samples/infrastructure_v1alpha1_nicocluster.yaml).

## NicoClusterTemplate

<Note>
`NicoClusterTemplate` is scaffolded but not consumed. The type exists and
generates a CRD. Nothing in this repository consumes it yet. There is no
ClusterClass or topology handling, and no example references it. Do not treat
it as a supported templating path.
</Note>

`NicoClusterTemplate` is namespaced and uses the short name `nicoct`. It has no
status subresource and no controller.

### Spec

The spec wraps the `NicoCluster` spec in a template.

| Field | Type | Meaning |
|---|---|---|
| `template.metadata` | object | Standard object metadata for the cluster the template would produce. |
| `template.spec` | object | The same fields as `NicoCluster.spec` above. |

For a minimal manifest, refer to
[`infrastructure_v1alpha1_nicoclustertemplate.yaml`](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/config/samples/infrastructure_v1alpha1_nicoclustertemplate.yaml).

## NicoMachine

`NicoMachine` is namespaced and uses the short name `nicom`. Its `kubectl get`
output prints the Available, Synced, Provisioned, Instance, and Age columns.

### Immutability

After the controller assigns `spec.providerID`, the entire spec is immutable,
and CEL validation rules reject any edit to it. Metadata and status updates
remain allowed. Replace the machine to change its configuration after
provisioning. Refer to
[machine reconciliation](architecture.md#machine-reconciliation) for why.

### Spec

The spec describes one NICo instance, from its placement to its boot script.

`NicoCluster` supplies the site and identity settings unless you set `siteID`
on the machine. Setting it selects all four machine settings below, without
reading a `NicoCluster` or inheriting any of its fields. The other three
overrides require `siteID`. These fields are also available in
`NicoMachineTemplate.spec.template.spec`. A machine's `identityRef` names a
Secret only; to use a `NicoIdentity`, leave `siteID` unset and set the
reference on the `NicoCluster`.

| Field | Type | Meaning |
|---|---|---|
| `siteID` | string, optional, at least 1 character | Selects machine overrides and specifies the site used to create and look up instances. |
| `identityRef` | object, optional | Names the NICo credentials Secret in the machine namespace. Requires `siteID`. When unset, uses the provider-level credentials Secret. |
| `powerControlIdentityRef` | object, optional | Names the power-control credentials Secret in the machine namespace. Requires `siteID`. When unset, uses the ordinary NICo identity. |
| `failureDomainLabelKey` | string, optional, 1 to 255 characters | The NICo Machine label key used for placement. Requires `siteID`. When unset, a Machine requesting a failure domain cannot be placed. This field does not publish cluster failure domains. |
| `vpcID` | string, required | The VPC where this provider creates the instance. |
| `instanceTypeID` | string | The instance type ID to provision. Set exactly one of `instanceTypeID` and `machineID`. |
| `machineID` | string | The machine ID for targeted instance creation. Set exactly one of `instanceTypeID` and `machineID`. |
| `interfaces` | list, optional, 1 or more items | Interface attachment requests. Use subnet-based attachments for Ethernet network virtualization, and VPC-prefix-based attachments for next-generation networking. Each entry sets exactly one of `subnetID` or `vpcPrefixID`. The `ipAddress` field is only valid with `vpcPrefixID`, and its least-significant host bit must be `1`. Set exactly one of `interfaces` and `autoNetwork`. |
| `autoNetwork` | boolean, optional | Lets NICo attach the instance to its VPC itself, with no interface requests. NICo requires it for hosts without a managed DPU, which only a Flat VPC can hold. The machine address then comes from the primary interface of the NICo machine. Set exactly one of `interfaces` and `autoNetwork`. |
| `infinibandInterfaces` | list | One or more InfiniBand Partitions to attach. This field is mutually exclusive with `infinibandPartitionID`. |
| `infinibandPartitionID` | string | Attaches this partition to every active InfiniBand device the instance type exposes. Use it instead of `infinibandInterfaces` when every device should share one partition. It requires `instanceTypeID`. |
| `nvLinkInterfaces` | list | One or more NVLink Logical Partitions to attach. This field is mutually exclusive with `nvLinkLogicalPartitionID`. |
| `nvLinkLogicalPartitionID` | string | Attaches this logical partition to every active NVLink device the instance type exposes. Use it instead of `nvLinkInterfaces` when every device should share one partition. It requires `instanceTypeID`. |
| `sshKeyGroupIDs` | list | The allowed SSH key group IDs for Serial-over-LAN access. |
| `dpuExtensionServiceDeployments` | list, optional, 1 or more items | Deploys existing data processing unit (DPU) extension service versions when creating the instance. Each entry requires a nonempty `dpuExtensionServiceID` and `version`. |
| `ipxeScript` | string | The iPXE script used to boot this instance. This field is mutually exclusive with `operatingSystemID`. |
| `operatingSystemID` | string | The ID of a registered NICo operating system used to boot this instance. This field is mutually exclusive with `ipxeScript`. |
| `phoneHomeEnabled` | bool | Requests that NICo keep the instance in `Provisioning` until cloud-init's phone-home callback arrives. When unset, NICo uses the operating system's setting, and iPXE machines use `--default-phone-home-enabled`. |
| `cloudInitInjectHostname` | bool | Prepends hostname directives to the bootstrap cloud-config. |
| `labels` | map | Labels applied to the instance. |
| `allowUnhealthyMachine` | bool | Allows targeted instance creation on a machine in Error status. |
| `providerID` | string | Set by the controller to `nico://<instance-id>` after the NICo instance is created. |

To deploy existing DPU extension service versions, configure your machine template as follows.
NICo validates the referenced services and versions. Omitting the field preserves the NICo default behavior.
To change deployments after provisioning, create a new template and update your control plane or machine deployment to replace the machines.

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: NicoMachineTemplate
metadata:
  name: workers-with-dpu-services
spec:
  template:
    spec:
      vpcID: "<vpc-id>"
      instanceTypeID: "<instance-type-id>"
      interfaces:
        - subnetID: "<subnet-id>"
      dpuExtensionServiceDeployments:
        - dpuExtensionServiceID: "<service-id>"
          version: "<version>"
```

The following flag sets the phone-home default for iPXE machines that do not set
`phoneHomeEnabled`. Machines with `operatingSystemID` use the operating system's
setting instead. Changing the flag affects only instances created afterward.

| Flag | Default | Meaning |
|---|---|---|
| `--default-phone-home-enabled` | `false` | Enables phone-home for iPXE machines. When `false`, NICo leaves phone-home off. |

Phone-home fires at the end of cloud-init, so `Ready` means cloud-init finished,
not that kubeadm succeeded. NICo adds the callback to the user data, which must
be `#cloud-config` YAML.

For example, this template supplies NICo settings independently of the
provider named by `Cluster.spec.infrastructureRef`.

```yaml
apiVersion: infrastructure.cluster.x-k8s.io/v1alpha1
kind: NicoMachineTemplate
metadata:
  name: nico-workers
spec:
  template:
    spec:
      siteID: site-1
      identityRef:
        name: nico-creds
      vpcID: vpc-1
      instanceTypeID: type-1
      interfaces:
      - subnetID: subnet-1
```

### Status

The status records what the provider observed about the backing instance.

| Field | Type | Meaning |
|---|---|---|
| `initialization.provisioned` | bool | True after CAPNICo creates the backing instance. |
| `conditions` | list, up to 32 items | The current machine state. Refer to [Condition Types and Reasons](#condition-types-and-reasons) below. |
| `ready` | bool | True after the backing instance reaches Ready. |
| `instanceID` | string | The instance identifier backing this machine. |
| `machineID` | string | The NICo machine ID for this machine. |
| `reboot` | object, optional | Records the latest annotation-driven reboot. It contains `annotation`, the accepted `annotationValue`, `mode`, `phase`, `startedAt`, optional `deadline`, `bootID`, `completedAt`, and the final `path` and `message`. |
| `siteID`, `siteName` | string | The observed site for this machine. |
| `vpcID`, `vpcName` | string | The observed VPC for this machine. |
| `tpmEkPubHash` | string | The TPM EK public hash for this machine. |
| `addresses` | list | The addresses observed on the backing instance. |
| `failureDomain` | object | The failure domains of this machine. It holds `observed`, the domain NICo reports the backing instance was placed in, and `attempted`, the domain the latest instance create requested. Compare `attempted` to `Machine.spec.failureDomain` to tell whether a placement failure refers to the current domain. |

For a minimal manifest, refer to
[`infrastructure_v1alpha1_nicomachine.yaml`](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/config/samples/infrastructure_v1alpha1_nicomachine.yaml).

### Upgrading the Failure Domain Status

Earlier releases store `status.failureDomain` as a string. This release stores
it as an object with `observed` and `attempted` fields. The new manager cannot
read a `NicoMachine` that still holds the string, so it cannot reconcile that
machine. Clear the stored value before you upgrade:

1. Stop the CAPNICo manager. A running older manager writes the string back.

   ```sh
   kubectl scale deployment <manager-deployment> -n <manager-namespace> --replicas=0
   ```

2. Wait for the manager pods to terminate. A terminating pod keeps
   reconciling until it exits, so it can still write the string back.

   ```sh
   kubectl wait --for=delete pod -l control-plane=controller-manager \
     -n <manager-namespace> --timeout=120s
   ```

3. Clear `status.failureDomain` on every `NicoMachine`.

   ```sh
   kubectl patch nicomachine <name> -n <namespace> --subresource=status --type=merge \
     -p '{"status":{"failureDomain":null}}'
   ```

4. Check that no `NicoMachine` still holds a value.

   ```sh
   kubectl get nicomachines -A -o jsonpath='{range .items[?(@.status.failureDomain)]}{.metadata.namespace}/{.metadata.name}{"\n"}{end}'
   ```

5. Upgrade the CRDs and the manager, and start the manager.

The manager repopulates `observed` on the first reconcile that reads the
assigned NICo machine successfully. It sets `attempted` on the next instance
create, so it stays empty for machines that already have an instance. Read
`status.failureDomain.observed` where you read `status.failureDomain` before.

Before you downgrade to a release without the object, repeat steps 1 through 4.
An older manager cannot read the object form.

## NicoMachineTemplate

`NicoMachineTemplate` is namespaced and uses the short name `nicomt`. It has no
status subresource and no controller. Both `KubeadmControlPlane` and
`MachineDeployment` consume it.

### Immutability

This kind is stricter than `NicoMachine`. A validating webhook freezes the
entire `spec.template.spec` on every update from creation onward, rather than
gating on `providerID` the way `NicoMachine.spec` does. The webhook allows spec
changes only in Cluster API topology dry-run requests, which never persist. It
also rejects a non-empty `spec.template.spec.providerID`. To change machine
infrastructure, create a new `NicoMachineTemplate` and repoint the
`KubeadmControlPlane` or `MachineDeployment`. Cluster API then performs a
replacement rollout.

### Spec

The spec wraps the `NicoMachine` spec in a template.

| Field | Type | Meaning |
|---|---|---|
| `template.metadata` | object | Standard object metadata for the machine the template would produce. |
| `template.spec` | object | The same fields as `NicoMachine.spec` above. |

For a minimal manifest, refer to
[`infrastructure_v1alpha1_nicomachinetemplate.yaml`](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/config/samples/infrastructure_v1alpha1_nicomachinetemplate.yaml).

## Condition Types and Reasons

The cluster and machine reconcilers publish four condition types. `NicoIdentity` reports its own `Ready` condition, described in [NicoIdentity](#nicoidentity).

| Type | Meaning |
|---|---|
| `NicoReady` | Whether NICo is ready for use by the cluster. |
| `Synced` | Whether the desired infrastructure was reconciled. |
| `MachineProvisioned` | Whether the backing instance for a machine is provisioned. |
| `FailureDomainDrifted` | Whether the machine NICo assigned is still in the failure domain the owner `Machine` requested. CAPNICo reports drift as its own condition rather than folding it into `Synced`. Drift discovered after a correct placement therefore does not mark a running machine unavailable. |

The following table lists every reason, grouped by theme. A "Yes" in the stall
table column means the reason also appears in
[Getting Started](getting-started.md#7-when-it-stalls), which tells you what to
do about it. [Troubleshooting](troubleshooting.md) covers the rest.

| Reason | In stall table | Meaning |
|---|---|---|
| `Unknown` | | The condition has not been reported yet. |
| `Deleting` | | The resource is being deleted. |
| `WaitingForIdentitySecret` | Yes | The configured identity Secret is not available yet. |
| `WaitingForNicoIdentity` | Yes | The `NicoIdentity` named by `identityRef` is not available yet. |
| `IdentityConfigurationFailed` | | The identity configuration is invalid. |
| `TenantResolutionFailed` | Yes | NICo tenant resolution failed. |
| `TLSVerifyFailed` | Yes | The NICo API connection failed TLS certificate verification. |
| `EndpointUnreachable` | Yes | The NICo API request encountered a network failure before receiving an HTTP response. |
| `InfrastructureReady` | | The infrastructure resource is ready. |
| `Synced`, `NotSynced`, `SyncUnknown` | | The desired infrastructure was reconciled, was not reconciled, or its reconciliation state is unknown. |
| `WaitingForClusterInfrastructure` | | The owning cluster's infrastructure is not ready yet. |
| `WaitingForBootstrapData` | Yes | Bootstrap data is not available yet. |
| `BootstrapDataInvalid` | | Bootstrap data could not be used. |
| `InstanceCreateRequestInvalid` | | The NICo instance create request is invalid. Either CAPNICo could not build it, or NICo rejected it with HTTP 400. |
| `AvailabilityCheckFailed` | | The instance type availability check failed. |
| `InstanceTypeNotFound` | Yes | The configured instance type does not exist. |
| `InstanceTypeUnavailable` | Yes | The configured instance type has no available capacity. |
| `InstanceCreateFailed` | Yes | NICo instance creation failed. |
| `InstanceMissing` | | The backing NICo instance could not be found. |
| `InstanceNotReady` | Yes | The backing NICo instance is not ready yet. |
| `InstanceReady` | | The backing NICo instance is ready. |
| `InstanceNotFound` | | The requested import instance is not available in NICo. |
| `InstanceAlreadyClaimed` | | Another `NicoMachine` already references the backing instance. |
| `WaitingForNicoMachinesDeletion` | | The cluster is waiting for all `NicoMachine` objects in its namespace to finish deleting. |
| `ControlPlanePriorityDeferred` | Yes | A worker's instance create is held back so a control-plane machine waiting on the same instance type can claim scarce capacity first. |
| `FailureDomainUnavailable` | | The requested failure domain has no machine of the configured instance type free to place on. |
| `FailureDomainPlacementFailed` | | NICo refused placement in the requested failure domain for a reason free capacity would not resolve. |
| `FailureDomainVerificationFailed` | | The failure domain of the assigned machine could not be read back from NICo. |
| `FailureDomainDiscoveryFailed` | | NICo failure domains could not be listed. |
| `FailureDomainDrifted` | | The assigned machine's failure domain no longer matches the one requested at create. |
| `FailureDomainStable` | | The assigned machine is still in the requested failure domain, or none was requested. |

## Related Information

- [Architecture](architecture.md) explains how these fields interact, how
  credentials resolve, and how the failure-domain mechanism works.
- [Getting Started](getting-started.md) walks through using these CRDs to stand up
  a cluster.
- [Troubleshooting](troubleshooting.md) tells you what to do about a given
  condition reason.
- The [README](https://github.com/dsx-ai-factory/cluster-api-provider-nico/blob/main/README.md)
  has the installation steps and the credentials Secret.
- [`config/samples/`](https://github.com/dsx-ai-factory/cluster-api-provider-nico/tree/main/config/samples)
  holds minimal worked manifests for all five CRDs.
