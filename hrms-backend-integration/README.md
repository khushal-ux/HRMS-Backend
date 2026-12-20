# HRMS Backend

A Go backend for the HRMS project. The server uses Gin for HTTP routing, Zap for structured logging, and PostgreSQL for persistence.

## Requirements

- Docker Desktop (or Docker Engine) with the Docker Compose plugin
- Go 1.27.4 or newer

## Configure the database

The repository includes a PostgreSQL 16 Docker image setup. Copy the example settings, then start the database:

    cp .env.example .env
    docker compose up -d db

The `.env` values configure both the local database container and the Go application. The defaults are for local development only; `.env` is ignored by Git, so never commit real credentials. Wait for the database health check with `docker compose ps`. To stop the database, run `docker compose down`; its data remains in the named Docker volume. To delete the local database and all its data, run `docker compose down -v`.

The database currently starts empty. Apply the schema migrations before starting the feature APIs:

    go run ./cmd/migrate

The migration runner uses the dependency ordering in `migrations/runner.go` and records applied migration names in `schema_migrations`.

Receipt upload is optional. Set `S3_BUCKET` and `AWS_REGION` to enable it. The AWS SDK uses its default credential provider chain (for example, an IAM role or shared AWS configuration); do not put AWS keys in this repository. `S3_ENDPOINT` can point to an S3-compatible service.

## Run the server

    go run ./cmd/server

The app verifies its PostgreSQL connection before serving requests. It exits if required configuration is missing or the database cannot be reached.

Check the health endpoint:

    curl http://localhost:8080/healthz

Expected response:

    {"status":"ok"}

Check database readiness:

    curl http://localhost:8080/readyz

This endpoint returns `{"status":"ok"}` when PostgreSQL responds, or HTTP 503 while it is unavailable.

## Project structure

    cmd/server/                Application entry point
    internal/attendance/       Attendance handler, service, and repository
    internal/leave/            Leave handler, service, and repository
    internal/onboarding/       Onboarding handler, service, and repository
    internal/expenses/         Expense handler, service, and repository
    internal/assets/           Asset handler, service, and repository
    internal/handlers/         Shared HTTP handlers, including health
    internal/routes/           Gin route and middleware registration
    pkg/config/                Environment settings and validation
    pkg/db/                    PostgreSQL connection pool
    pkg/middleware/            Error handling, recovery, and request logging
    pkg/utils/                 Shared JSON response helpers
    migrations/                SQL schema changes

Feature code will follow the handler -> service -> repository -> database flow. The feature layer files currently provide structure only.
