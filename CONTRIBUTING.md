# Contributing to cluster-api-provider-nico

## Development environment setup

**Prerequisites:**

- Go 1.27.4, the exact version CI scans with, not a minimum (refer to `go.mod`).
- Docker (for building the controller image and running e2e tests)
- [kind](https://kind.sigs.k8s.io/) on your `PATH` for `make tilt-up`, because `ctlptl` invokes it directly
- [kubectl](https://kubernetes.io/docs/tasks/tools/)

The Makefile downloads pinned `kind` and `clusterctl` binaries into `bin/` for
targets such as `make test-e2e`. Those copies are not on your `PATH`.

**Clone and build:**

```bash
git clone https://github.com/dsx-ai-factory/cluster-api-provider-nico.git
cd cluster-api-provider-nico

# Generate deepcopy methods and CRD manifests
make generate manifests

# Build the controller binary
make build
```

**Run unit tests:**

```bash
make test
```

Controller tests use file-backed Kubernetes and NICo state. See
[docs/writing-tests.md](docs/writing-tests.md), and use `make test-update` when
the expected state intentionally changes.

**Run the full local CI gate** (mirrors what runs in GitHub Actions):

```bash
make generate manifests fmt test test-e2e build
```

**Run the controller locally** (requires a running cluster with CAPI installed):

```bash
export KUBECONFIG=/path/to/management-cluster.kubeconfig
make run
```

**Explore available targets:**

```bash
make help
```

---

Thanks for your interest in contributing. Contributions typically fall into
three categories:

1. Report a bug, feature request, or documentation issue
   - File an [issue](https://github.com/dsx-ai-factory/cluster-api-provider-nico/issues/new/choose)
     describing what you encountered or what you want changed.
   - Include provider version or commit, Cluster API / Kubernetes versions, and
     relevant controller logs (with secrets redacted).
   - Maintainers follow the [issue triage workflow](docs/issue-triage.md), which
     defines priority labels, triage expectations, and fix SLAs. Report your
     impact in the form; Engineering records acceptance by assigning a priority.
2. Propose a new feature and implement it
   - Open an issue first so design and scope can be discussed.
   - Once there is agreement, follow the [code contributions](#code-contributions)
     guide below.
3. Implement a fix or feature for an existing issue
   - Comment on the issue to claim it, then follow the guide below.

## Code contributions

### Your first change

1. Read [README.md](README.md) for install and development context.
2. Find an issue labeled
   [good first issue](https://github.com/dsx-ai-factory/cluster-api-provider-nico/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22)
   or
   [help wanted](https://github.com/dsx-ai-factory/cluster-api-provider-nico/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22).
3. Comment on the issue saying you intend to work on it.
4. Fork the repository and create a branch from `main`.
5. Make your change and update or add tests.
6. Run local checks:

```bash
make generate
make manifests
make fmt
make test
make test-e2e
make build
```

The end-to-end suite shares provider, fake NICo API, and proxy setup through
`Environment`. The Makefile manages the Kind cluster. Each workload scenario
creates its own cluster through `WorkloadCluster`, which handles readiness,
machine snapshots, diagnostics, and cleanup. Workload scenarios run serially
because they share the fake backend and control plane proxy.

The bootstrap scenario verifies cluster readiness. The template upgrade
scenario creates a healthy cluster, rotates the control plane and worker
templates, and verifies node replacement and original instance cleanup.
The Kubernetes version stays unchanged during template rotation. You can
select either scenario with Ginkgo's `--focus` flag when invoking the suite.

7. Open a [pull request](https://github.com/dsx-ai-factory/cluster-api-provider-nico/compare)
   against `main`.
8. Ensure CI status checks pass, or fix failures.
9. Address review feedback. A maintainer will merge when approved.

### Pull request expectations

- Prefer small, focused PRs.
- Keep API and behavior changes explicit in the PR description.
- Do not include credentials, kubeconfigs, or other secrets in logs, examples,
  or fixtures.
- Update docs or examples when user-facing behavior changes.
- Follow the existing Go style and package layout (`controllers/`,
  `internal/nico/`, `api/`).

### Maintainer Response

Maintainers provide a first review response within 96 hours after your pull
request is ready for review. Draft pull requests are excluded until marked
ready. Refer to the [triage and response process](docs/issue-triage.md) for
ownership, fix deadlines, and inactivity handling.

### Comments

- Explain non-obvious constraints or reasons only.

### Branch naming

Use a short descriptive branch name, for example:

- `feat/machine-topology-labels`
- `fix/identity-secret-rotation`
- `docs/contributing-quickstart`

## Commit message format

This project uses [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>(<scope>): <short description>

[optional body]

[optional footer: Closes #<issue>]
```

Types: `feat`, `fix`, `docs`, `refactor`, `test`, `chore`, `ci`, `perf`

Examples:
```
feat(api): add NicoClusterTemplate status conditions
fix(controllers): handle nil identityRef on cluster delete
docs: update credential rotation guidance
chore(deps): bump golang.org/x/net to v0.55.0
```

Breaking changes must include `BREAKING CHANGE:` in the footer or `!` after the type:
```
feat!: remove deprecated v1alpha1 NicoCluster fields

BREAKING CHANGE: spec.legacyEndpoint is removed. Use spec.identityRef instead.
```

### Sign your commits (DCO)

Commits carry a `Signed-off-by:` trailer. Add one with `-s`:

```bash
git commit -s -m "fix(controller): retry instance lookup on conflict"
```

That appends a line matching the name and email in your Git configuration:

```
Signed-off-by: Jane Developer <jane@example.com>
```

The sign-off is your statement that you have the right to submit the work under
this repository's license. It is the [Developer Certificate of
Origin](https://developercertificate.org/), the same mechanism the Linux kernel
and Kubernetes use.

**Organization members are relaxed, not exempt.** The check skips a commit only
when the author is an NVIDIA organization member **and** GitHub reports the
commit as verified-signed. An unsigned commit from a member with no sign-off
still fails, reporting "Commit by organization member is not verified". Signing
your commits (`-S`) is what makes the exemption apply.

If you forget the `-s`, the simplest fix is to add it to every commit on the
branch:

```bash
git rebase --keep-base --signoff main
git push --force-with-lease
```

`--keep-base` matters: without it the rebase quietly moves your branch onto
whatever your local `main` points at, which on a fork is usually stale.

Remediation without rewriting history is also allowed, but it is not simply an
empty `-s` commit. The app looks for one exact sentence per unsigned commit,
each naming that commit's full SHA:

```
I, Jane Developer <jane@example.com>, hereby add my Signed-off-by to this commit: 3f53ada...

Signed-off-by: Jane Developer <jane@example.com>
```

The failing check prints the exact text to copy, so take it from there rather
than typing it by hand. Note the app itself advises against `--allow-empty` for
this, because an empty commit is dropped if anyone rebases the branch.

The configuration lives in [`.github/dco.yml`](.github/dco.yml).

## AI-assisted contributions

We welcome contributions written with the help of AI coding assistants (Claude,
Copilot, Cursor, and so on). When using AI assistance:

- **You are responsible** for reviewing and understanding all AI-generated code
  before submitting it. Do not submit code you cannot explain or defend in review.
- **Run the full local gate**, not just the tests: `make generate manifests fmt
  test test-e2e build`. An assistant will usually run the tests and skip
  regeneration, which is what leaves `config/crd/bases/` stale.
- **Say so in the pull request description** if a substantial part of the change
  was generated, so reviewers can calibrate how closely to read it.
- **Point your assistant at [AGENTS.md](AGENTS.md)** first. It carries the rules
  that are not inferable from the surrounding code.

Two of those rules matter most here, because this provider manages real NICo
instances: hold the `NicoMachine` finalizer while `status.instanceID` may still
refer to a live instance, and keep auth and connection state in the client
layer rather than in CR status. Getting the first wrong leaks an instance that
nothing will clean up.

## Changelog

**Do not edit `CHANGELOG.md`.** GitHub generates release notes from merged pull
requests when a release tag is pushed, and `CHANGELOG.md` points readers to
those releases.

Write pull request titles and commit subjects for a reader. Maintainers can run
`make changelog` to preview the commit history since the latest stable tag with
[git-cliff](https://git-cliff.org), configured in `cliff.toml`. The preview is
advisory; GitHub generates cumulative RC and final notes from pull request
metadata since the preceding stable release.

## Code of Conduct

This project follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Do not file public issues for security vulnerabilities. See [SECURITY.md](SECURITY.md).

## Attribution

Portions adapted from the NVIDIA PLC-OSS-Template and
https://github.com/pytorch/pytorch/blob/master/CONTRIBUTING.md.
