package middleware

import "net/http"

func RequireRole(
	requiredRole string,
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				claims, ok := ClaimsFromContext(r.Context())

				if !ok || !claims.HasRole(requiredRole) {
					writeAuthError(
						w,
						http.StatusForbidden,
						"forbidden",
					)
					return
				}

				next.ServeHTTP(w, r)
			},
		)
	}
}
