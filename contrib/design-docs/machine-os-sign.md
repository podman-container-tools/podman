# Change Request

## **Short Summary**

Podman machine images are not signed. We need to sign them to ensure images pulled from quay.io/podman/machine-os are authentic and haven't been tampered with.

## **Objective**

Images from `podman-machine-os` CI are signed. Running `podman machine init` successfully verifies signed images and rejects unsigned or tampered images.

## **Detailed Description:**

The standard approach to container image signing is Sigstore Cosign. In CI environments, the recommended method is OIDC-based keyless signing using Fulcio for certificate issuance and Rekor for transparency logging.

Keyless signing works by using OIDC tokens instead of managing private keys. This means we do not need to store any keys as a GH Action secret. When our workflow runs, it gets an OIDC token from GitHub. Cosign sends this token to Fulcio (Sigstore's certificate authority), which verifies with GitHub that the request really came from our specific workflow. Fulcio then issues a short-lived certificate. Cosign generates an ephemeral key pair, signs the image, uploads the signature to Rekor (a transparency log), and discards the private key. The signature gets attached to the image in quay.io.

When users run `podman machine init`, Podman pulls the image and its signature. The `containers/image` library verifies the signature using bundled trust roots (Fulcio's CA certificate and Rekor's public key) and checks that it matches our policy, which specifies that only our official release workflow can sign images.

In practice, the above solution looks like this:

### podman-machine-os
Add signing to `.github/workflows/release.yml`.
1. Add `id-token: write` permission so GitHub will generate OIDC tokens
1. Use `environment: release` to require approvals from other maintainers.
    - Set up the workflow to run in a [GitHub environment](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/manage-environments#creating-an-environment)
    - Allows us to set approval rules - releases would have to be manually approved after a tag is cut by another maintainer.
    - Note: adds additional manual step to release process. After the tag is cut, another maintainer needs to approve the workflow to run.
1. Install cosign using the official sigstore/`cosign-installer@v3` action
1. Add a signing step after we push the image to quay.io.
    - `cosign sign --yes quay.io/podman/machine-os:${VERSION}.`
    - No secrets needed - uses OIDC
1. Add record of signature as a GitHub action artifact. The record will contain:
    - Tag pusher
    - Workflow approver
    - Signature

Typically, we push, then sign the image. This causes a possible race condition where if a user pulls the image after the image is pushed but before the image is signed, they will receive an unsigned image.
However, we can get around this by pushing an untagged image using `@@unknown-digest@@`, then signing the digest, and publishing the tag last:

1. Push without a tag and record the digest the registry stored
`podman manifest push --all --digestfile digest "$FULL_IMAGE_NAME" docker://quay.io/podman/machine-os@@unknown-digest@@`
2. Sign that digest
`cosign sign --yes "quay.io/podman/machine-os@$(cat digest)"`
3. Expose it under the release tag; the existing signature already covers it
`skopeo copy --all --preserve-digests "docker://quay.io/podman/machine-os@$(cat digest)" docker://quay.io/podman/machine-os:X.Y`


### container-libs/image
OIDC support needs to be added to c/image. This means we need to add fields to Fulcio cert verification.

According to the [sigstore docs](https://github.com/sigstore/fulcio/blob/main/docs/oid-info.md#requirements-to-support-signing-with-cicd-workload-identities), there are several required fields for CI/CD signing, and a bunch of optional ones. Here are the proposed changes:

Requirements:
- [x] Issuer
    - 1.3.6.1.4.1.57264.1.8
    - Matches OIDC token issuer
    - `https://token.actions.githubusercontent.com`
- [ ] Build Signer URI
    - 1.3.6.1.4.1.57264.1.9
    - Matches workflow ref in GitHub Actions.
    - `https://github.com/podman-container-tools/podman-machine-os/.github/workflows/release.yml@refs/tags/`
- [ ] Runner Environment 1.3.6.1.4.1.57264.1.11
    - Matches platform hosted or self hosted CI infra
    - `github-hosted`

Additional fields:
- [ ] Build trigger
    - 1.3.6.1.4.1.57264.1.20
    - Event or action that initiated the build
    - `tag` for release images, `push` for builds on main
- [ ] Deployment Environment
    - 1.3.6.1.4.1.57264.1.23
    - GitHub Environment for build
    - `release`
- [ ] Source Repository URI
    - 1.3.6.1.4.1.57264.1.12
    - https://github.com/podman-container-tools/podman-machine-os

Custom Fields:
- Build Signer Name
    - Parsed from 1.3.6.1.4.1.57264.1.9
    - Workflow name


### podman
No Go code changes are required. `podman machine init` already respects `policy.json` if a machine image needs to be pulled.

Note that images that are not the official `podman-machine-os` image will not be checked, and signatures will only be checked on pull. Cached images will also not be checked.

Packaging changes:
1. Bundle the trust roots, which verifies signatures from public Sigstore
    - Fulcio's CA certificate - `fulcio_v1.crt.pem`
    - Rekor's public key - `rekor.pub`
1. Update `policy.json` to require sigstore signatures for our machine images.
    - Set `oidcIssuer` to https://token.actions.githubusercontent.com (GitHub Actions)
    - Set `buildSignerURI` to https://github.com/podman-container-tools/podman-machine-os/.github/workflows/release.yml@refs/tags/
    - Set `sourceRepositoryURI` to https://github.com/podman-container-tools/podman-machine-os
    - Set `buildSignerName` to "release.yml",
    - Set  `runnerEnvironment` to "github-hosted"
    - Set `buildTrigger` to "tag"
    - Set `deploymentEnvironment` to "release"
1. Update installers/rpms to install `policy.json` and the two trust roots.

The policy.json change would look like this:

```
"transports": {
        "docker": {
            "quay.io/podman/machine-os:next": [
                {
                    "type": "sigstoreSigned",
                    "fulcio": {
                        "caPath": "/etc/containers/fulcio_v1.crt.pem",
                        "oidcIssuer": "https://token.actions.githubusercontent.com",
                        "buildSignerURI": "https://github.com/podman-container-tools/podman-machine-os/.github/workflows/release.yml@refs"
                        "runnerEnvironment": "github-hosted",
                        "buildTrigger: "push",
                        "deploymentEnvironment": "testing"
                    },
                    "rekorPublicKeyPath": "/etc/containers/rekor.pub",
                    "signedIdentity": {
                        "type": "MatchRepoDigestOrExact"
                    }
                }
            ],
            "quay.io/podman/machine-os"{
                    "type": "sigstoreSigned",
                    "fulcio": {
                        "caPath": "/etc/containers/fulcio_v1.crt.pem",
                        "oidcIssuer": "https://token.actions.githubusercontent.com",
                        "sourceRepositoryURI: https://github.com/podman-container-tools/podman-machine-os"
                        "buildSignerName": "release.yml",
                        "runnerEnvironment": "github-hosted",
                        "buildTrigger: "tag",
                        "deploymentEnvironment": "release"
                    },
                    "rekorPublicKeyPath": "/etc/containers/rekor.pub",
                    "signedIdentity": {
                        "type": "MatchRepoDigestOrExact"
                    }
                }
        }
    }
```


## **Use cases**

Whenever we need to use Podman machine.
Also, necessary updates to the c/image library will add support for verification of images signed using keyless signing

## **Target Podman Release**

## **Link(s)**

## **Stakeholders**

- [x] Podman Users
- [x] Podman Developers
- [ ] Buildah Users
- [ ] Buildah Developers
- [ ] Skopeo Users
- [ ] Skopeo Developers
- [x] Podman Desktop
- [ ] CRI-O
- [ ] Storage library
- [ ] Image library
- [ ] Common library
- [ ] Netavark and aardvark-dns

## ** Assignee(s) **

acui

## **Impacts**

### **CLI**

### **Libpod**

### **Others**

podman machine

## **Further Description (Optional):**

We'll implement signing in `podman-machine-os` first, which makes images signed but doesn't enforce verification yet. We can test manually with cosign to confirm signatures are valid. Then we'll update Podman installers to bundle the trust roots and policy. When we release the new Podman version, verification will be enabled. From that point forward, `podman machine init` will automatically verify all images.

Backwards compatibility is maintained because Podman's existing code already supports optional `policy.json`. Without the policy file, unsigned images still work (current behavior). When the policy is installed, verification is enforced.

## **Test Descriptions (Optional):**
