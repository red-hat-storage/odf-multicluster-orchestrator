# DR Multicluster Orchestrator

- [Overview](#overview)
- [Supported Storage Vendors](#supported-storage-vendors)
- [Custom Resources](#custom-resources)
- [Contributing](#contributing)
- [License](#license)

## Overview

DR Multicluster Orchestrator is a combination of Kubernetes Operator and
addons that work together to orchestrate storage systems spread across
multiple OpenShift clusters for disaster recovery. It leverages Red Hat Advanced
Cluster Management for Kubernetes as its control plane and also uses its
addon framework.

It runs on the ACM hub cluster and prepares managed clusters for
[Ramen](https://github.com/RamenDR/ramen)-based disaster recovery (DR):

* **[S3Configuration](api/v1alpha1/s3configuration_types.go)** (any
  storage): registers the S3 store used for DR metadata as an S3 profile
  in the Ramen hub configuration and creates the Ramen DRCluster for each
  listed managed cluster.
* **[MirrorPeer](api/v1alpha1/mirrorpeer_types.go)** (natively integrated
  storage vendors only): pairs two managed clusters and configures storage
  replication between them, for Regional DR (asynchronous) or Metro DR
  (synchronous).

The single `odfx` binary has three sub-commands:

| Sub-command | Runs on | Purpose |
| --- | --- | --- |
| `manager` | Hub | The operator and its controllers |
| `addons` | Managed clusters | Token-exchange addon agent: exchanges storage peering and onboarding information between clusters |
| `s3config-addon` | Managed clusters | S3Configuration addon agent: watches the ObjectBucketClaims created for an S3Configuration and syncs their bucket credentials back to the hub |

**Requirements**

* [Open Cluster Management](https://github.com/open-cluster-management-io/) / Red Hat Advanced Cluster Management on the hub cluster
* Storage on the managed clusters: a [natively integrated vendor](#natively-integrated-vendors-mirrorpeer) to use MirrorPeer, or any storage plus an S3 store to use [S3Configuration only](#other-third-party-storage-s3configuration-only)
* [Ramen](https://github.com/RamenDR/ramen) hub operator (`ramen-hub-operator`), installed as an OLM dependency
* [OCS TLS Profiles operator](https://github.com/red-hat-storage/ocs-tls-profiles) (`ocs-tls-profiles`), installed as an OLM dependency

## Supported Storage Vendors

### Natively integrated vendors (MirrorPeer)

A `MirrorPeer` selects its storage vendor with `spec.storageVendor`. The
field defaults to `odf` and cannot be changed after creation. The
MirrorPeer controller delegates vendor-specific work to a pluggable
storage vendor implementation ([`pkg/storagevendor`](pkg/storagevendor)).

| Vendor | `spec.storageVendor` | What the orchestrator does |
| --- | --- | --- |
| Data Foundation | `odf` (default) | Async (Regional DR): exchanges peering information between the clusters and sets up mirroring. Sync (Metro DR): S3 credentials are handled through the S3Configuration addon. Implementation: [`pkg/storagevendor/odf`](pkg/storagevendor/odf). |
| IBM Storage Scale | `ibmstoragescale` | Installs the SourceManifest/AppliedManifest CRDs and RBAC on both clusters, copies the vendor's SourceManifests from each cluster to its peer as AppliedManifests, and reports their status on the MirrorPeer. Implementation: [`pkg/storagevendor/ibmstoragescale`](pkg/storagevendor/ibmstoragescale). |

Each managed cluster advertises its storage vendor information to the hub
through a ClusterClaim.

### Other third-party storage (S3Configuration only)

Storage that is not natively integrated does not use a MirrorPeer; the
vendor configures its own replication. Create an `S3Configuration`
(typically with `spec.externalS3`) listing the managed clusters, and the
orchestrator adds the S3 profile to the Ramen hub configuration and
creates the DRClusters, so the clusters can be used in a Ramen DRPolicy.


## Custom Resources

All resources are in the `multicluster.odf.openshift.io/v1alpha1` API group.
Examples are in [`config/samples`](config/samples).

| Kind | Scope | Description |
| --- | --- | --- |
| [`S3Configuration`](api/v1alpha1/s3configuration_types.go) | Cluster | S3 store used for DR metadata, either internal (an ObjectBucketClaim on a provider cluster) or external (a Secret). Adds the S3 profile to the Ramen hub configuration (`ramen-hub-operator-config`) and creates the DRClusters for `spec.managedClusters`. Does not require a MirrorPeer. |
| [`MirrorPeer`](api/v1alpha1/mirrorpeer_types.go) | Cluster | Pairs two managed clusters (async or sync) and configures storage replication for a [natively integrated vendor](#supported-storage-vendors). |
| [`ProtectedApplicationView`](api/v1alpha1/protectedapplicationview_types.go) | Namespaced | Read-only, aggregated view of a protected application, created by the operator for each DRPlacementControl. |
| [`SourceManifest`](api/v1alpha1/sourcemanifest_types.go) | Namespaced | Created by a storage vendor on the source cluster to list resources that must exist on the peer cluster. |
| [`AppliedManifest`](api/v1alpha1/appliedmanifest_types.go) | Namespaced | Created by the orchestrator on the peer cluster from a SourceManifest and reconciled by the storage vendor. |

## Contributing

Contributions are welcome. See the [development guide](docs/development-guide.md)
for repository layout, build, test, and pre-PR checks.

* **Reporting issues:** open a [GitHub issue](https://github.com/red-hat-storage/odf-multicluster-orchestrator/issues).
* **Pull requests:** include tests where applicable and sign off your commits
  (`git commit -s`).

## License

Licensed under the [Apache License 2.0](LICENSE).
