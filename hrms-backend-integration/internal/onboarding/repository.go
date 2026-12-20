package onboarding

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrEmployeeNotFound = errors.New("employee not found")

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{
		db: db,
	}
}

// Primary Info
// TODO: Add the profile fields through a new database migration.
// The current employees table only has id, created_at,
// updated_at and employee_relations.
func (r *Repository) GetPrimaryCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {
	return false, nil
}

// Education
func (r *Repository) GetEducationCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {

	query := `
		SELECT COUNT(*)
		FROM employee_education
		WHERE employee_id = $1
		AND TRIM(institution_name) <> ''
		AND TRIM(degree) <> ''
	`

	var count int

	err := r.db.QueryRow(ctx, query, employeeID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// Experience
func (r *Repository) GetExperienceCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {

	query := `
		SELECT COUNT(*)
		FROM employee_experience
		WHERE employee_id = $1
		AND TRIM(company_name) <> ''
		AND TRIM(job_title) <> ''
		AND start_date IS NOT NULL
	`

	var count int

	err := r.db.QueryRow(ctx, query, employeeID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// Address
// Both CURRENT and PERMANENT addresses are required.
func (r *Repository) GetAddressCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {

	query := `
		SELECT COUNT(DISTINCT address_type)
		FROM employee_addresses
		WHERE employee_id = $1
		AND address_type IN ('CURRENT', 'PERMANENT')
		AND TRIM(address_line1) <> ''
		AND TRIM(city) <> ''
		AND TRIM(state) <> ''
		AND TRIM(postal_code) <> ''
	`

	var count int

	err := r.db.QueryRow(ctx, query, employeeID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count == 2, nil
}

// Identity
// Identity numbers are stored encrypted in doc_number.
func (r *Repository) GetIdentityCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {

	query := `
		SELECT COUNT(*)
		FROM employee_identity_documents
		WHERE employee_id = $1
		AND doc_type IN ('AADHAAR', 'PAN', 'PASSPORT')
		AND TRIM(doc_number) <> ''
	`

	var count int

	err := r.db.QueryRow(ctx, query, employeeID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// Documents
// A document is complete only after verification.
func (r *Repository) GetDocumentsCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {

	query := `
		SELECT COUNT(*)
		FROM employee_documents
		WHERE employee_id = $1
		AND TRIM(storage_key) <> ''
		AND verification_status = 'VERIFIED'
	`

	var count int

	err := r.db.QueryRow(ctx, query, employeeID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// Assets
// TODO: Connect this method when the Assets module
// provides its repository and database schema.
func (r *Repository) GetAssetsCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {
	return false, nil
}

// Relations
// The current migration stores relations as JSONB
// in employees.employee_relations.
// This checks whether the JSON object is non-empty.
func (r *Repository) GetRelationsCompletion(
	ctx context.Context,
	employeeID string,
) (bool, error) {

	query := `
		SELECT
			employee_relations IS NOT NULL
			AND employee_relations <> '{}'::jsonb
		FROM employees
		WHERE id = $1
	`

	var completed bool

	err := r.db.QueryRow(ctx, query, employeeID).Scan(&completed)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrEmployeeNotFound
		}
		return false, err
	}

	return completed, nil
}

// Save current and permanent addresses
func saveAddresses(
	ctx context.Context,
	pool *pgxpool.Pool,
	employeeID string,
	current, permanent AddressDTO,
) error {

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin address transaction: %w", err)
	}

	defer func() {
		_ = tx.Rollback(ctx)
	}()

	var exists bool

	if err := tx.QueryRow(
		ctx,
		`SELECT EXISTS (SELECT 1 FROM employees WHERE id = $1)`,
		employeeID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check employee for addresses: %w", err)
	}

	if !exists {
		return ErrEmployeeNotFound
	}

	const upsert = `
		INSERT INTO employee_addresses
		(
			employee_id,
			address_type,
			address_line1,
			city,
			state,
			postal_code,
			country
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)

		ON CONFLICT (employee_id, address_type)
		DO UPDATE SET
			address_line1 = EXCLUDED.address_line1,
			city = EXCLUDED.city,
			state = EXCLUDED.state,
			postal_code = EXCLUDED.postal_code,
			country = EXCLUDED.country,
			updated_at = NOW()
	`

	if _, err := tx.Exec(
		ctx,
		upsert,
		employeeID,
		"CURRENT",
		current.AddressLine,
		current.City,
		current.State,
		current.PostalCode,
		current.Country,
	); err != nil {
		return fmt.Errorf("save current address: %w", err)
	}

	if _, err := tx.Exec(
		ctx,
		upsert,
		employeeID,
		"PERMANENT",
		permanent.AddressLine,
		permanent.City,
		permanent.State,
		permanent.PostalCode,
		permanent.Country,
	); err != nil {
		return fmt.Errorf("save permanent address: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit address transaction: %w", err)
	}

	return nil
}

// Save employee relations
func saveRelations(
	ctx context.Context,
	pool *pgxpool.Pool,
	employeeID string,
	relations []byte,
) error {

	tag, err := pool.Exec(
		ctx,
		`UPDATE employees
		 SET employee_relations = $1::jsonb,
		     updated_at = NOW()
		 WHERE id = $2`,
		string(relations),
		employeeID,
	)

	if err != nil {
		return fmt.Errorf("save employee relations: %w", err)
	}

	if tag.RowsAffected() == 0 {
		return ErrEmployeeNotFound
	}

	return nil
}

func (r *Repository) HRAdminOwner(ctx context.Context, employeeID string) (string, error) {
	var ownerID string
	err := r.db.QueryRow(ctx, `SELECT id::text FROM employees WHERE id=$1 AND employment_context_role='HR_ADMIN'`, employeeID).Scan(&ownerID)
	return ownerID, err
}

func (r *Repository) GetCompletion(ctx context.Context, employeeID string) (CompletionDTO, error) {
	var primary, contact, identity, addresses, relations, education, experience, documents, assets, hasRejectedDocument bool
	err := r.db.QueryRow(ctx, `SELECT
  (e.onboarding_primary_submitted AND COALESCE(e.first_name,'') <> '' AND COALESCE(e.last_name,'') <> '' AND e.dob IS NOT NULL),
  (e.onboarding_contact_submitted AND COALESCE(e.personal_email,'') <> '' AND COALESCE(e.mobile_no,'') <> ''),
  EXISTS (SELECT 1 FROM employee_identity_documents d WHERE d.employee_id=e.id),
  (SELECT COUNT(DISTINCT a.address_type)=2 FROM employee_addresses a WHERE a.employee_id=e.id),
  (e.employee_relations IS NOT NULL AND e.employee_relations <> '{}'::jsonb),
  EXISTS (SELECT 1 FROM employee_education ed WHERE ed.employee_id=e.id),
  EXISTS (SELECT 1 FROM employee_experience ex WHERE ex.employee_id=e.id),
  (EXISTS (SELECT 1 FROM employee_documents d WHERE d.employee_id=e.id)
   AND NOT EXISTS (SELECT 1 FROM employee_documents d WHERE d.employee_id=e.id AND d.verification_status='REJECTED')),
  EXISTS (SELECT 1 FROM employee_documents d WHERE d.employee_id=e.id AND d.verification_status='REJECTED'),
  NOT EXISTS (SELECT 1 FROM asset_assignments aa WHERE aa.employee_id=e.id AND aa.is_active=true AND aa.acknowledgement_status <> 'ACKNOWLEDGED')
 FROM employees e WHERE e.id=$1`, employeeID).Scan(&primary, &contact, &identity, &addresses, &relations, &education, &experience, &documents, &hasRejectedDocument, &assets)
	if err != nil {
		return CompletionDTO{}, fmt.Errorf("compute onboarding completion: %w", err)
	}
	steps := map[string]bool{"primary": primary, "contact": contact, "identity": identity, "addresses": addresses, "relations": relations, "education": education, "experience": experience, "documents": documents, "assets": assets}
	completed := 0
	for _, done := range steps {
		if done {
			completed++
		}
	}
	total := len(steps)
	return CompletionDTO{EmployeeID: employeeID, Steps: steps, CompletedSteps: completed, TotalSteps: total, Percentage: completed * 100 / total, HasRejectedDocument: hasRejectedDocument}, nil
}

func (r *Repository) UpsertPrimary(ctx context.Context, employeeID string, req PrimaryDetailsRequest) error {
	_, err := r.db.Exec(ctx, `INSERT INTO employees (id,first_name,last_name,dob,gender,blood_group,onboarding_primary_submitted)
 VALUES ($1,$2,$3,$4,$5,$6,TRUE)
 ON CONFLICT (id) DO UPDATE SET first_name=EXCLUDED.first_name,last_name=EXCLUDED.last_name,dob=EXCLUDED.dob,gender=EXCLUDED.gender,blood_group=EXCLUDED.blood_group,onboarding_primary_submitted=TRUE,updated_at=NOW()`,
		employeeID, req.FirstName, req.LastName, req.DOB, req.Gender, req.BloodGroup)
	if err != nil {
		return fmt.Errorf("save primary details: %w", err)
	}
	return nil
}

func (r *Repository) CreateEducation(ctx context.Context, employeeID string, req EducationRequest) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `INSERT INTO employee_education(employee_id,education_level,degree,branch,university,cgpa_or_pct,year_of_joining,year_of_completion)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, employeeID, req.EducationLevel, req.Degree, req.Branch, req.University, req.CGPAOrPct, req.YearOfJoining, req.YearOfCompletion).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("create education entry: %w", err)
	}
	return id, nil
}
func (r *Repository) EducationOwner(ctx context.Context, id int64) (string, error) {
	var employeeID string
	err := r.db.QueryRow(ctx, `SELECT employee_id FROM employee_education WHERE id=$1`, id).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrEmployeeNotFound
	}
	return employeeID, err
}
func (r *Repository) UpdateEducation(ctx context.Context, id int64, req EducationRequest) error {
	tag, err := r.db.Exec(ctx, `UPDATE employee_education SET education_level=$1,degree=$2,branch=$3,university=$4,cgpa_or_pct=$5,year_of_joining=$6,year_of_completion=$7,updated_at=NOW() WHERE id=$8`, req.EducationLevel, req.Degree, req.Branch, req.University, req.CGPAOrPct, req.YearOfJoining, req.YearOfCompletion, id)
	if err != nil {
		return fmt.Errorf("update education entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
func (r *Repository) DeleteEducation(ctx context.Context, id int64) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM employee_education WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete education entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
func (r *Repository) CreateExperience(ctx context.Context, employeeID string, req ExperienceRequest, start, end any) (int64, error) {
	var id int64
	err := r.db.QueryRow(ctx, `INSERT INTO employee_experience(employee_id,company_name,job_title,employment_type,start_date,end_date,currently_working,description)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, employeeID, req.CompanyName, req.JobTitle, req.EmploymentType, start, end, req.CurrentlyWorking, req.Description).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("create experience entry: %w", err)
	}
	return id, nil
}
func (r *Repository) ExperienceOwner(ctx context.Context, id int64) (string, error) {
	var employeeID string
	err := r.db.QueryRow(ctx, `SELECT employee_id FROM employee_experience WHERE id=$1`, id).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrEmployeeNotFound
	}
	return employeeID, err
}
func (r *Repository) UpdateExperience(ctx context.Context, id int64, req ExperienceRequest, start, end any) error {
	tag, err := r.db.Exec(ctx, `UPDATE employee_experience SET company_name=$1,job_title=$2,employment_type=$3,start_date=$4,end_date=$5,currently_working=$6,description=$7,updated_at=NOW() WHERE id=$8`, req.CompanyName, req.JobTitle, req.EmploymentType, start, end, req.CurrentlyWorking, req.Description, id)
	if err != nil {
		return fmt.Errorf("update experience entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
func (r *Repository) DeleteExperience(ctx context.Context, id int64) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM employee_experience WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete experience entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (r *Repository) GetFullProfile(ctx context.Context, employeeID string) (OnboardingProfileDTO, []storedIdentity, error) {
	profile := OnboardingProfileDTO{Addresses: []AddressProfileDTO{}, Identity: []IdentityProfileDTO{}, Education: []EducationDTO{}, Experience: []ExperienceDTO{}}
	var relations []byte
	err := r.db.QueryRow(ctx, `SELECT
 COALESCE(first_name,''),
 COALESCE(last_name,''),
 CASE WHEN onboarding_primary_submitted THEN COALESCE(to_char(dob,'YYYY-MM-DD'),'') ELSE '' END,
 CASE WHEN onboarding_primary_submitted THEN COALESCE(gender,'') ELSE '' END,
 CASE WHEN onboarding_primary_submitted THEN COALESCE(blood_group,'') ELSE '' END,
 COALESCE(personal_email,''),
 CASE WHEN onboarding_contact_submitted THEN COALESCE(mobile_no,'') ELSE '' END,
 CASE WHEN onboarding_contact_submitted THEN COALESCE(work_no,'') ELSE '' END,
 COALESCE(employee_relations,'{}'::jsonb)
 FROM employees WHERE id=$1`, employeeID).Scan(&profile.Primary.FirstName, &profile.Primary.LastName, &profile.Primary.DOB, &profile.Primary.Gender, &profile.Primary.BloodGroup, &profile.Contact.PersonalEmail, &profile.Contact.MobileNo, &profile.Contact.WorkNo, &relations)
	if err != nil {
		return profile, nil, fmt.Errorf("load employee profile: %w", err)
	}
	profile.Relations = relations
	addressRows, err := r.db.Query(ctx, `SELECT address_type,address_line1,city,state,postal_code,country FROM employee_addresses WHERE employee_id=$1 ORDER BY address_type`, employeeID)
	if err != nil {
		return profile, nil, fmt.Errorf("load profile addresses: %w", err)
	}
	for addressRows.Next() {
		var item AddressProfileDTO
		if err := addressRows.Scan(&item.AddressType, &item.AddressLine, &item.City, &item.State, &item.PostalCode, &item.Country); err != nil {
			addressRows.Close()
			return profile, nil, fmt.Errorf("scan profile address: %w", err)
		}
		profile.Addresses = append(profile.Addresses, item)
	}
	if err := addressRows.Err(); err != nil {
		addressRows.Close()
		return profile, nil, fmt.Errorf("iterate profile addresses: %w", err)
	}
	addressRows.Close()
	identityRows, err := r.db.Query(ctx, `SELECT doc_type,doc_number FROM employee_identity_documents WHERE employee_id=$1 ORDER BY doc_type`, employeeID)
	if err != nil {
		return profile, nil, fmt.Errorf("load profile identity documents: %w", err)
	}
	documents := make([]storedIdentity, 0)
	for identityRows.Next() {
		var item storedIdentity
		if err := identityRows.Scan(&item.DocType, &item.DocNumber); err != nil {
			identityRows.Close()
			return profile, nil, fmt.Errorf("scan identity document: %w", err)
		}
		documents = append(documents, item)
	}
	if err := identityRows.Err(); err != nil {
		identityRows.Close()
		return profile, nil, fmt.Errorf("iterate identity documents: %w", err)
	}
	identityRows.Close()
	eduRows, err := r.db.Query(ctx, `SELECT id::text,education_level,degree,branch,university,cgpa_or_pct,year_of_joining,year_of_completion FROM employee_education WHERE employee_id=$1 ORDER BY year_of_completion DESC,id`, employeeID)
	if err != nil {
		return profile, nil, fmt.Errorf("load profile education: %w", err)
	}
	for eduRows.Next() {
		var item EducationDTO
		if err := eduRows.Scan(&item.ID, &item.EducationLevel, &item.Degree, &item.Branch, &item.University, &item.CGPAOrPct, &item.YearOfJoining, &item.YearOfCompletion); err != nil {
			eduRows.Close()
			return profile, nil, fmt.Errorf("scan education entry: %w", err)
		}
		profile.Education = append(profile.Education, item)
	}
	if err := eduRows.Err(); err != nil {
		eduRows.Close()
		return profile, nil, fmt.Errorf("iterate education entries: %w", err)
	}
	eduRows.Close()
	expRows, err := r.db.Query(ctx, `SELECT id::text,company_name,job_title,employment_type,to_char(start_date,'YYYY-MM-DD'),COALESCE(to_char(end_date,'YYYY-MM-DD'),''),currently_working,description FROM employee_experience WHERE employee_id=$1 ORDER BY start_date DESC,id`, employeeID)
	if err != nil {
		return profile, nil, fmt.Errorf("load profile experience: %w", err)
	}
	for expRows.Next() {
		var item ExperienceDTO
		var endDate string
		if err := expRows.Scan(&item.ID, &item.CompanyName, &item.JobTitle, &item.EmploymentType, &item.StartDate, &endDate, &item.CurrentlyWorking, &item.Description); err != nil {
			expRows.Close()
			return profile, nil, fmt.Errorf("scan experience entry: %w", err)
		}
		if endDate != "" {
			item.EndDate = &endDate
		}
		profile.Experience = append(profile.Experience, item)
	}
	if err := expRows.Err(); err != nil {
		expRows.Close()
		return profile, nil, fmt.Errorf("iterate experience entries: %w", err)
	}
	expRows.Close()
	return profile, documents, nil
}

// dashboard

func (r *Repository) GetDashboardEmployees(
	ctx context.Context,
	limit int,
	offset int,
) ([]DashboardEmployee, error) {

	query := `
    SELECT
        id,
        first_name,
        last_name,
        created_at
    FROM employees
    ORDER BY created_at DESC
`

	var (
		rows pgx.Rows
		err  error
	)

	if limit > 0 {
		query += ` LIMIT $1 OFFSET $2`
		rows, err = r.db.Query(ctx, query, limit, offset)
	} else {
		rows, err = r.db.Query(ctx, query)
	}

	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var employees []DashboardEmployee

	for rows.Next() {
		var emp DashboardEmployee
		var firstName, lastName sql.NullString

		err := rows.Scan(
			&emp.EmployeeID,
			&firstName,
			&lastName,
			&emp.JoiningDate,
		)
		if err != nil {
			return nil, err
		}

		emp.FirstName = firstName.String
		emp.LastName = lastName.String
		employees = append(employees, emp)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return employees, nil
}
