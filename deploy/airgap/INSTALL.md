# Install Observebase @VERSION@ without internet access

Everything this page needs is in the bundle, apart from the tools and services listed under "Bring these yourself".
Every step runs without internet access, except the optional copy of `trusted_root.json` in step 1.

| Path | What it is |
| --- | --- |
| `images/observebase_@VERSION@.oci.tar` | The open edition's server image, for `linux/amd64` and `linux/arm64`. |
| `images/observebase-ee_@VERSION@.oci.tar` | The Enterprise edition's server image, for the same platforms. |
| `images/*.sigstore.json` | The signature of each image's digest. |
| `chart/observebase-@VERSION@.tgz` | The Helm chart. |
| `docs/` | The documentation of this version, as Markdown. |
| `sboms/` | An SPDX software bill of materials for each image and platform. |
| `licenses/` | `LICENSE` and `NOTICE` for the open edition, `ee/LICENSE` for the code only the Enterprise image holds, and `THIRD_PARTY_LICENSES.txt` with the license texts of the packages in both images. |
| `trusted_root.json` | Sigstore's public keys on the day of the release. |
| `SHA256SUMS`, `SHA256SUMS.sigstore.json` | The checksum of every other file, and its signature. |

If you use only the open edition, you can delete the `observebase-ee` files after you check the bundle.

## Bring these yourself

- A Kubernetes cluster on `amd64` or `arm64`, with `kubectl` and Helm 3 or later.
- A Postgres database the cluster can reach.
  The bundle holds only Observebase's own images, so Postgres comes from you.
- cosign 3 or later, to check the signature.
- For a team, an identity provider inside your network.
  Without one, only an Admin signs in, with a one-time link from the server.

## 1. Check the bundle

Run these commands in the directory that holds this page.
The first command checks who signed the list of checksums, and the second checks every file against the list:

```sh
cosign verify-blob SHA256SUMS \
  --bundle SHA256SUMS.sigstore.json \
  --trusted-root trusted_root.json \
  --certificate-identity https://github.com/observebase/observebase/.github/workflows/release.yml@refs/tags/v@VERSION@ \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum -c SHA256SUMS
```

The first prints `Verified OK`, and the second prints `OK` beside every file.

Someone who could replace the whole bundle could replace `trusted_root.json` too.
For a check that doesn't depend on the bundle, make your own copy on a machine with internet access, carry it over separately, and name it after `--trusted-root`:

```sh
cosign trusted-root create --with-default-services --out trusted_root.json
```

## 2. Load the image

These steps use the open edition.
For the Enterprise edition, use `observebase-ee` in place of the image name `observebase`.

On a small cluster, import the image on every node.
The chart then needs no registry setting:

```sh
ctr --namespace k8s.io images import images/observebase_@VERSION@.oci.tar
```

With a registry inside your network, push the image from a machine whose Docker uses the containerd image store.
Replace `REGISTRY` with your registry:

```sh
docker load --input images/observebase_@VERSION@.oci.tar
docker tag ghcr.io/observebase/observebase:@VERSION@ REGISTRY/observebase:@VERSION@
docker push REGISTRY/observebase:@VERSION@
```

The push keeps the image's digest, so you can check the digest that your registry reports against the release's signature.
Replace `DIGEST` with the digest, without `sha256:`:

```sh
cosign verify-blob-attestation \
  --bundle images/observebase_@VERSION@.sigstore.json \
  --trusted-root trusted_root.json \
  --type https://sigstore.dev/cosign/sign/v1 \
  --digest DIGEST --digestAlg sha256 \
  --certificate-identity https://github.com/observebase/observebase/.github/workflows/release.yml@refs/tags/v@VERSION@ \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## 3. Install the chart

1. Create the Secrets and write `values.yaml`.
   The Kubernetes page of the docs in this bundle describes both.
2. If you pushed the image to a registry, name it in `values.yaml`:

   ```yaml
   image:
     repository: REGISTRY/observebase
   ```

3. For the Enterprise edition, also pick it and name the Secret that holds your license file.
   The chart adds `-ee` to the repository:

   ```yaml
   edition: enterprise
   license:
     existingSecret: observebase-license
   ```

4. Install the chart:

   ```sh
   helm install observebase chart/observebase-@VERSION@.tgz --namespace observebase --values values.yaml --wait
   ```
