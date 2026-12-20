package onboarding

import (
	"testing"

	"github.com/go-playground/validator/v10"
)

func TestVerificationValues(t *testing.T) {
	tests := []struct {
		action string
		status string
		event  string
		valid  bool
	}{
		{action: " verify ", status: "VERIFIED", event: EventDocVerified, valid: true},
		{action: "REJECT", status: "REJECTED", event: EventDocRejected, valid: true},
		{action: "approve", valid: false},
	}

	for _, tt := range tests {
		status, event, valid := verificationValues(tt.action)
		if status != tt.status || event != tt.event || valid != tt.valid {
			t.Errorf("verificationValues(%q) = (%q, %q, %t), want (%q, %q, %t)", tt.action, status, event, valid, tt.status, tt.event, tt.valid)
		}
	}
}

func TestEducationLevelValidation(t *testing.T) {
	validate := validator.New()
	request := EducationRequest{
		EducationLevel:   "undergraduate",
		Degree:           "B.Tech",
		Branch:           "CSE",
		University:       "IIT Delhi",
		CGPAOrPct:        "9.0",
		YearOfJoining:    2014,
		YearOfCompletion: 2018,
	}

	if err := validate.Struct(request); err != nil {
		t.Fatalf("valid education level should pass validation: %v", err)
	}

	request.EducationLevel = "graduate"
	if err := validate.Struct(request); err == nil {
		t.Fatal("unsupported education level should fail validation")
	}

	request.EducationLevel = ""
	if err := validate.Struct(request); err != nil {
		t.Fatalf("legacy requests without an education level should pass validation: %v", err)
	}
}

func TestGetIncompleteSectionsUsesCompletionStepKeys(t *testing.T) {
	steps := map[string]bool{
		"primary":    true,
		"contact":    true,
		"identity":   true,
		"addresses":  true,
		"relations":  true,
		"education":  true,
		"experience": true,
		"documents":  true,
		"assets":     true,
	}

	if incomplete := getIncompleteSections(steps); len(incomplete) != 0 {
		t.Fatalf("complete steps should have no incomplete sections, got %v", incomplete)
	}

	steps["addresses"] = false
	steps["documents"] = false
	incomplete := getIncompleteSections(steps)
	if len(incomplete) != 2 || incomplete[0] != "Address" || incomplete[1] != "Documents" {
		t.Fatalf("incomplete sections = %v, want [Address Documents]", incomplete)
	}
}
