# Cloudroom Go server

Go 1.24+ backend for the Cloudroom React S3 workspace. Includes Google OAuth with PKCE, encrypted sessions, S3-compatible storage, signed uploads/downloads, multipart uploads, and encrypted authentication audit records. The AWS SDK for DynamoDB is installed for future integration.

## Run

```sh
cp .env.example .env
# Configure S3, Google OAuth, SESSION_SECRET and AUTH_AUDIT_ENCRYPTION_KEY.
go mod download
go run ./cmd/server -env .env
```

In the original Go/React monorepo, `go run ./cmd/server` loads `../.env` by default. Existing environment variables override file settings.

Set `APP_URL` to the browser-facing origin. Register `APP_URL/api/auth/callback/google` with Google. Generate separate secrets with `openssl rand -hex 32`; retain the original audit key when migrating existing records. All verified Google accounts share the configured bucket.

The React frontend is a separate application. During development it proxies `/api` to port 8080. For production, set `FRONTEND_DIR` to the React build output or route frontend/API requests through a shared HTTPS origin. This repository does not include the React source or build output.

## Makefile commands

```sh
make               # Download dependencies, run race tests, build bin/server
make run           # Download dependencies, build, and start the server
make start         # Start a previously built server
make help          # Show all targets
```

`make` requires Go 1.24+ and the Go race detector requires a C compiler. It does not install a missing Go toolchain. For the hosting dashboard, use:

| Setting | Command |
| --- | --- |
| Install | `make install` |
| Build | `make build` |
| Start | `make start` |

The host must provide both Go and Make during the build. Environment variables entered in the dashboard are read directly; an `.env` file is optional. Local commands prefer `.env` in this directory, then `../.env` in the fullstack workspace. Override with `make run ENV_FILE=/path/to/.env`.

If Go is unavailable but Docker is installed:

```sh
make docker-build
make docker-run ENV_FILE=.env PORT=8080
```

The Docker build installs the Go toolchain inside its build image. On a Docker-capable hosting platform, select the repository's `Dockerfile` and set environment variables in the dashboard; manual install/build/start commands are unnecessary.

## Verify and build

```sh
go test -race ./...
go build -o bin/server ./cmd/server
go run ./cmd/check                 # Requires the running server
go run ./cmd/check -s3 -env .env   # Also checks S3 listing, read-only
go run ./cmd/audit -env .env       # Prints decrypted login history locally
```

Keep the S3 bucket private. Permit the frontend origin in bucket CORS for GET, PUT and HEAD, and expose ETag for multipart uploads. Grant ListBucket, GetObject, PutObject and AbortMultipartUpload as appropriate. Enable lifecycle cleanup of abandoned multipart uploads.

Server credentials remain in environment variables. `.env` files and compiled binaries are excluded from Git. API mutations validate the browser Origin; storage APIs require a Google session. `/healthz` provides process liveness.

## GitHub and container deployment

This directory is an independent Git repository. GitHub Actions runs Go race tests and builds on pushes and pull requests.

```sh
docker build -t cloudroom-backend .
docker run --env-file .env -p 8080:8080 cloudroom-backend
```

The server container contains only the API. Serve the React build separately with the same-origin routing described above, or mount its build output and set FRONTEND_DIR. The container reads backend settings from environment variables. AWS deployment will be added after choosing hosting resources and the GitHub OIDC role.
