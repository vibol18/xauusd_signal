// Package auth verifies dashboard credentials and issues/validates HS256 JWTs.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/xau-signals/go-backend/internal/config"
	"golang.org/x/crypto/bcrypt"
)

// UserStore is the optional database fallback for dashboard credentials.
type UserStore interface {
	UserByEmail(ctx context.Context, email string) (hash string, found bool, err error)
}

// UserCreator is implemented by stores that can persist new dashboard users.
type UserCreator interface {
	CreateUser(ctx context.Context, email, hash, role string) (created bool, err error)
}

// Registration errors are mapped to HTTP status codes by the API layer.
var (
	ErrSignupDisabled    = errors.New("auth: signup is disabled")
	ErrSignupUnavailable = errors.New("auth: user registration is unavailable")
	ErrEmailExists       = errors.New("auth: email already registered")
	ErrInvalidEmail      = errors.New("auth: a valid email address is required")
	ErrInvalidPassword   = errors.New("auth: password must be 8 to 72 characters")
)

// Claims is the JWT payload.
type Claims struct {
	Email string `json:"email"`
	Role  string `json:"role"`
	jwt.RegisteredClaims
}

// Authenticator ties credential verification and token handling together.
type Authenticator struct {
	cfg   *config.Config
	store UserStore
}

// New creates an authenticator.
func New(cfg *config.Config, store UserStore) *Authenticator {
	return &Authenticator{cfg: cfg, store: store}
}

// HashPassword creates a bcrypt hash with the default production cost.
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

// VerifyPassword checks a plaintext password against a bcrypt hash.
func VerifyPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// NormalizeEmail canonicalises addresses so login and registration agree.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validEmail(email string) bool {
	if len(email) < 3 || len(email) > 254 || strings.Count(email, "@") != 1 {
		return false
	}
	at := strings.IndexByte(email, '@')
	local, domain := email[:at], email[at+1:]
	if local == "" || len(domain) < 3 || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	if strings.ContainsAny(email, " \t\r\n,") {
		return false
	}
	return true
}

// Register validates a new account, hashes its password and persists it as a
// viewer. It never issues a token; the API layer does that after success.
func (a *Authenticator) Register(ctx context.Context, email, password string) error {
	if a == nil || a.cfg == nil || !a.cfg.EnableSignup {
		return ErrSignupDisabled
	}
	email = NormalizeEmail(email)
	if !validEmail(email) {
		return ErrInvalidEmail
	}
	// bcrypt silently truncates beyond 72 bytes; reject instead of weakening it.
	if len(password) < 8 || len(password) > 72 {
		return ErrInvalidPassword
	}
	if strings.EqualFold(email, a.cfg.DashboardUser) {
		return ErrEmailExists
	}
	creator, ok := a.store.(UserCreator)
	if !ok {
		return ErrSignupUnavailable
	}
	hash, err := HashPassword(password)
	if err != nil {
		return fmt.Errorf("auth: hash password: %w", err)
	}
	created, err := creator.CreateUser(ctx, email, hash, "viewer")
	if err != nil {
		return fmt.Errorf("auth: create user: %w", err)
	}
	if !created {
		return ErrEmailExists
	}
	return nil
}

// Authenticate checks environment credentials first, then the database.
func (a *Authenticator) Authenticate(ctx context.Context, email, password string) (bool, error) {
	if a == nil || a.cfg == nil || email == "" || password == "" {
		return false, nil
	}
	email = NormalizeEmail(email)
	if strings.EqualFold(email, a.cfg.DashboardUser) && a.cfg.DashboardPasswordHash != "" {
		return VerifyPassword(a.cfg.DashboardPasswordHash, password), nil
	}
	if a.store == nil {
		return false, nil
	}
	hash, found, err := a.store.UserByEmail(ctx, email)
	if err != nil {
		return false, fmt.Errorf("auth: user lookup: %w", err)
	}
	if !found {
		return false, nil
	}
	return VerifyPassword(hash, password), nil
}

// Issue signs a new JWT and returns the token and its expiry.
func (a *Authenticator) Issue(email, role string) (string, time.Time, error) {
	if a == nil || a.cfg == nil || a.cfg.JWTSecret == "" {
		return "", time.Time{}, errors.New("auth: JWT secret is not configured")
	}
	expires := time.Now().UTC().Add(time.Duration(a.cfg.JWTTTLHours) * time.Hour)
	now := time.Now().UTC()
	claims := Claims{
		Email: email,
		Role:  role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   email,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
			Issuer:    "xau-signals-go-backend",
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(a.cfg.JWTSecret))
	return signed, expires, err
}

// Validate verifies signature, algorithm and expiry.
func (a *Authenticator) Validate(tokenString string) (*Claims, error) {
	if a == nil || a.cfg == nil {
		return nil, errors.New("auth: not configured")
	}
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, errors.New("auth: unexpected signing method")
		}
		return []byte(a.cfg.JWTSecret), nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, err
	}
	if !token.Valid {
		return nil, errors.New("auth: invalid token")
	}
	return claims, nil
}

// Middleware protects routes with Bearer JWT authentication.
func (a *Authenticator) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		parts := strings.Fields(header)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing bearer token"})
			return
		}
		claims, err := a.Validate(parts[1])
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired token"})
			return
		}
		c.Set("email", claims.Email)
		c.Set("role", claims.Role)
		c.Set("claims", claims)
		c.Next()
	}
}
