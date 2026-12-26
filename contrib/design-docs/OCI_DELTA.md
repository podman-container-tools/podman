# Change Request: OCI Delta support for Podman
## **Short Summary**

This design document covers the addition of support for OCI deltas to Podman, including generation, pushing to the registry, and application during image pull.

## **Objective**

Podman, by default, has the ability to pull only parts of an image that have not already been pulled.
This requires the use of specially-built `zstd:chunked` images.
However, this is not sufficient for all use cases.
Firstly, `zstd:chunked` support requires a registry.
For some edge applications, internet connectivity is not a guarantee.
We need the ability to update images in disconnected environments, without requiring that the entire image be transferred (as `podman save` and `podman load` would).
Secondly, `zstd:chunked` does not compress some payloads as well.
For edge usage, I have heard of delta updates producing much smaller file sizes in testing.

To meet both of these needs, OCI deltas were developed.
This is an existing project that lives [here](https://github.com/containers/oci-delta).
It computes a delta between two images, in the same way that RPM delta updates work.
It is already seeing use in edge computing.
The goal of this design doc is to integrate support for OCI deltas into Podman.

## **Detailed Description:**

### Registry Format
On an OCI registry, deltas will be stored in separate manifest lists from the images they update.
Each image with deltas will have its own manifest list, named by the image's digest; e.g. `5e7724e263bb3523fec5d78495ea43eb9ca36d5b6e79a55981ddc09425f5572a-deltas`.
Note that we are using the digest of *individual images* (and not manifest lists) as deltas are inherently platform specific.
If we wanted to do deltas for a manifest list with 4 architectures, each architecture's image will require a separate manifest list to hold its deltas.
For SHA512 digests (or other potential large-digest hashes in the future), we will truncate the digest to 384 bits to obey the 1280character maximum tag length restriction enforced by registries.
Within the manifest list will be a series of artifacts.
Each artifact will have `artifactType` set to `application/vnd.io.github.containers.oci-delta.v1`.
Each artifact is an OCI delta.
Each artifact has several annotations identifying itself.
The most important is `io.github.containers.delta.source`, whose value will be set to the digest of the base image we are updating from; e.g. `io.github.containers.delta.source=3b795f039cf8431aae3b00478ccfe2adc57161d7056fcf2f8351eea04a60aa02`.
Additionally, artifacts must include the target they will update to, under `io.github.containers.delta.target` (the digest of the target image); e.g. `io.github.containers.delta.target=6178425c324d3b2fffaaac41d58ed1cf7d3a246410e60295a69f221511ce70d4`.
SHA256 to SHA512 updates (and vice versa) are allowed under this scheme.

A manifest list must have *exactly one* digest for each unique source/target pair.
A manifest list must have each artifact's target match the target of the overall manifest list.
If either of these invariants are broken, the manifest list is *invalid* and should not be used.
Whether to validate these invariants at runtime is an open question, but I would prefer that we do so (it should not be particularly expensive).

Using OCI referrers to associate delta manifests with the images being updated would improve this scheme.
We would no longer require the awkward naming conventions for delta manifests, and could name them however we desired.
When OCI referrer support is available in containers/image, this can be added.

### Podman Image Delta Commands
Core OCI delta functionality will be integrated using a new suite of commands, `podman image delta`.
* `podman image delta create TARGET BASE [BASE2]...` - Compute one or more OCI deltas, from each provided `BASE` to `TARGET`. Deltas will be saved as files in the current directory by default; `-o` (allowed with a single delta only) allows the delta to be placed as a specific filename at a user-specified location. There are no restrictions on TARGET and BASE (they need not be different tags of the same image, as `mkmanifest` below requires). The command should support the creation of signatures using standard Podman cosign options.
* `podman image delta apply BASEIMAGE DELTAFILE` - Apply the given delta to the given base image, producing a new image. `-t` option allows naming the new image.
* `podman image delta mkmanifest BASEIMAGE TARGETTAG` - Generate a manifest list of deltas (as OCI artifacts) to update from various versions of an image to the given tag. `TARGETTAG` must be a tag of `BASEIMAGE`. All other tags of `BASEIMAGE` that exist on the local system will have an OCI delta generated to upgrade that tag to the target tag (with the ability to filter what tags are selected via `--filter`). The manifest list will be stored as a Podman artifact and can be pushed with `podman artifact push`.

All these commands must be implemented for both local and remote Podman, though remote API support may be deferred out of the minimum viable product.

Updating a manifest list in place is *not* supported.
When updating a manifest (e.g. adding a new from image), deltas must be regenerated and repushed.
Management of manifest lists on the registry is out of scope; the owner of the image is responsible for clearing the deltas associated with images that have been deleted and similar tasks.

### Podman Pull
The `podman pull` command can *optionally* be instructed to search for an artifact manifest (configurable in `containers.conf` or via CLI option).
If an appropriately named manifest exists for the digest of the target image, the manifest is remotely inspected (if an appropriately named manifest does *not* exist, the pull proceeds normally).
If the manifest list contains a delta from a digest we have on disk, only that delta will be pulled (if not, the pull proceeds normally).
If an appropriate delta exists, it will be pulled to the large items temporary directory, applied (via the same plumbing as `podman image delta apply`), and then removed.

On any failure with the delta - the delta does not apply, the delta fails to download from the registry, etc - Podman will log a warning and fall back to a normal pull.
The `pull` command will provide a CLI option to override this behavior and hard-fail instead (given that falling back to a pull in a bandwidth-constrained environment could cause serious issues).
Any leftover image contents from the delta should be immediately removed after a failure.

This support will *not* be enabled by default.
Users who know they are generating deltas can turn it on in their configuration files.
For most users, it would be a significant slowdown due to increased round-trips to the OCI registry to determine there is no delta available.

### Integrity
There are two core areas where we care about verification: pull and `podman image delta apply`.

The second case, `image delta apply`, should be easiest to deal with.
The existing OCI delta spec includes support for cosign signatures within the delta.
Podman can validate this signature to ensure the delta is valid, and apply it if so.
We would likely need another transport added to `policy.json` for local deltas, as applying a delta is fundamentally different from existing transports and should be managed separately.

Handling the `podman pull` case is more difficult.
If the delta has a signature, we should still validate it, but validating that a delta has a valid signature is an incomplete check.
We also need to verify that the final image created after the delta is applied matches the signature of the image on the registry.
Given the manifest of the image on the registry, and the results of applying the delta locally, validating a signature should be possible (albeit with potential wrinkles from compression affecting computation, adding further complexity).
Exact implementation details are, however, unclear, so it is difficult to estimate how much work this will be.

Timing, however, is a potential problem.
At present, all work in containers/image is entirely focused on support for Post-Quantum Cryptography.
Given strict deadlines and the need to accelerate this work, if any additional maintainers became available for the package, they would be asked to join the PQC effort.
Even if the only requirement was to review a pull request, code review on sensitive signature-related code is a very difficult task and consumes significant time from our maintainers, who - as previously mentioned - are sorely needed for PQC migration work.
Given this, signature verification is *out of scope* for the initial deliverable, and will be added when time becomes available.

## **Use cases**

* Edge Computing

## **Target Podman Release**

6.5

## **Link(s)**

None

## **Stakeholders**

- [X] Podman Users
- [ ] Podman Developers
- [ ] Buildah Users
- [ ] Buildah Developers
- [ ] Skopeo Users
- [ ] Skopeo Developers
- [ ] Podman Desktop
- [ ] CRI-O
- [ ] Storage library
- [ ] Image library
- [X] Common library
- [ ] Netavark and aardvark-dns

## **Assignee(s)**

Matt Heon

## **Impacts**

### **CLI**

A suite of three commands is added under `podman image delta`.
Podman pull has a new CLI option to enable delta pulls.

Support for pruning OCI artifacts (a `podman artifact prune` command) is desirable given the potential for accumulation of large numbers of artifacts, but is outside the minimum viable product.
We may create an issue for this upstream and let the community tackle it.

We will likely need to enhance the existing `podman artifact` suite of commands to better handle the manifest lists of artifacts we will produce.
Handling for things like pushing manifest lists of artifacts is lacking at present, but a full survey of artifact manifest list compatibility will be required once we are actually producing them.

### **Libpod**

No direct changes

### **Others**

Significant changes to libimage in containers/common will be required for delta support.
We will need to vendor `oci-delta` as a library, which may significantly increase the size of the Podman binary.
This will require some updates to `oci-delta` (potentially significant updates), as it has not updated to our new module paths and may not provide the APIs we requires (as existing work is focused entirely on `bootc`).

## **Further Description (Optional):**

N/A

## **Test Descriptions (Optional):**

Standard E2E and System tests should be sufficient.
