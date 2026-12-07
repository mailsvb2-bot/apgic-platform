package identity

import "testing"

func TestAccountPasswordHash(t *testing.T) {
	hash, err := HashAccountPassword("correct-horse-123")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyAccountPassword("correct-horse-123", hash) || VerifyAccountPassword("wrong-password", hash) {
		t.Fatal("password verification mismatch")
	}
	if VerifyAccountPassword("correct-horse-123", "$argon2id$v=19$m=999999,t=3,p=1$bad$bad") {
		t.Fatal("accepted unbounded hash")
	}
	if _, err := HashAccountPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
}
