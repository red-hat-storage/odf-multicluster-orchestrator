# Development Guide

- [Repository layout](#repository-layout)
- [Build](#build)
- [Test](#test)
- [Images](#images)
- [Before opening a pull request](#before-opening-a-pull-request)

Run `make help` to list all targets.

## Repository layout

| Path | Contents |
| --- | --- |
| `api/` | API types for the `multicluster.odf.openshift.io/v1alpha1` group |
| `cmd/` | Entry points for the `odfx` binary (`manager`, `addons`, `s3config-addon`) |
| `internal/controller/` | Hub controllers (MirrorPeer, S3Configuration, DRPolicy, DRPlacementControl, ProtectedApplicationView, ...) |
| `addons/` | Managed-cluster addon agents (`tokenexchange`, `s3config`) |
| `pkg/storagevendor/` | Pluggable storage vendor implementations (`odf`, `ibmstoragescale`) |
| `config/` | Kustomize manifests (CRDs, RBAC, manager, console, samples) used to build the bundle |
| `bundle/` | Generated OLM bundle |
| `tests/integration/` | envtest-based integration tests |
| `docs/` | Guides; `docs/design/` holds design documents |

## Build

```sh
make build   # generate code and manifests, run fmt/vet/golangci-lint/kube-linter, build bin/manager
```

To run the hub manager locally against the cluster in your current
kubeconfig:

```sh
go run ./cmd/ manager
```

After changing API types or kubebuilder markers, regenerate:

```sh
make manifests generate
```

## Test

```sh
make unit-test   # go test ./... with the "unit" build tag
make test        # integration tests in tests/integration with the "integration" tag, using envtest
```

`make test` downloads the envtest binaries for the Kubernetes version that
matches the `k8s.io/api` dependency.

## Images

Image names come from `IMAGE_REGISTRY`, `REGISTRY_NAMESPACE`, `IMAGE_TAG` and
the container tool from `BUILD_TOOL` (default `docker`); see
`hack/make/vars.mk` for all variables.

```sh
make operator-build operator-push    # operator image
make bundle bundle-build bundle-push # OLM bundle (VERSION, CHANNELS, DEFAULT_CHANNEL)
make catalog-build catalog-push      # catalog with BUNDLE_IMGS (operator + Ramen hub bundle)
```

`make catalog-build` accepts `CATALOG_BASE_IMG` to add the bundles to an
existing catalog, which is the easiest way to include the remaining
dependencies (for example OCS TLS Profiles). To install the result, see
[Installation](installation.md#install-from-your-own-catalog) or the
[Quick Start](quick-start.md#use-your-own-build).

## Before opening a pull request

```sh
make ensure-clean-workdir   # go mod tidy, regenerate manifests and code; the diff must be empty
make unit-test
```

Commits must be signed off (`git commit -s`).
