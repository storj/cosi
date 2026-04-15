*** Settings ***
Documentation       End-to-end test for Storj COSI driver.
...                 Creates a kind cluster, builds and deploys the driver,
...                 provisions buckets via COSI, validates S3 access scoping,
...                 and verifies cleanup.

Library             OperatingSystem
Library             Process
Library             String
Library             Collections

Suite Setup         Setup E2E Environment
Suite Teardown      Teardown E2E Environment

*** Variables ***
${CLUSTER_NAME}         cosi-e2e
${KIND_NODE_IMAGE}      kindest/node:v1.31.0
${COSI_VERSION}         v0.2.2
${DRIVER_IMAGE}         localhost:5000/storj/cosi:e2e
${DRIVER_NAMESPACE}     storj-cosi-system
${TEST_NS}              cosi-e2e-test
${REG_NAME}             kind-registry
${REG_PORT}             5000

*** Keywords ***
Shell
    [Documentation]    Run a shell command. Fail if rc != 0.
    [Arguments]        ${command}    ${timeout}=120s
    ${result}=         Run Process    bash    -c    ${command}    timeout=${timeout}
    Log                stdout: ${result.stdout}
    Log                stderr: ${result.stderr}
    Should Be Equal As Integers    ${result.rc}    0
    ...    Command failed (rc\=${result.rc}): ${command}\nstdout: ${result.stdout}\nstderr: ${result.stderr}
    RETURN             ${result.stdout}

Shell Ignoring Errors
    [Documentation]    Run a shell command. Return process result regardless of rc.
    [Arguments]        ${command}    ${timeout}=60s
    ${result}=         Run Process    bash    -c    ${command}    timeout=${timeout}
    RETURN             ${result}

Kubectl
    [Documentation]    Run kubectl and return stdout.
    [Arguments]        ${args}
    ${out}=            Shell    kubectl ${args}
    RETURN             ${out}

Start Local Registry
    ${result}=    Shell Ignoring Errors    docker inspect ${REG_NAME}
    IF    ${result.rc} != 0
        Shell    docker run -d --restart=always -p "127.0.0.1:${REG_PORT}:5000" --network bridge --name ${REG_NAME} registry:2
    END

Create Kind Cluster
    Start Local Registry
    ${result}=    Shell Ignoring Errors    kind get clusters
    ${exists}=    Run Keyword And Return Status    Should Contain    ${result.stdout}    ${CLUSTER_NAME}
    IF    ${exists}
        ${reachable}=    Run Keyword And Return Status
        ...    Shell    kubectl cluster-info --context kind-${CLUSTER_NAME}
        IF    not ${reachable}
            Shell Ignoring Errors    kind delete cluster --name ${CLUSTER_NAME}
            ${exists}=    Set Variable    ${False}
        END
    END
    IF    not ${exists}
        Shell
        ...    kind create cluster --name ${CLUSTER_NAME} --image ${KIND_NODE_IMAGE} --config ${CURDIR}/resources/kind-config.yaml
        ...    timeout=300s
        Shell Ignoring Errors    docker network connect kind ${REG_NAME}
    END
    Kubectl    config use-context kind-${CLUSTER_NAME}

Build And Push Driver Image
    Shell    docker build --load -t ${DRIVER_IMAGE} .    timeout=300s
    Shell    docker push ${DRIVER_IMAGE}    timeout=60s

Deploy COSI Controller
    Kubectl    apply -k https://github.com/kubernetes-sigs/container-object-storage-interface.git?ref=${COSI_VERSION}
    Kubectl    -n container-object-storage-system wait --for=condition=available --timeout=120s deployment/container-object-storage-controller

Deploy Storj COSI Driver
    ${api_key}=             Get Environment Variable    STORJ_TEST_REST_KEY
    ${project_id}=          Get Environment Variable    STORJ_TEST_PROJECT_ID
    ${satellite_address}=   Get Environment Variable    STORJ_TEST_SATELLITE_ADDRESS
    ${satellite_url}=       Get Environment Variable    STORJ_TEST_SATELLITE_URL    ${EMPTY}
    ${auth_service}=        Get Environment Variable    STORJ_TEST_AUTH_SERVICE    auth.storjshare.io:7777
    ${s3_endpoint}=         Get Environment Variable    STORJ_TEST_S3_ENDPOINT    https://gateway.storjshare.io
    Should Not Be Empty    ${api_key}    STORJ_TEST_REST_KEY environment variable is required
    Should Not Be Empty    ${project_id}    STORJ_TEST_PROJECT_ID environment variable is required
    Should Not Be Empty    ${satellite_address}    STORJ_TEST_SATELLITE_ADDRESS environment variable is required
    # Derive satellite URL from address if not set (e.g. "nodeID@satellite.qa.storj.io:7777" -> "https://satellite.qa.storj.io").
    IF    "${satellite_url}" == ""
        ${satellite_url}=    Shell    echo "${satellite_address}" | sed 's/.*@//' | sed 's/:.*//' | xargs -I{} echo "https://{}"
    END
    Shell    kubectl create namespace ${DRIVER_NAMESPACE} --dry-run=client -o yaml | kubectl apply -f -
    Shell    kubectl -n ${DRIVER_NAMESPACE} create secret generic storj-cosi-credentials --from-literal=api-key="${api_key}" --from-literal=project-id="${project_id}" --from-literal=satellite-address="${satellite_address}" --from-literal=satellite-url="${satellite_url}" --dry-run=client -o yaml | kubectl apply -f -
    Shell
    ...    kustomize build deploy/kustomize | sed 's|ghcr.io/storj/cosi:latest|${DRIVER_IMAGE}|g' | python3 ${CURDIR}/inject_env.py "STORJ_AUTH_SERVICE=${auth_service}" "STORJ_S3_ENDPOINT=${s3_endpoint}" | kubectl apply -f -
    Kubectl    -n ${DRIVER_NAMESPACE} wait --for=condition=available --timeout=120s deployment/storj-cosi-driver

Wait For Sidecar Leader Election
    FOR    ${i}    IN RANGE    30
        ${result}=    Shell Ignoring Errors
        ...    kubectl logs -n ${DRIVER_NAMESPACE} deployment/storj-cosi-driver -c objectstorage-sidecar
        ${has_leader}=    Run Keyword And Return Status
        ...    Should Contain    ${result.stdout}    became leader, starting controller
        IF    ${has_leader}    RETURN
        Sleep    1s
    END
    Fail    Sidecar failed to acquire leader lease within 30s

Check Sidecar RBAC
    ${logs}=    Kubectl    logs -n ${DRIVER_NAMESPACE} deployment/storj-cosi-driver -c objectstorage-sidecar
    Should Not Contain    ${logs}    forbidden    ignore_case=True

Apply COSI Resources
    [Documentation]    Create BucketClass, BucketAccessClass, and two BucketClaims.
    Shell    kubectl create namespace ${TEST_NS} --dry-run=client -o yaml | kubectl apply -f -
    Kubectl    apply -f ${CURDIR}/resources/bucketclass.yaml
    Kubectl    apply -n ${TEST_NS} -f ${CURDIR}/resources/bucketclaims.yaml

Wait For Bucket Claim Ready
    [Arguments]    ${name}
    FOR    ${i}    IN RANGE    60
        ${result}=    Shell Ignoring Errors
        ...    kubectl get bucketclaim ${name} -n ${TEST_NS} -o jsonpath='{.status.bucketReady}'
        IF    "${result.stdout}" == "true"    RETURN
        Sleep    1s
    END
    Fail    BucketClaim '${name}' did not become ready within 60s

Create Bucket Access Resources
    Kubectl    apply -n ${TEST_NS} -f ${CURDIR}/resources/bucketaccess.yaml

Wait For Bucket Access Granted
    [Arguments]    ${name}
    FOR    ${i}    IN RANGE    60
        ${result}=    Shell Ignoring Errors
        ...    kubectl get bucketaccess ${name} -n ${TEST_NS} -o jsonpath='{.status.accessGranted}'
        IF    "${result.stdout}" == "true"    RETURN
        Sleep    1s
    END
    Fail    BucketAccess '${name}' was not granted within 60s

Extract S3 Credentials
    [Documentation]    Extract S3 credentials from a BucketInfo secret. Returns a dict.
    [Arguments]        ${secret_name}
    ${bucket_info}=    Shell
    ...    kubectl get secret ${secret_name} -n ${TEST_NS} -o jsonpath='{.data.BucketInfo}' | base64 -d
    Should Contain     ${bucket_info}    endpoint
    Should Contain     ${bucket_info}    accessKeyID
    Should Contain     ${bucket_info}    accessSecretKey
    Should Contain     ${bucket_info}    bucketName
    ${endpoint}=       Shell    echo '${bucket_info}' | jq -r '.spec.secretS3.endpoint'
    ${access_key}=     Shell    echo '${bucket_info}' | jq -r '.spec.secretS3.accessKeyID'
    ${secret_key}=     Shell    echo '${bucket_info}' | jq -r '.spec.secretS3.accessSecretKey'
    ${bucket_name}=    Shell    echo '${bucket_info}' | jq -r '.spec.bucketName'
    ${creds}=          Create Dictionary
    ...    endpoint=${endpoint}    access_key=${access_key}
    ...    secret_key=${secret_key}    bucket_name=${bucket_name}
    RETURN             ${creds}

AWS S3
    [Documentation]    Run aws s3 command with given credentials. Returns process result.
    [Arguments]        ${endpoint}    ${access_key}    ${secret_key}    @{args}
    ${args_str}=       Catenate    @{args}
    ${result}=         Shell Ignoring Errors
    ...    AWS_ACCESS_KEY_ID=${access_key} AWS_SECRET_ACCESS_KEY=${secret_key} aws s3 --endpoint-url ${endpoint} ${args_str}
    ...    timeout=30s
    RETURN             ${result}

Wait For Resource Gone
    [Arguments]    ${resource}    ${name}
    FOR    ${i}    IN RANGE    60
        ${result}=    Shell Ignoring Errors    kubectl get ${resource} ${name} -n ${TEST_NS}
        IF    ${result.rc} != 0    RETURN
        Sleep    1s
    END
    Fail    ${resource} '${name}' was not removed within 60s

Wait For Bucket Gone
    [Arguments]    ${endpoint}    ${access_key}    ${secret_key}    ${bucket_name}
    FOR    ${i}    IN RANGE    60
        ${result}=    AWS S3    ${endpoint}    ${access_key}    ${secret_key}    ls    s3://${bucket_name}
        IF    ${result.rc} != 0    RETURN
        Sleep    1s
    END
    Log    Bucket '${bucket_name}' still exists after 60s (may be cleaned up later)    WARN

Dump Debug Info
    Shell Ignoring Errors    kubectl get pods -n ${DRIVER_NAMESPACE} -o wide
    Shell Ignoring Errors    kubectl logs -n ${DRIVER_NAMESPACE} deployment/storj-cosi-driver -c storj-cosi-driver --tail=50
    Shell Ignoring Errors    kubectl logs -n ${DRIVER_NAMESPACE} deployment/storj-cosi-driver -c objectstorage-sidecar --tail=50
    Shell Ignoring Errors    kubectl logs -n container-object-storage-system deployment/container-object-storage-controller --tail=50
    Shell Ignoring Errors    kubectl get bucketclaim -A
    Shell Ignoring Errors    kubectl get bucketaccess -A
    Shell Ignoring Errors    kubectl get bucket -A

Setup E2E Environment
    Create Kind Cluster
    Build And Push Driver Image
    Deploy COSI Controller
    Deploy Storj COSI Driver
    Wait For Sidecar Leader Election
    Check Sidecar RBAC

Teardown E2E Environment
    ${skip}=    Get Environment Variable    SKIP_CLEANUP    0
    IF    "${skip}" != "1"
        Shell Ignoring Errors    kind delete cluster --name ${CLUSTER_NAME}
    END

*** Test Cases ***
Bucket Provisioning And S3 Access Scoping
    [Documentation]    Create two buckets, verify scoped S3 access, then clean up.
    [Teardown]         Run Keyword If Test Failed    Dump Debug Info

    # Create COSI resources.
    Apply COSI Resources

    # Wait for BucketClaims to be ready.
    Wait For Bucket Claim Ready    e2e-claim-a
    Wait For Bucket Claim Ready    e2e-claim-b

    # Create BucketAccess resources.
    Create Bucket Access Resources

    # Wait for access to be granted.
    Wait For Bucket Access Granted    e2e-access-a
    Wait For Bucket Access Granted    e2e-access-b

    # Extract credentials.
    ${creds_a}=    Extract S3 Credentials    e2e-credentials-a
    ${creds_b}=    Extract S3 Credentials    e2e-credentials-b
    Log    Bucket A: ${creds_a}[bucket_name] endpoint=${creds_a}[endpoint]
    Log    Bucket B: ${creds_b}[bucket_name] endpoint=${creds_b}[endpoint]

    # Credentials A can access bucket A.
    ${result}=    AWS S3    ${creds_a}[endpoint]    ${creds_a}[access_key]    ${creds_a}[secret_key]    ls    s3://${creds_a}[bucket_name]
    Should Be Equal As Integers    ${result.rc}    0    credentials-a cannot list bucket-a

    # Credentials B can access bucket B.
    ${result}=    AWS S3    ${creds_b}[endpoint]    ${creds_b}[access_key]    ${creds_b}[secret_key]    ls    s3://${creds_b}[bucket_name]
    Should Be Equal As Integers    ${result.rc}    0    credentials-b cannot list bucket-b

    # Credentials B must NOT access bucket A.
    ${result}=    AWS S3    ${creds_b}[endpoint]    ${creds_b}[access_key]    ${creds_b}[secret_key]    ls    s3://${creds_a}[bucket_name]
    Should Not Be Equal As Integers    ${result.rc}    0    credentials-b should not be able to list bucket-a

    # Credentials A must NOT access bucket B.
    ${result}=    AWS S3    ${creds_a}[endpoint]    ${creds_a}[access_key]    ${creds_a}[secret_key]    ls    s3://${creds_b}[bucket_name]
    Should Not Be Equal As Integers    ${result.rc}    0    credentials-a should not be able to list bucket-b

    # Check driver logs for errors.
    ${driver_logs}=    Kubectl    logs -n ${DRIVER_NAMESPACE} deployment/storj-cosi-driver -c storj-cosi-driver
    Should Not Contain    ${driver_logs}    "level":"ERROR"

    # Delete BucketAccess and BucketClaim resources.
    Kubectl    delete bucketaccess e2e-access-a e2e-access-b -n ${TEST_NS}
    Kubectl    delete bucketclaim e2e-claim-a e2e-claim-b -n ${TEST_NS}

    # Wait for buckets to be deleted.
    Wait For Bucket Gone    ${creds_a}[endpoint]    ${creds_a}[access_key]    ${creds_a}[secret_key]    ${creds_a}[bucket_name]
    Wait For Bucket Gone    ${creds_b}[endpoint]    ${creds_b}[access_key]    ${creds_b}[secret_key]    ${creds_b}[bucket_name]

    # Wait for Kubernetes resources to be removed.
    Wait For Resource Gone    bucketclaim    e2e-claim-a
    Wait For Resource Gone    bucketclaim    e2e-claim-b
