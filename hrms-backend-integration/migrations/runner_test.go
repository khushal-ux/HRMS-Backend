package migrations

import "testing"

func TestExpenseMigrationsFollowDependencies(t *testing.T) {
	ordered := []string{
		"004_expense_categories.up.sql",
		"004_expense_claims.up.sql",
		"004_expense_items.up.sql",
		"004_expense_advances.up.sql",
		"004_categories_seed.up.sql",
	}
	for i := 1; i < len(ordered); i++ {
		if migrationOrder(ordered[i-1]) >= migrationOrder(ordered[i]) {
			t.Fatalf("migration %s must run before %s", ordered[i-1], ordered[i])
		}
	}
}

func TestOnboardingDOBMigrationRunsAfterExistingMigrations(t *testing.T) {
	migration := "008_onboarding_dob.up.sql"
	for _, earlier := range []string{
		"003_employees.up.sql",
		"007_leave_cancellation_audit.up.sql",
	} {
		if migrationOrder(migration) <= migrationOrder(earlier) {
			t.Fatalf("migration %s must run after %s", migration, earlier)
		}
	}
}

func TestEducationLevelMigrationRunsAfterEducationTable(t *testing.T) {
	migration := "014_onboarding_education_level.up.sql"
	for _, earlier := range []string{
		"003_education.up.sql",
		"013_onboarding_submission_flags.up.sql",
	} {
		if migrationOrder(migration) <= migrationOrder(earlier) {
			t.Fatalf("migration %s must run after %s", migration, earlier)
		}
	}
}
