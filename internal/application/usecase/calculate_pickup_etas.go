package usecase

import (
	"context"
	"errors"
	"fmt"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

var (
	ErrETAProviderMissing = errors.New("pickup ETA provider is not configured")
	ErrInvalidETAInput    = errors.New("invalid pickup ETA input")
	ErrInvalidETAResult   = errors.New("invalid pickup ETA provider result")
)

const MaxPickupETACandidates = 50

type CalculatePickupETAs struct{ provider ports.ETAProvider }

func NewCalculatePickupETAs(provider ports.ETAProvider) *CalculatePickupETAs {
	return &CalculatePickupETAs{provider: provider}
}

func (u *CalculatePickupETAs) Execute(ctx context.Context, pickup domain.GeoPoint, candidates []domain.MatchingCandidate) ([]domain.MatchingCandidate, error) {
	if u == nil || u.provider == nil {
		return nil, ErrETAProviderMissing
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pickup.Validate() != nil || len(candidates) > MaxPickupETACandidates {
		return nil, ErrInvalidETAInput
	}
	enriched := make([]domain.MatchingCandidate, len(candidates))
	copy(enriched, candidates)
	origins := make([]domain.GeoPoint, len(candidates))
	for i, candidate := range candidates {
		if candidate.DriverID == "" || candidate.Point.Validate() != nil {
			return nil, fmt.Errorf("candidate %d: %w", i, ErrInvalidETAInput)
		}
		origins[i] = candidate.Point
		enriched[i].PickupETASeconds = nil
		enriched[i].PickupRoadDistanceMeters = nil
	}
	if len(origins) == 0 {
		return enriched, nil
	}
	routes, err := u.provider.ComputePickupETAs(ctx, origins, pickup)
	if err != nil {
		return nil, fmt.Errorf("compute pickup ETAs: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(routes) != len(enriched) {
		return nil, ErrInvalidETAResult
	}
	for i, route := range routes {
		if !route.Available {
			continue
		}
		if route.DurationSeconds < 0 || route.DistanceMeters < 0 {
			return nil, fmt.Errorf("route %d: %w", i, ErrInvalidETAResult)
		}
		seconds, distance := route.DurationSeconds, route.DistanceMeters
		enriched[i].PickupETASeconds = &seconds
		enriched[i].PickupRoadDistanceMeters = &distance
	}
	return enriched, nil
}
