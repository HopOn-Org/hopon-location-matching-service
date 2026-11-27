package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"hopon-location-matching-service/internal/platform/auth"
)

type claimsContextKey struct{}

func Authenticate(
	validator *auth.Validator,
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				values := r.Header.Values("Authorization")

				if len(values) != 1 {
					unauthorized(w)
					return
				}

				parts := strings.Fields(values[0])

				if len(parts) != 2 ||
					!strings.EqualFold(parts[0], "Bearer") ||
					parts[1] == "" {
					unauthorized(w)
					return
				}

				claims, err := validator.Validate(
					r.Context(),
					parts[1],
				)
				if err != nil {
					unauthorized(w)
					return
				}

				ctx := context.WithValue(
					r.Context(),
					claimsContextKey{},
					claims,
				)

				next.ServeHTTP(w, r.WithContext(ctx))
			},
		)
	}
}

func ClaimsFromContext(
	ctx context.Context,
) (*auth.Claims, bool) {
	claims, ok := ctx.Value(
		claimsContextKey{},
	).(*auth.Claims)

	return claims, ok && claims != nil
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set(
		"WWW-Authenticate",
		`Bearer realm="hopon"`,
	)
	writeAuthError(
		w,
		http.StatusUnauthorized,
		"unauthorized",
	)
}

func writeAuthError(
	w http.ResponseWriter,
	status int,
	message string,
) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(
		map[string]string{"error": message},
	)
}
