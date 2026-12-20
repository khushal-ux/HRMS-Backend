# Database migrations

Run migrations from the backend repository root:

```sh
go run ./cmd/migrate
```

The command loads `.env`, connects using `DB_*` settings, and applies embedded `*.up.sql` files using the dependency order in `runner.go`. In particular, the expense category table is created before claims, claims before expense items and advances, and the category seed runs after the category table. Applied filenames are recorded in `schema_migrations`; later runs skip them. Each migration and its tracking row are committed in one transaction. The runner does not use Docker Compose.

`001_employees.up.sql` creates the minimal UUID employee table required by onboarding. If you already have an employee table with a different key type or structure, adjust that migration and the onboarding foreign key to match your schema before running it. The two `003_*.up.sql` files add contact fields and identity document storage.

`008_onboarding_dob.up.sql` ensures the onboarding `dob` column exists and copies existing values from `date_of_birth` when needed.

`014_onboarding_education_level.up.sql` adds the education level selected in the onboarding form to employee education records.

Configure the database and `AES_KEY` in `.env`, run `go run ./cmd/migrate`, then start the server with `go run ./cmd/server`. Create an employee row before testing onboarding requests; employee creation and authentication endpoints are not implemented yet.
