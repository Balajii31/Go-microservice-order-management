package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPasswordHashAndCheck(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if hash == "correct horse battery staple" || !strings.HasPrefix(hash, "$2") {
		t.Fatalf("expected bcrypt hash, got %q", hash)
	}
	if !CheckPassword(hash, "correct horse battery staple") {
		t.Fatal("correct password rejected")
	}
	if CheckPassword(hash, "wrong password") {
		t.Fatal("wrong password accepted")
	}
}

func TestJWTSignAndVerify(t *testing.T) {
	id := uuid.New()
	token, err := IssueToken("test-secret", id, "a@example.com", RoleAdmin, time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	claims, err := ParseToken("test-secret", token)
	if err != nil {
		t.Fatalf("ParseToken: %v", err)
	}
	if claims.UserID != id || claims.Email != "a@example.com" || claims.Role != RoleAdmin {
		t.Fatalf("claims mismatch: %+v", claims)
	}
}

func TestJWTWrongSecretRejected(t *testing.T) {
	token, err := IssueToken("secret-one", uuid.New(), "a@example.com", RoleCustomer, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken("secret-two", token); err == nil {
		t.Fatal("token verified with wrong secret")
	}
}

func TestJWTExpiredRejected(t *testing.T) {
	token, err := IssueToken("test-secret", uuid.New(), "a@example.com",
		RoleCustomer, -time.Minute) // already expired
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseToken("test-secret", token); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestJWTTamperedRejected(t *testing.T) {
	token, err := IssueToken("test-secret", uuid.New(), "a@example.com", RoleCustomer, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	parts[1] += "x" // tamper with payload
	if _, err := ParseToken("test-secret", strings.Join(parts, ".")); err == nil {
		t.Fatal("tampered token accepted")
	}
}
