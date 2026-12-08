package redis

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"hopon-location-matching-service/internal/application/ports"
	"hopon-location-matching-service/internal/domain"
)

//go:embed lua/reserve_driver.lua
var reserveDriverLua string
var reserveDriverScript = goredis.NewScript(reserveDriverLua)
var reservationCellPattern = regexp.MustCompile(`^[0-9a-fA-F]{15,16}$`)

const (
	reservationCreated int64 = iota
	reservationReused
	reservationDriverUnavailable
	reservationDriverLocked
	reservationRideLocked
	reservationVehicleMismatch
	reservationStaleGPS
	reservationCellChanged
	reservationIndexMissing
	reservationInconsistent
)

const reservationFutureSkew = 5 * time.Second

// ReservationRepository uses multi-key Lua scripts on standalone Redis.
// The current state/ride/driver/H3 key layout is not Redis Cluster compatible.
type ReservationRepository struct {
	client               *goredis.Client
	requireOnlineSession bool
}

var _ ports.DriverReservationRepository = (*ReservationRepository)(nil)

func NewReservationRepository(client *goredis.Client, requireSession ...bool) *ReservationRepository {
	return &ReservationRepository{client: client, requireOnlineSession: len(requireSession) > 0 && requireSession[0]}
}
func reservationStateKey(id string) string  { return "driver:" + id + ":state" }
func reservationDriverKey(id string) string { return "driver:" + id + ":reservation" }
func reservationRideKey(id string) string   { return "ride:" + id + ":reservation" }

func generateReservationID() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("generate reservation token: %w", err)
	}
	return hex.EncodeToString(token[:]), nil
}

func (r *ReservationRepository) loadDriverCell(ctx context.Context, key string) (domain.Cell, error) {
	values, err := r.client.HMGet(ctx, key, "h3_cell", "h3_resolution").Result()
	if err != nil {
		return domain.Cell{}, fmt.Errorf("read driver H3 cell: %w", err)
	}

	if len(values) != 2 || values[0] == nil || values[1] == nil {
		return domain.Cell{}, domain.ErrReservationDriverUnavailable
	}

	cellID, ok := values[0].(string)
	if !ok || !reservationCellPattern.MatchString(cellID) {
		return domain.Cell{}, domain.ErrReservationCandidateChanged
	}

	resolutionText, ok := values[1].(string)
	if !ok {
		return domain.Cell{}, domain.ErrReservationCandidateChanged
	}

	resolution, err := strconv.Atoi(resolutionText)
	if err != nil || resolution < 0 || resolution > 15 || strconv.Itoa(resolution) != resolutionText {
		return domain.Cell{}, domain.ErrReservationCandidateChanged
	}

	return domain.Cell{ID: cellID, Resolution: resolution}, nil
}

func decodeReservationResult(value any) (int64, string, int64, error) {
	values, ok := value.([]interface{})
	if !ok || len(values) != 3 {
		return 0, "", 0, domain.ErrReservationInconsistent
	}

	code, ok := values[0].(int64)
	token, tokenOK := values[1].(string)
	expiry, expiryOK := values[2].(string)
	if !ok || !tokenOK || !expiryOK {
		return 0, "", 0, domain.ErrReservationInconsistent
	}

	expiresAt, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil {
		return 0, "", 0, domain.ErrReservationInconsistent
	}

	return code, token, expiresAt, nil
}

func (r *ReservationRepository) TryReserve(ctx context.Context, request domain.ReserveDriverRequest) (domain.DriverReservation, error) {
	var empty domain.DriverReservation
	if r == nil || r.client == nil {
		return empty, domain.ErrReservationInvalidInput
	}

	if err := ctx.Err(); err != nil {
		return empty, err
	}

	request.VehicleType = strings.ToUpper(strings.TrimSpace(request.VehicleType))
	if err := request.Validate(); err != nil {
		return empty, err
	}

	cell, err := r.loadDriverCell(ctx, reservationStateKey(request.DriverID))
	if err != nil {
		return empty, err
	}

	token, err := generateReservationID()
	if err != nil {
		return empty, err
	}

	lease := ports.DispatchLeaseFromContext(ctx)
	if lease.Token != "" && lease.RideID != request.RideID {
		return empty, domain.ErrDispatchLocked
	}
	leaseMs := request.LeaseTTL.Milliseconds()
	reply, err := reserveDriverScript.Run(
		ctx,
		r.client, []string{
			reservationStateKey(request.DriverID),
			reservationDriverKey(request.DriverID),
			reservationRideKey(request.RideID),
			cellIndexKey(cell),
			reservationDeadlineIndexKey,
			rideConfirmationKey(request.RideID),
			dispatchStateKey(request.RideID), dispatchLockKey(request.RideID),
		},
		request.DriverID,
		request.RideID,
		request.VehicleID,
		request.VehicleType,
		token,
		leaseMs,
		request.MaxGPSAge.Milliseconds(),
		cell.ID,
		strconv.Itoa(cell.Resolution),
		reservationFutureSkew.Milliseconds(),
		leaseMs+60000, lease.Token, strconv.FormatBool(r.requireOnlineSession)).Result()

	if err != nil {
		return empty, fmt.Errorf("execute atomic reservation: %w", err)
	}

	code, savedToken, expiresAt, err := decodeReservationResult(reply)
	if err != nil {
		return empty, err
	}

	switch code {
	case reservationCreated, reservationReused:
		decodedToken, err := hex.DecodeString(savedToken)
		if err != nil || len(decodedToken) != 16 || expiresAt <= 0 {
			return empty, domain.ErrReservationInconsistent
		}
		return domain.DriverReservation{RideID: request.RideID, DriverID: request.DriverID, VehicleID: request.VehicleID, VehicleType: request.VehicleType, ReservationID: savedToken, ExpiresAt: time.UnixMilli(expiresAt).UTC(), Reused: code == reservationReused}, nil
	case reservationDriverUnavailable:
		return empty, domain.ErrReservationDriverUnavailable
	case reservationDriverLocked:
		return empty, domain.ErrReservationDriverLocked
	case reservationRideLocked:
		return empty, domain.ErrReservationRideLocked
	case reservationVehicleMismatch, reservationCellChanged:
		return empty, domain.ErrReservationCandidateChanged
	case reservationStaleGPS:
		return empty, domain.ErrReservationStaleLocation
	case reservationIndexMissing:
		return empty, domain.ErrReservationNotIndexed
	default:
		return empty, domain.ErrReservationInconsistent
	}
}
