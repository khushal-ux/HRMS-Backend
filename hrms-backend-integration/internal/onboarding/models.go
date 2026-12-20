package onboarding

import (
	"encoding/json"
	"time"
)

type VerifyRequest struct {
	Action        string `json:"action" binding:"required"`
	RejectionNote string `json:"rejection_note"`
}

type PrimaryDetailsRequest struct {
	FirstName  string `json:"first_name" binding:"required,min=1,max=100"`
	LastName   string `json:"last_name" binding:"required,min=1,max=100"`
	DOB        string `json:"dob" binding:"required"`
	Gender     string `json:"gender" binding:"required,oneof=MALE FEMALE OTHER"`
	BloodGroup string `json:"blood_group" binding:"required,oneof=A+ A- B+ B- AB+ AB- O+ O-"`
}
type EducationRequest struct {
	EducationLevel   string `json:"education_level" validate:"omitempty,oneof=high-school senior-secondary diploma undergraduate postgraduate doctorate other"`
	Degree           string `json:"degree" validate:"required,min=1,max=120"`
	Branch           string `json:"branch" validate:"required,min=1,max=120"`
	University       string `json:"university" validate:"required,min=1,max=200"`
	CGPAOrPct        string `json:"cgpa_or_pct" validate:"required,min=1,max=40"`
	YearOfJoining    int    `json:"year_of_joining" validate:"required,min=1900,max=2200"`
	YearOfCompletion int    `json:"year_of_completion" validate:"required,min=1900,max=2200"`
}
type ExperienceRequest struct {
	CompanyName      string `json:"company_name" validate:"required,min=1,max=200"`
	JobTitle         string `json:"job_title" validate:"required,min=1,max=120"`
	EmploymentType   string `json:"employment_type" validate:"required,min=1,max=60"`
	StartDate        string `json:"start_date" validate:"required"`
	EndDate          string `json:"end_date"`
	CurrentlyWorking bool   `json:"currently_working"`
	Description      string `json:"description" validate:"max=10000"`
}
type EducationDTO struct {
	ID               string `json:"id"`
	EducationLevel   string `json:"education_level"`
	Degree           string `json:"degree"`
	Branch           string `json:"branch"`
	University       string `json:"university"`
	CGPAOrPct        string `json:"cgpa_or_pct"`
	YearOfJoining    int    `json:"year_of_joining"`
	YearOfCompletion int    `json:"year_of_completion"`
}
type ExperienceDTO struct {
	ID               string  `json:"id"`
	CompanyName      string  `json:"company_name"`
	JobTitle         string  `json:"job_title"`
	EmploymentType   string  `json:"employment_type"`
	StartDate        string  `json:"start_date"`
	EndDate          *string `json:"end_date"`
	CurrentlyWorking bool    `json:"currently_working"`
	Description      string  `json:"description"`
}
type IdentityProfileDTO struct {
	DocType   string `json:"doc_type"`
	DocNumber string `json:"doc_number"`
}
type PrimaryProfileDTO struct {
	FirstName  string `json:"first_name"`
	LastName   string `json:"last_name"`
	DOB        string `json:"dob"`
	Gender     string `json:"gender"`
	BloodGroup string `json:"blood_group"`
}
type ContactProfileDTO struct {
	PersonalEmail string `json:"personal_email"`
	MobileNo      string `json:"mobile_no"`
	WorkNo        string `json:"work_no"`
}
type AddressProfileDTO struct {
	AddressType string `json:"address_type"`
	AddressLine string `json:"addressLine"`
	City        string `json:"city"`
	State       string `json:"state"`
	PostalCode  string `json:"postalCode"`
	Country     string `json:"country"`
}
type OnboardingProfileDTO struct {
	Primary    PrimaryProfileDTO    `json:"primary"`
	Contact    ContactProfileDTO    `json:"contact"`
	Addresses  []AddressProfileDTO  `json:"addresses"`
	Relations  json.RawMessage      `json:"relations"`
	Identity   []IdentityProfileDTO `json:"identity"`
	Education  []EducationDTO       `json:"education"`
	Experience []ExperienceDTO      `json:"experience"`
}
type storedIdentity struct {
	DocType   string
	DocNumber string
}
type DashboardRowDTO struct {
	EmployeeID         string   `json:"employee_id"`
	Name               string   `json:"name"`
	DaysSinceJoining   int      `json:"days_since_joining"`
	CompletionPct      int      `json:"completion_pct"`
	IncompleteSections []string `json:"incomplete_sections"`
}
type AdminDashboardDTO struct {
	Employees []DashboardRowDTO `json:"employees"`
	Total     int               `json:"total"`
	Page      int               `json:"page"`
	Limit     int               `json:"limit"`
}
type DashboardEmployee struct {
	EmployeeID  string
	FirstName   string
	LastName    string
	JoiningDate time.Time
}
