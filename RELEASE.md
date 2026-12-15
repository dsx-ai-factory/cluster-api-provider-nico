# Release Process

This document describes how to cut a release of `cluster-api-provider-nico`.

## Versioning

This project uses [Semantic Versioning](https://semver.org/):

- **MAJOR** — incompatible API or CRD changes that require migration (e.g. removing a field from `NicoCluster.spec`)
- **MINOR** — new backward-compatible features (e.g. new optional spec fields, new CRDs)
- **PATCH** — backward-compatible bug fixes

A **breaking change** is any change that requires users to update their YAML manifests,
credentials Secrets, or `clusterctl` configuration before upgrading.

## Release cadence

Releases are cut on demand. There is no fixed schedule.

## Registries and Publishing

Every image, from `main` or a release tag, is built, attested, verified, and
only then published, so the digest that is signed is the digest that ships. A
release is therefore the same source as `edge`, not the same image, and an RC
and its final release are not necessarily the same digest.

`main` runs one at a time, so `edge` and `latest` move in commit order. A merge
that lands while another run waits replaces the waiting run, so in a burst of
merges, a commit in the middle gets no `sha-<commit>` image. Tag a commit whose
NVCR run passed.

| Registry | Audience | Receives |
| --- | --- | --- |
| NVCR, at `NVCR_NKE_IMAGE` and `NVCR_DSX_IMAGE` | NVIDIA-internal | `main` commits as `sha-<commit>`, `edge` and `latest`, plus every tag as `<tag>` |
| `ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller` | ⚠️ see below | tagged versions only, release candidates included, as `<tag>` |
| `ghcr.io/dsx-ai-factory/cluster-api-provider-nico/charts` | ⚠️ see below | the Helm chart, as `capi-provider-nico` |

⚠️ **GHCR packages are not public yet.** This repository is `internal`, and a new
GHCR package inherits that visibility rather than taking it from the registry.
Repository visibility does not change it either — each package has to be made
public in its own settings. **Until that is done, "GHCR" here means "reachable
without an NGC login", not "reachable anonymously."** The same applies to the
existing image package.

The chart is published twice, once per registry, because a chart has to name an
image its reader can reach: the NGC copy names the DSX image, the GHCR copy names
the GHCR image. `charts/` is a convention this repository follows, not something
the registry enforces — the separation holds because the workflow pushes the
image to `<repo>/controller` and the chart to `<repo>/charts`, and it would stop
holding if either changed.

Each NGC org gets its own build, because the orgs need different keys for the
same registry, so their copies of a tag have different digests. GHCR gets the NKE
build, and only for tags. Every build also leaves an unverified `candidate-*` tag
in its NGC org.

**A release tag is never rebuilt.** The build stops if `<tag>` already exists.
**Re-run failed jobs** finishes an interrupted release; to rebuild one, delete
its tags first.

`image.yml` calls the shared `docker-build` action and `attest-image.yml` workflow
from [dsx-github-actions](https://github.com/dsx-ai-factory/dsx-github-actions).
The attestations stay in GitHub's store and name the GHCR repository, which keeps
the NGC path out of them; verification matches by digest.

## Steps to release

1. **Preview the release notes** with `make changelog` if desired. The preview
   uses [git-cliff](https://git-cliff.org), configured in `cliff.toml`, and
   includes changes since the latest stable tag. GitHub generates the published
   notes from merged pull requests since the preceding stable tag when the
   release workflow runs. RC and final release notes are therefore cumulative
   for the version. The preview is advisory and `CHANGELOG.md` is not updated.
   `git-cliff` must be installed and available on `PATH` to run the preview.

2. **Check for a breaking change, then update `metadata.yaml` if needed.**
   Diff `api/v1alpha1/` and `config/crd/bases/` against the previous stable
   tag. A field removed, renamed, or changed in meaning is breaking under
   **Versioning** above and needs a MAJOR bump. Update `metadata.yaml` if the
   major or minor version is new, or if the Cluster API contract version
   supported by this release differs from the previous one. For every release,
   also compare the contract in `metadata.yaml` and the
   `sigs.k8s.io/cluster-api` version in `go.mod` with the compatibility table
   in `README.md`. Add a row when the series is new, and split a row when a
   patch release changes the module version. Read both values from the commit
   that will be tagged, not from the tip of `main`: `make promote-rc` releases
   the commit the candidate tag points at, so do this check before tagging the
   candidate. If the table needs a change after a candidate exists, merge the
   fix and tag a new candidate from that commit instead of promoting the old
   one.

3. **Ensure the intended release commit is on `main`** and its required checks
   have passed. If step 2 required a change, commit it and merge it through a
   pull request before continuing.

4. **Tag the release** on the merge commit, after its `NVCR` run passes. Normally
   this is the promotion of a tested release candidate, as described below. To
   tag a final release directly, tag that commit by its SHA, because `main` can
   move on:
   ```bash
   git tag -s v<VERSION> -m "Release v<VERSION>" <commit-whose-NVCR-run-passed>
   git push upstream v<VERSION>
   ```

5. **The Release workflow runs**, in this order:
   - **Image (NKE)** and **Image (DSX)** each build, attest, and verify the
     tagged commit, then publish `<tag>` to their NGC org. **Image (NKE)** also
     publishes that digest to GHCR as `<tag>`.
   - **SBOM** generates an SPDX SBOM per architecture, addressing each one by
     digest, and uploads them as workflow artifacts.
   - **Chart (NGC)** packages the native `capi-provider-nico` chart with
     `manager.image.repository` pointing at the DSX image and pushes it to the
     NGC chart registry under `DSX_NGC_ORG`/`DSX_NGC_TEAM`.
   - **Chart (NKE)** packages the same native chart with the NKE image and the
     `svc-nke-ngc-imagepull` default, then pushes it to
     `oci://nvcr.io/j7sbcjl3qgta`.
   - **Chart (GHCR)** packages the chart with its image repository pointing at
     the promoted GHCR image and pushes it to
     `oci://ghcr.io/dsx-ai-factory/cluster-api-provider-nico/charts`. It fails if the
     rendered manager still names an NVCR image, because that failure would
     otherwise surface only at install time.
   - **Create GitHub Release** creates the release as a **draft**, asks GitHub
     to generate notes from merged pull requests, and attaches the promoted
     digest and the clusterctl provider artifacts `metadata.yaml` and
     `infrastructure-components.yaml`. **Publish the release** then checks both
     assets are present and publishes it. They run last so the release never
     advertises an image that has not landed yet.

     It is published in two steps because GitHub's **release immutability**
     seals a release the moment it publishes — so a release published before
     its assets upload can never receive them. Immutability is off here today,
     but it is on in `cluster-api-addon-provider-syscmp`, where a release
     shipped with no assets at all. Draft-first also fails safe: a broken run
     leaves an **unpublished draft**, not a broken public release.

     > ⚠️ **If a release run fails, check for a leftover draft** under
     > [Releases](../../releases) and delete it before re-pushing the tag.
     > Re-running the failed job also works — it finds the draft, re-uploads,
     > and publishes.

   The jobs that reach NVCR are restricted to `dsx-ai-factory/cluster-api-provider-nico`,
   and GHCR is published by the NKE build, so the workflow does nothing in a
   fork, including the GitHub Release, which depends on that build. Destinations
   and credentials come from the `nvcr` environment: the variables
   `NVCR_NKE_IMAGE`, `NVCR_DSX_IMAGE`, `DSX_NGC_ORG` and `DSX_NGC_TEAM`, and the
   secrets `NVCR_NKE_AUTH_TOKEN` and `NGC_REGISTRY_TOKEN_DSX`. A missing variable
   fails the job with a named error rather than pushing somewhere unintended.

6. **Verify**
   - GitHub Release: `https://github.com/dsx-ai-factory/cluster-api-provider-nico/releases`
   - GHCR image: `ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller:v<VERSION>`
   - GHCR chart: `helm pull oci://ghcr.io/dsx-ai-factory/cluster-api-provider-nico/charts/capi-provider-nico --version <VERSION>`
   - NVCR images: `<NVCR_NKE_IMAGE>:v<VERSION>` and `<NVCR_DSX_IMAGE>:v<VERSION>`
   - NGC chart: `ngc registry chart info <DSX_NGC_ORG>/<DSX_NGC_TEAM>/capi-provider-nico`
   - NKE chart: `helm pull oci://nvcr.io/j7sbcjl3qgta/capi-provider-nico --version <VERSION>`
   - The GHCR and NKE digests agree, because GHCR is published from the NKE
     build:

     ```bash
     make crane
     bin/crane digest ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller:v<VERSION>
     bin/crane digest <NVCR_NKE_IMAGE>:v<VERSION>
     ```

   - The image is attested:

     ```bash
     gh attestation verify oci://ghcr.io/dsx-ai-factory/cluster-api-provider-nico/controller:v<VERSION> \
       --repo dsx-ai-factory/cluster-api-provider-nico \
       --source-ref refs/tags/v<VERSION> \
       --signer-workflow dsx-ai-factory/dsx-github-actions/.github/workflows/attest-image.yml \
       --predicate-type https://slsa.dev/provenance/v1
     ```

## Release candidates

Tag and push a candidate from the commit you intend to release:

```bash
make release-rc VERSION=v0.1.0-rc.1
```

The target is a small wrapper around `git tag -s` and `git push`. It pushes to
`origin` by default; set `RELEASE_REMOTE` to use another Git remote.

A candidate takes the same path a release does: its own attested build,
published to the same registries, a public GitHub prerelease, and clusterctl
artifacts you can `clusterctl init` from. Iterate with `-rc.2` and so on. When the candidate is
good, promote it:

```bash
make promote-rc VERSION=v0.1.0-rc.1
```

This derives `v0.1.0`, tags the commit referenced by `v0.1.0-rc.1`, and pushes
the final tag, even if the candidate commit is no longer checked out. The final
tag builds that commit again, so it is the same source as the candidate, not
necessarily the same digest.

Candidate tags are kept, not deleted, so `v<VERSION>-rc.1` and `v<VERSION>` both
remain resolvable.

## Backport policy

Only critical security fixes are backported. All other fixes target `main`.

## Who can release

Any [maintainer](MAINTAINERS.md) may cut a release.
