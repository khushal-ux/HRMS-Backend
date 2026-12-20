package auth

import "testing"

func TestVerifySeedPasswordHash(t *testing.T) {
	const seedHash = "$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu"
	if !verifyPassword(seedHash, "Welcome@123") {
		t.Fatal("expected seed bcrypt hash to verify Welcome@123")
	}
	if verifyPassword(seedHash, "wrong-password") {
		t.Fatal("expected wrong password to fail verification")
	}
}
