# Release Process

This document describes how to cut a release of `cluster-api-provider-nico`.

## Versioning

This project follows [Semantic Versioning](https://semver.org/):

- MAJOR: incompatible API or CRD changes that require migration, for example removing a field from `NicoCluster.spec`.
- MINOR: backward-compatible features, for example new optional spec fields or new CRDs.
- PATCH: backward-compatible bug fixes.

A breaking change is any change that requires users to update YAML manifests, credentials Secrets, or `clusterctl` configuration before upgrading.

## Cutting a Release

Tags promote the `sha-<commit>` image already built on `main`. Tag only a commit on `main` whose required checks have passed.

1. Preview release notes with `make changelog`
    * requires `git-cliff`.
2. Diff `api/v1alpha1/` and `config/crd/bases/` against the previous stable tag to check for breaking changes.
    * Update `metadata.yaml` on `main` if the major or minor version is new, or if the supported Cluster API contract version changed.
    * Update the compatibility table in `README.md` if the release series or `sigs.k8s.io/cluster-api` version in `go.mod` changed on the target commit.
3. Tag and push a release candidate from the target commit on `main`:

   ```bash
   make release-rc VERSION=v0.1.0-rc.1
   ```

4. After verifying the candidate, promote it to a final release:

   ```bash
   make promote-rc VERSION=v0.1.0-rc.1
   ```

   To tag a final release directly without a candidate, run `git tag -s v<VERSION> -m "Release v<VERSION>"` and push the tag.

Pushing a tag triggers the release workflow, which promotes the image to NVCR and GHCR, publishes the Helm chart, and creates the GitHub Release with `clusterctl` artifacts.
