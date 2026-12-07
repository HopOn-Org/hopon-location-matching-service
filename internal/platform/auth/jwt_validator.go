package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

var ErrInvalidToken = errors.New("invalid access token")

type RealmAccess struct {
	Roles []string `json:"roles"`
}

type Claims struct {
	jwt.RegisteredClaims

	AuthorizedParty string                 `json:"azp"`
	TokenType       string                 `json:"typ"`
	RealmAccess     RealmAccess            `json:"realm_access"`
	ResourceAccess  map[string]RealmAccess `json:"resource_access"`
}

func (c *Claims) HasRole(role string) bool {
	for _, assigned := range c.RealmAccess.Roles {
		if assigned == role {
			return true
		}
	}
	return false
}

type Validator struct {
	keys          keyfunc.Keyfunc
	issuer        string
	audience      string
	allowedClient string
}

func (c *Claims) HasRoleForAudience(role, audience string) bool {
	if c.HasRole(role) {
		return true
	}
	for _, r := range c.ResourceAccess[audience].Roles {
		if r == role {
			return true
		}
	}
	return false
}

func NewValidator(
	ctx context.Context,
	issuer string,
	jwksURL string,
	audience string,
	allowedClient string,
) (*Validator, error) {
	if issuer == "" || jwksURL == "" ||
		audience == "" || allowedClient == "" {
		return nil, fmt.Errorf(
			"Keycloak validator configuration is incomplete",
		)
	}

	keys, err := keyfunc.NewDefaultCtx(
		ctx,
		[]string{jwksURL},
	)
	if err != nil {
		return nil, fmt.Errorf(
			"initialize Keycloak JWKS: %w",
			err,
		)
	}

	return &Validator{
		keys:          keys,
		issuer:        issuer,
		audience:      audience,
		allowedClient: allowedClient,
	}, nil
}

func (v *Validator) Validate(
	ctx context.Context,
	rawToken string,
) (*Claims, error) {
	claims := &Claims{}

	token, err := jwt.ParseWithClaims(
		rawToken,
		claims,
		v.keys.KeyfuncCtx(ctx),
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(15*time.Second),
	)

	if err != nil || token == nil || !token.Valid {
		return nil, ErrInvalidToken
	}

	if claims.Subject == "" ||
		claims.IssuedAt == nil ||
		claims.TokenType != "Bearer" ||
		claims.AuthorizedParty != v.allowedClient {
		return nil, ErrInvalidToken
	}

	return claims, nil
}
