package redis

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"

	goredis "github.com/redis/go-redis/v9"
)

type NearbyDriverReader struct {
	client               *goredis.Client
	requireOnlineSession bool
}

var _ ports.NearbyDriverReader = (*NearbyDriverReader)(nil)

func NewNearbyDriverReader(
	client *goredis.Client, requireSession ...bool,
) *NearbyDriverReader {
	return &NearbyDriverReader{client: client, requireOnlineSession: len(requireSession) > 0 && requireSession[0]}
}

func (r *NearbyDriverReader) FindCandidates(
	ctx context.Context,
	cells []domain.Cell,
	since time.Time,
	maxCandidates int,
) ([]domain.DriverState, error) {

	if maxCandidates <= 0 {
		return nil, fmt.Errorf("invalid candidate limit")
	}

	if len(cells) == 0 {
		return []domain.DriverState{}, nil
	}

	allowedCells := make(map[string]struct{}, len(cells))

	pipe := r.client.Pipeline()

	commands := make([]*goredis.StringSliceCmd, 0, len(cells))

	for _, cell := range cells {
		allowedCells[fmt.Sprintf(
			"%d:%s", cell.Resolution, cell.ID,
		)] = struct{}{}

		cmd := pipe.ZRangeByScore(
			ctx,
			cellIndexKey(cell),
			&goredis.ZRangeBy{
				Min: strconv.FormatInt(
					since.UnixMilli(), 10,
				),
				Max:    "+inf",
				Offset: 0,
				Count:  int64(maxCandidates + 1),
			},
		)

		commands = append(commands, cmd)
	}

	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf(
			"read H3 cell indexes: %w", err,
		)
	}

	seen := make(map[string]struct{})

	for _, cmd := range commands {
		for _, id := range cmd.Val() {
			seen[id] = struct{}{}

			if len(seen) > maxCandidates {
				return nil, fmt.Errorf(
					"nearby search candidate limit exceeded",
				)
			}
		}
	}

	if len(seen) == 0 {
		return []domain.DriverState{}, nil
	}

	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	statePipe := r.client.Pipeline()

	stateCommands := make(
		[]*goredis.MapStringStringCmd,
		0,
		len(ids),
	)

	for _, id := range ids {
		cmd := statePipe.HGetAll(
			ctx,
			fmt.Sprintf("driver:%s:state", id),
		)
		stateCommands = append(stateCommands, cmd)
	}

	if _, err := statePipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf(
			"read driver state Hashes: %w", err,
		)
	}

	results := make([]domain.DriverState, 0, len(ids))

	for index, id := range ids {
		fields := stateCommands[index].Val()

		if len(fields) == 0 {
			continue
		}

		if r.requireOnlineSession && fields["online_session_id"] == "" {
			continue
		}
		if fields["online_session_id"] != "" {
			expiry, e := strconv.ParseInt(fields["online_session_expires_at_ms"], 10, 64)
			if e != nil || expiry <= time.Now().UnixMilli() {
				continue
			}
		}
		if fields["availability"] != string(domain.DriverAvailable) {
			continue
		}
		if fields["matching_eligible"] == "false" {
			continue
		}

		lat, err := strconv.ParseFloat(fields["lat"], 64)
		if err != nil {
			continue
		}

		lng, err := strconv.ParseFloat(fields["lng"], 64)
		if err != nil {
			continue
		}

		point := domain.GeoPoint{
			Latitude:  lat,
			Longitude: lng,
		}

		if err := point.Validate(); err != nil {
			continue
		}

		updatedAtMs, err := strconv.ParseInt(
			fields["updated_at"], 10, 64,
		)
		if err != nil {
			continue
		}

		updatedAt := time.UnixMilli(updatedAtMs).UTC()

		if updatedAt.Before(since) {
			continue
		}

		resolution, err := strconv.Atoi(
			fields["h3_resolution"],
		)
		if err != nil {
			continue
		}

		cell := domain.Cell{
			ID:         fields["h3_cell"],
			Resolution: resolution,
		}

		cellKey := fmt.Sprintf(
			"%d:%s", cell.Resolution, cell.ID,
		)

		if _, found := allowedCells[cellKey]; !found {
			continue
		}

		results = append(results, domain.DriverState{
			VehicleID:        fields["vehicle_id"],
			MatchingEligible: fields["matching_eligible"] == "true",
			DriverID:         id,
			VehicleType:      fields["vehicle_type"],
			Point:            point,
			Cell:             cell,
			Availability:     domain.DriverAvailable,
			UpdatedAt:        updatedAt,
		})
	}

	return results, nil
}
