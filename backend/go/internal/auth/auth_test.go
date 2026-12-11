package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/xau-signals/go-backend/internal/config"
)

type memoryUserStore struct {
	users map[string]string
}

func (s *memoryUserStore) UserByEmail(_ context.Context, email string) (string, bool, error) {
	hash, found := s.users[email]
	return hash, found, nil
}

func (s *memoryUserStore) CreateUser(_ context.Context, email, hash, _ string) (bool, error) {
	if _, exists := s.users[email]; exists {
		return false, nil
	}
	s.users[email] = hash
	return true, nil
}

func testAuth(store *memoryUserStore, signup bool) *Authenticator {
	return New(&config.Config{
		EnableSignup: signup,
		JWTSecret:    "test-secret-long-enough-for-signing",
		JWTTTLHours:  24,
	}, store)
}

func TestRegisterCreatesViewerWithNormalizedEmail(t *testing.T) {
	store := &memoryUserStore{users: map[string]string{}}
	a := testAuth(store, true)

	if err := a.Register(context.Background(), "  Trader@Example.COM ", "gold-signal-2026"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	hash, found := store.users["trader@example.com"]
	if !found {
		t.Fatal("email was not normalized before storage")
	}
	if !VerifyPassword(hash, "gold-signal-2026") {
		t.Fatal("stored hash does not verify the password")
	}
	ok, err := a.Authenticate(context.Background(), "TRADER@example.com", "gold-signal-2026")
	if err != nil || !ok {
		t.Fatalf("Authenticate with mixed-case email: ok=%v err=%v", ok, err)
	}
}

func TestRegisterRejectsInvalidInputAndDuplicates(t *testing.T) {
	store := &memoryUserStore{users: map[string]string{}}
	a := testAuth(store, true)
	ctx := context.Background()

	tests := []struct {
		name, email, password string
		want                  error
	}{
		{"bad email", "not-an-email", "long-enough", ErrInvalidEmail},
		{"short password", "trader@example.com", "short", ErrInvalidPassword},
		{"long password", "trader@example.com", string(make([]byte, 73)), ErrInvalidPassword},
	}
	for _, tt := range tests {
		if err := a.Register(ctx, tt.email, tt.password); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if err := a.Register(ctx, "trader@example.com", "valid-password"); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := a.Register(ctx, "TRADER@example.com", "another-password"); !errors.Is(err, ErrEmailExists) {
		t.Errorf("duplicate Register: got %v, want %v", err, ErrEmailExists)
	}
}

func TestRegisterDisabledAndUnavailable(t *testing.T) {
	store := &memoryUserStore{users: map[string]string{}}
	if err := testAuth(store, false).Register(context.Background(), "trader@example.com", "valid-password"); !errors.Is(err, ErrSignupDisabled) {
		t.Fatalf("disabled signup: got %v", err)
	}
	if err := New(&config.Config{EnableSignup: true}, nil).Register(context.Background(), "trader@example.com", "valid-password"); !errors.Is(err, ErrSignupUnavailable) {
		t.Fatalf("missing store: got %v", err)
	}
}

func TestIssueAndValidate(t *testing.T) {
	a := testAuth(&memoryUserStore{users: map[string]string{}}, true)
	token, expires, err := a.Issue("trader@example.com", "viewer")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if expires.Before(time.Now()) {
		t.Fatal("token expiry is in the past")
	}
	claims, err := a.Validate(token)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if claims.Email != "trader@example.com" || claims.Role != "viewer" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if _, err := a.Validate(token + "tampered"); err == nil {
		t.Fatal("tampered token was accepted")
	}
}
