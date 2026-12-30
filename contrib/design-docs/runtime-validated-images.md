# Change Request

## **Short Summary**

Add the ability to validate manifest signatures at runtime, and to
ensure that the image data matches that expected by the trusted
manifest, using the composefs backend in containers/storage.

## **Objective**

Many systems, for example as automotive or edge, run with tightly
locked down read-only, validated file systems that protects against
tampering with the OS file and binaries. For example one may use
secureboot in combination with bootc using the composefs backend.

However, such systems are also very static. Being able to use a locked
down base OS, in combination with containers in /var for adding a more
dynamic application update mechanism seems very useful. The proposal
here is to use the trusted OS image, in combination with composefs and
runtime validation of container signatures to achive this.

It is not possible to secure any use of podman like this, and we
should try to make it clear that this solution is not a magic wand for
security. However, it should, with care, be possible to secure
specific invocations of podman. Typically those launched from say a
quadlet that is part of the trusted image.

## **Detailed Description:**

An OCI image used for this would ship with a custom annotation like this for each layer:
```
io.containers.composefs.digest = "<digest>[,<digest2>,...]"
```
Each entry uses bootc's versioned composefs digest format (e.g. `v1-sha512-12:<digest>`, see
[`bootc-composefs(7)`](https://github.com/bootc-dev/bootc/blob/main/docs/src/bootc-composefs.7.md#erofs-formats)).
The list form allows multiple acceptable digests per layer for forward compatibility across
hash/version changes.

Note: Client side generated composefs images are guaranteed to be binary reproducable, so there image
generated on the client at image pull time will match this, as long as the same hash and format version is used.

An example manifest would look like this:
```
{
  "schemaVersion": 2,
  "mediaType": "application/vnd.oci.image.manifest.v1+json",
  "config": {
    "mediaType": "application/vnd.oci.image.config.v1+json",
    "digest": "sha256:444018b91268b305464e953ed17c2a36d0ef10f23f4a621e1f12a922272a73cd",
    "size": 611
  },
  "layers": [
    {
      "mediaType": "application/vnd.oci.image.layer.v1.tar+zstd",
      "digest": "sha256:c94a26d4fae878776276e045f70af04c4d56b88e6c18aa2c801746afdde759e5",
      "size": 3862074,
      "annotations": {
        "io.containers.composefs.digest": "v1-sha256-12:4adc9a3f155fb85a5d1900bab0f8d827df27ad7c6034be82e81e3a0690771278"
      }
    }
  ],
  "annotations": {
    "org.opencontainers.image.base.name": "scratch",
    "org.opencontainers.image.created": "2026-12-04T01:25:33Z",
  }
}
```

This annotation would be read by podman run by a new `--security-opt
verity=enforce` option. If this is specified the container will fail
to start if digests were not listed in the manifest, were not usable
for some reason, or did not match the on-disk fs-verity digests.

Such use may catch accidental changes to the image on disk, but to
truly ensure that the expected image is running we need to have trust
in these annotations. We can achieve this using the pre-existing
signature model, as that sings the manifest, which includes the
annotations. However, for this to work, we need to validate the
manifest signatures at `podman run` time, not only when we pull an
image.

For this, we add a new `--security-opt signature=check/|require` option. If
this is specified the security policy configured for the image name is
applied at container creation time, and we additionally ensure that
exactly the manifest bytes we validated are the ones used for the
verity digest we validate.

If the podman binary, podman configuration, the signature policy, the
public keys, and the podman commandline all come from a trusted
source, then this will ensure that only the expected bytes (those at
the time of signing the image) are read at runtime.

There are some added complexities in terms of configuration that make
trust complex. For example podman reads configuration files from
$HOME, and other environment variables that may not always be
trustworthy. Many podman commands also serialize podman command line
options in the containers database at creation time and later re-read
them (such as with separate create+start, container restarts, etc). To
avoid problems with this we should probably limit any guarantees to
instances of `podman run --rm`, and require `--signature-policy` to be
specified at the commandline. We should also ensure that the signature
matches the image name given on the commandline.

At some point podman may also want to add functionallity to easily
create the required composefs annotations. However, for not this
proposal is focused on the consumer side, and separate tools/scripts
can be used to add the annotations.

## **Use cases**

The primary usecase for this is for embedded style, or highly
controlled environments where we want to run and update containers,
but ensure that only signed images are ever used.

However, additionally, one may use a optional version of this catch
accidental on-disk image corruption. This may be useful in
e.g. openshift.

## **Target Podman Release**

Not yet targeted — still at design-review stage; maintainers want an approved design before
prioritizing implementation.

## **Link(s)**

- [containers/podman#28658](https://github.com/containers/podman/pull/28658) — Proof of concept implementation of this design
- [containers/container-libs#816](https://github.com/containers/container-libs/pull/816) — related `containers/storage` change
- [composefs-rs#224](https://github.com/composefs/composefs-rs/pull/224) — parallel OCI-sealing work, to be reconciled
- [`bootc-composefs(7)`](https://github.com/bootc-dev/bootc/blob/main/docs/src/bootc-composefs.7.md#erofs-formats) — source of the digest format adopted here

## **Stakeholders**

- [x] Podman Users
- [x] Podman Developers
- [ ] Buildah Users
- [ ] Buildah Developers
- [ ] Skopeo Users
- [ ] Skopeo Developers
- [ ] Podman Desktop
- [ ] CRI-O
- [x] Storage library
- [x] Image library
- [ ] Common library
- [ ] Netavark and aardvark-dns

## ** Assignee(s) **

- Alexander Larsson (@alexlarsson)

## **Impacts**

### **CLI**

Two new `--security-opt` sub-options on `podman run`: `signature=<check|require>` and
`verity=enforce`.

### **Libpod**

Changes to implement the new security options.

### **Others**

'containers/storage' will need changes to optionally validate fs-verity digests at mount.
