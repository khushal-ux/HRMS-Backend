package onboarding

import (
	"context"
	"strings"

	"github.com/wil/hrms/pkg/utils"
)

type ProfileService struct {
	repo   *Repository
	aesKey []byte
}

func NewProfileService(repo *Repository, aesKey []byte) *ProfileService {
	return &ProfileService{repo: repo, aesKey: append([]byte(nil), aesKey...)}
}
func lastFourDigits(value string) string {
	var digits strings.Builder

	for _, char := range value {
		if char >= '0' && char <= '9' {
			digits.WriteRune(char)
		}
	}

	result := digits.String()

	if len(result) < 4 {
		return ""
	}

	return result[len(result)-4:]
}

// GetFullProfile assembles profile data and returns only masked identity numbers.
func (s *ProfileService) GetFullProfile(ctx context.Context, employeeID string) (OnboardingProfileDTO, error) {
	profile, docs, err := s.repo.GetFullProfile(ctx, employeeID)
	if err != nil {
		return OnboardingProfileDTO{}, err
	}

	for _, doc := range docs {
		docType := strings.ToUpper(doc.DocType)
		raw := doc.DocNumber

		if docType == "AADHAAR" || docType == "PAN" {
			decoded, decryptErr := utils.AESDecrypt(raw, s.aesKey)

			if decryptErr != nil {
				profile.Identity = append(profile.Identity, IdentityProfileDTO{
					DocType:   docType,
					DocNumber: "****",
				})
				continue
			}

			raw = decoded
		}

		suffix := lastFourDigits(raw)
		masked := "****"

		if suffix != "" {
			masked += suffix
		}

		if docType == "AADHAAR" {
			masked = "XXXX-XXXX-" + suffix
			if suffix == "" {
				masked = "XXXX-XXXX-****"
			}
		}

		profile.Identity = append(profile.Identity, IdentityProfileDTO{
			DocType:   docType,
			DocNumber: masked,
		})
	}

	return profile, nil
}
