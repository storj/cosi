# Storj COSI Driver

A [Container Object Storage Interface (COSI)](https://container-object-storage-interface.sigs.k8s.io/introduction.html) driver for [Storj](https://www.storj.io/) decentralized cloud storage. It allows Kubernetes workloads to provision Storj buckets and obtain S3-compatible credentials through the standard COSI API.

**IMPORTANT**: access revoke is not implemented due to different behavior of Storj ecosystem. 

  * configure short-lived access grants (see examples bellow)
  * access grants are allowed to write only the randomized buckets

**Status**: ALPHA

## Prerequisites

1. A Storj account with an access grant (create one at <https://www.storj.io/>).
2. The COSI controller and CRDs installed in the cluster:

```bash
kubectl apply -k 'github.com/kubernetes-sigs/container-object-storage-interface//?ref=v0.2.2'
```

## Installation

### 1. Create the credentials Secret

```bash
kubectl create namespace storj-cosi-system

kubectl create secret generic storj-cosi-credentials \
  --namespace storj-cosi-system \
  --from-literal=access-grant="<YOUR_STORJ_ACCESS_GRANT>"
```

Or apply the manifest directly (replace the placeholder):

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: storj-cosi-credentials
  namespace: storj-cosi-system
type: Opaque
stringData:
  access-grant: "<YOUR_STORJ_ACCESS_GRANT>"
```

### 2. Deploy the driver

```bash
kubectl apply -k deploy/kustomize
```

This creates a Deployment with two containers:
- `storj-cosi-driver` — the Storj COSI driver
- `objectstorage-sidecar` — the COSI controller sidecar

They communicate over a shared Unix socket at `/var/lib/cosi/cosi.sock`.

### Environment variables

| Variable | Default | Description |
|---|---|---|
| `STORJ_ACCESS_GRANT` | *(required)* | Storj access grant used as the parent credential |
| `STORJ_AUTH_SERVICE` | `auth.storjshare.io:7777` | Auth service address for S3 credential registration |
| `STORJ_S3_ENDPOINT` | `https://gateway.storjshare.io` | Fallback S3 endpoint if auth service doesn't return one |
| `COSI_ENDPOINT` | `unix:///var/lib/cosi/cosi.sock` | gRPC socket path for COSI communication |

## Usage

The COSI workflow has three steps: define classes, claim a bucket, then request access credentials.

### 1. Create a BucketClass

```yaml
apiVersion: objectstorage.k8s.io/v1alpha1
kind: BucketClass
metadata:
  name: storj-bucket-class
driverName: cosi.storj.io
deletionPolicy: Delete
```

### 2. Create a BucketAccessClass

```yaml
apiVersion: objectstorage.k8s.io/v1alpha1
kind: BucketAccessClass
metadata:
  name: storj-bucket-access-class
driverName: cosi.storj.io
authenticationType: Key
```

#### Parameters

The `BucketAccessClass` supports the following optional parameters:

| Parameter | Example | Description |
|---|---|---|
| `expiry` | `"30d"`, `"24h"`, `"2h30m"` | How long the access grant remains valid. Accepts days (`30d`), or any Go duration (`24h`, `2h30m`). If omitted, the access grant does not expire. |

Example with expiry:

```yaml
apiVersion: objectstorage.k8s.io/v1alpha1
kind: BucketAccessClass
metadata:
  name: storj-bucket-access-class-30d
driverName: cosi.storj.io
authenticationType: Key
parameters:
  expiry: "30d"
```

### 3. Create a BucketClaim

This triggers bucket creation on Storj:

```yaml
apiVersion: objectstorage.k8s.io/v1alpha1
kind: BucketClaim
metadata:
  name: my-bucket
spec:
  bucketClassName: storj-bucket-class
  protocols:
    - S3
```

### 4. Create a BucketAccess

This triggers access grant creation and registration, producing S3 credentials stored in a Kubernetes Secret:

```yaml
apiVersion: objectstorage.k8s.io/v1alpha1
kind: BucketAccess
metadata:
  name: my-bucket-access
spec:
  bucketAccessClassName: storj-bucket-access-class
  protocol: S3
  bucketClaimName: my-bucket
  credentialsSecretName: my-bucket-credentials
```

### 5. Use the credentials

Once the `BucketAccess` status shows `accessGranted: true`, a Secret named `my-bucket-credentials` is created containing S3 credentials:

- `endpoint` — S3-compatible gateway URL
- `region` — region identifier (e.g. `us-1`)
- `accessKeyID` — S3 access key
- `accessSecretKey` — S3 secret key

Mount this Secret into your application pod to access the bucket via any S3 client.

## End-to-end testing

The e2e tests use [Robot Framework](https://robotframework.org/) and run against a local [kind](https://kind.sigs.k8s.io/) cluster.

**Prerequisites:** `kind`, `kubectl`, `kustomize`, `docker`, `jq`, `aws` CLI, `python3` (with `PyYAML`), and `robot` (`pip install robotframework`).

```bash
# Run the full e2e test suite.
UPLINK_ACCESS="your-access-grant" \
STORJ_AUTH_SERVICE="auth.storjshare.io:7777" \
STORJ_S3_ENDPOINT="https://gateway.storjshare.io" \
  robot test/e2e/cosi.robot

# Keep the kind cluster alive after tests for manual inspection.
SKIP_CLEANUP=1 UPLINK_ACCESS="your-access-grant" \
  robot test/e2e/cosi.robot

# Write reports to a specific directory.
UPLINK_ACCESS="your-access-grant" \
  robot --outputdir /tmp/robot-e2e test/e2e/cosi.robot
```

| Environment variable | Default | Description |
|---|---|---|
| `UPLINK_ACCESS` | *(required)* | Storj access grant for the test |
| `STORJ_AUTH_SERVICE` | `auth.storjshare.io:7777` | Auth service address |
| `STORJ_S3_ENDPOINT` | `https://gateway.storjshare.io` | S3 gateway endpoint |
| `SKIP_CLEANUP` | `0` | Set to `1` to keep the kind cluster after the test |

## References

- [COSI Introduction](https://container-object-storage-interface.sigs.k8s.io/introduction.html)
- [COSI GitHub Repository](https://github.com/kubernetes-sigs/container-object-storage-interface/)
- [Storj Documentation](https://docs.storj.io/)
