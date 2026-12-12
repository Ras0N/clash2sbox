package auth

import "testing"

func TestHashAndVerify(t *testing.T) {
	hash, err := HashPassword("secret1")
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyPassword(hash, "secret1"); err != nil {
		t.Fatalf("verify ok: %v", err)
	}
	if err := VerifyPassword(hash, "wrong"); err != ErrMismatchedPassword {
		t.Fatalf("want mismatch, got %v", err)
	}
}

func TestPasswordTooShort(t *testing.T) {
	if _, err := HashPassword("12345"); err != ErrPasswordTooShort {
		t.Fatalf("want too short, got %v", err)
	}
}
