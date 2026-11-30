package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/microvm-registry/microvm-registry/internal/database"
)

type Principal struct{ Subject, Namespace, Role, HostID string }
type contextKey struct{}

func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(Principal)
	return p, ok
}

func Middleware(pool *pgxpool.Pool, next http.Handler, public func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if public != nil && public(r) {
			next.ServeHTTP(w, r)
			return
		}
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") || len(header) <= 7 {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		var p Principal
		var revoked *time.Time
		var expires *time.Time
		err := pool.QueryRow(r.Context(), `SELECT subject,namespace,role,COALESCE(host_id,''),expires_at,revoked_at FROM api_tokens WHERE token_hash=$1`, database.TokenHash(token)).Scan(&p.Subject, &p.Namespace, &p.Role, &p.HostID, &expires, &revoked)
		if err != nil || revoked != nil || expires != nil && time.Now().After(*expires) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), contextKey{}, p)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message}})
}

func CreateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return "mvr_" + base64.RawURLEncoding.EncodeToString(b), nil
}

func RequireRole(p Principal, roles ...string) error {
	for _, r := range roles {
		if p.Role == r || p.Role == "owner" {
			return nil
		}
	}
	return errors.New("forbidden")
}
