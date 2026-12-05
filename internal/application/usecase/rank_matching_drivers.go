package usecase

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"hopon-location-matching-service/internal/domain"
)

var (
	ErrInvalidRankingInput  = errors.New("invalid driver ranking input")
	ErrNoRoutableCandidates = errors.New("no candidates have a usable pickup ETA")
)

const (
	MaxRankingCandidates = 50
	DefaultRankingLimit  = 10
)

// RankMatchingDriversInput accepts the candidates enriched in Step 10.2.
// A zero Limit uses DefaultRankingLimit.
type RankMatchingDriversInput struct {
	Candidates []domain.MatchingCandidate
	Limit      int
}

type RankMatchingDriversResult struct {
	Candidates      []domain.MatchingCandidate
	UnroutableCount int
}

type RankMatchingDrivers struct{}

func NewRankMatchingDrivers() *RankMatchingDrivers { return &RankMatchingDrivers{} }

func (u *RankMatchingDrivers) Execute(ctx context.Context, input RankMatchingDriversInput) (RankMatchingDriversResult, error) {
	result := RankMatchingDriversResult{Candidates: make([]domain.MatchingCandidate, 0)}
	if u == nil || input.Limit < 0 || input.Limit > MaxRankingCandidates || len(input.Candidates) > MaxRankingCandidates {
		return result, ErrInvalidRankingInput
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	limit := input.Limit
	if limit == 0 {
		limit = DefaultRankingLimit
	}
	seen := make(map[string]struct{}, len(input.Candidates))
	for i, candidate := range input.Candidates {
		if err := ctx.Err(); err != nil {
			return RankMatchingDriversResult{}, err
		}
		if strings.TrimSpace(candidate.DriverID) == "" || strings.TrimSpace(candidate.VehicleID) == "" || strings.TrimSpace(candidate.VehicleType) == "" || candidate.Point.Validate() != nil || math.IsNaN(candidate.DistanceMeters) || math.IsInf(candidate.DistanceMeters, 0) || candidate.DistanceMeters < 0 {
			return RankMatchingDriversResult{}, fmt.Errorf("candidate %d: %w", i, ErrInvalidRankingInput)
		}
		if _, exists := seen[candidate.DriverID]; exists {
			return RankMatchingDriversResult{}, fmt.Errorf("duplicate candidate %d: %w", i, ErrInvalidRankingInput)
		}
		seen[candidate.DriverID] = struct{}{}
		if candidate.PickupETASeconds == nil && candidate.PickupRoadDistanceMeters == nil {
			result.UnroutableCount++
			continue
		}
		if candidate.PickupETASeconds == nil || candidate.PickupRoadDistanceMeters == nil || *candidate.PickupETASeconds < 0 || *candidate.PickupRoadDistanceMeters < 0 {
			return RankMatchingDriversResult{}, fmt.Errorf("candidate %d has inconsistent route data: %w", i, ErrInvalidRankingInput)
		}
		eta, roadDistance := *candidate.PickupETASeconds, *candidate.PickupRoadDistanceMeters
		candidate.PickupETASeconds = &eta
		candidate.PickupRoadDistanceMeters = &roadDistance
		result.Candidates = append(result.Candidates, candidate)
	}
	if len(result.Candidates) == 0 && len(input.Candidates) > 0 {
		return result, ErrNoRoutableCandidates
	}
	sort.Slice(result.Candidates, func(i, j int) bool {
		a, b := result.Candidates[i], result.Candidates[j]
		if *a.PickupETASeconds != *b.PickupETASeconds {
			return *a.PickupETASeconds < *b.PickupETASeconds
		}
		if *a.PickupRoadDistanceMeters != *b.PickupRoadDistanceMeters {
			return *a.PickupRoadDistanceMeters < *b.PickupRoadDistanceMeters
		}
		if a.DistanceMeters != b.DistanceMeters {
			return a.DistanceMeters < b.DistanceMeters
		}
		return a.DriverID < b.DriverID
	})
	if len(result.Candidates) > limit {
		result.Candidates = result.Candidates[:limit]
	}
	return result, nil
}
