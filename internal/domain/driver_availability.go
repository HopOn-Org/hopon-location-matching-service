package domain

type DriverAvailability string

const (
	DriverOffline   DriverAvailability = "OFFLINE"
	DriverAvailable DriverAvailability = "AVAILABLE"
	DriverReserved  DriverAvailability = "RESERVED"
	DriverBusy      DriverAvailability = "BUSY"
)

func (s DriverAvailability) IsDriverControlled() bool {
	return s == DriverOffline || s == DriverAvailable
}
