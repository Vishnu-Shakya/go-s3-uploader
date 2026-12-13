# Fix deployment 5y3c3gs3gl

## Proposed fix

Deploy the Go API using the existing Dockerfile on Amazon ECS Express Mode in `ap-southeast-2`, account `144057090277`. Use Amplify Gen 3 for the separate React frontend, built with `npm ci`, `npm run build`, and output directory `dist`. A standalone Go server executable is not a supported Amplify Gen 3 server runtime.

This is a hosting configuration change. There is no application dependency or Go syntax error to repair. Installing Go in Amplify's build shell would only get past the first failure; it would not give the deployed app a Go server runtime.

No production changes have been made. Do not push changes to the production-linked Git branch or execute resource/deployment commands until the user approves the final deployment plan.

## Evidence and code mapping

The user-supplied CloudWatch log tail reports:

```text
2026-12-11T03:53:17.414059Z - > go mod download
2026-12-11T03:53:17.416345Z - sh: line 1: go: command not found
```

Exit code 127 indicates the shell could not find the command. It fails before reading dependencies, compiling Go, authenticating users, or contacting S3.

- `go.mod` requires Go 1.24.0.
- `Makefile` target `deps` executes `go mod download`; The original `check-go` only checked for Go. It has since been updated to install a verified local Go toolchain before downloading dependencies. This addresses the missing build tool only; it does not change Amplify Gen 3 runtime support.
- `Makefile` target `build` produces `bin/server`, an executable rather than static web assets.
- `cmd/server/main.go` starts a long-running HTTP server with `ListenAndServe`.
- `Dockerfile` supplies Go in its build stage and starts the compiled executable in its runtime stage. It only applies when a container platform actually builds it; placing it in an Amplify repository does not select a Docker runtime.

Fresh CloudWatch retrieval and STS identity checks were attempted but returned `NoCredentials`. The supplied tail is evidence; complete logs, deployed commit, live settings, roles, networking, and runtime variables have not been verified. Local Docker validation also requires a running Docker daemon.

## Retrieve the missing evidence (read-only)

Authenticate the AWS CLI with an approved profile for the target account, then run:

```sh
export AWS_PROFILE=YOUR_PROFILE
export AWS_REGION=ap-southeast-2
aws sts get-caller-identity
aws logs get-log-events \
  --log-group-name /aws/amplifygen3/go-s3-uploader/build \
  --log-stream-name 5y3c3gs3gl \
  --start-from-head --output json
aws amplifygen3 deployment get \
  --app go-s3-uploader --env production --id 5y3c3gs3gl
aws amplifygen3 app get --app go-s3-uploader
```

Verify the STS account is `144057090277`. Keep outputs containing environment values private. Inspect the full deployment record before attributing its configuration to a particular Git commit.

## Prepare the backend container

From the backend repository, with Docker running:

```sh
docker build --platform linux/amd64 -t go-s3-uploader:local .
docker run --rm --env-file /path/to/backend.env -p 8080:8080 go-s3-uploader:local
# In another terminal:
curl --fail http://localhost:8080/healthz
```

For this local smoke test, the environment file needs the application configuration. In ECS, use a task role for S3 and inject secrets from Parameter Store or Secrets Manager; do not copy `.env` into the image.

`ecs-express.example.json` is a review template, not a ready-to-run deployment. Before approval:

1. Replace every `REPLACE_...` value with verified values. The S3 bucket region can differ from the service region.
2. Confirm/create an ECR repository and use an immutable image tag or digest for the verified Linux/amd64 build.
3. Supply the execution role, infrastructure role, and S3 task role. The execution role needs image pull/log access and permission to read the referenced secrets (including KMS decrypt where applicable). The task role uses the bucket-specific policy in `config/s3-iam-policy.json`.
4. Create or select actual secret parameters; the example names do not assert that these resources exist. Preserve the existing audit encryption key so historical records remain readable.
5. Verify VPC/subnets. Express Mode uses the default VPC unless `networkConfiguration` is supplied. This creates billable container/load-balancer resources.
6. Confirm image architecture `X86_64`, port `8080`, and health check `/healthz`. `/` redirects to login and is not the correct health check.
7. Set APP_URL to the shared public application origin, register its `/api/auth/callback/google` URL with Google, and allow that origin in S3 CORS.

After explicit production approval, an authorized operator can publish the reviewed image and create the new service using a filled-out copy:

```sh
aws ecs create-express-gateway-service \
  --region ap-southeast-2 \
  --cli-input-json file:///absolute/path/to/ecs-express.production.json
```

This creates a service; do not rerun it as an update command for an existing service. Future deployments should update the existing service with a reviewed image digest and configuration.

## Frontend integration before traffic cutover

The React application currently requests relative `/api/...` URLs, and the Go backend requires a matching Origin and same-origin session cookies. Serving the frontend on an Amplify domain and the API on an unrelated ECS domain without routing changes will break authentication and requests.

Use a shared public origin with `/api/*` routed to the Go service and frontend paths routed to the React static build, or serve the React build through the Go server using FRONTEND_DIR. Amplify Gen 3 does not support rewrites to external hosts; do not assume an Amplify rewrite can proxy the ECS API. A cross-origin frontend/API design would require separate code changes for credentialed requests, CORS, cookies and OAuth redirects.

Changing the Amplify app's source to the frontend requires its separate GitHub repository, which has not yet been supplied. Validate sign-in, upload, multipart upload, preview, download and sign-out in staging before production traffic moves. Publishing Go's `bin/` directory to Amplify is not a substitute.

## References

- [Amplify Gen 3 runtime and compute](https://docs.aws.amazon.com/amplify/latest/userguide/ssr-supported-features.html)
- [Amplify Gen 3 build environment and external rewrite limits](https://docs.aws.amazon.com/amplify/latest/userguide/amplify-gen3-vs-amplify-hosting.html)
- [ECS Express Mode](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/express-service-overview.html)
- [Create Express service parameters](https://docs.aws.amazon.com/cli/latest/reference/ecs/create-express-gateway-service.html)
