// Package lmu reads Le Mans Ultimate's built-in shared memory ("LMU_Data").
//
// The Go types in this file mirror the memory layout described by Studio 397's
// SharedMemoryInterface.hpp / InternalsPlugin.hpp, which ship with the game in
// <LMU>\Support\SharedMemoryInterface. Those headers may not be redistributed,
// so they are NOT part of this repository; when the game updates, diff the
// headers there against this file.
//
// Layout notes:
//   - InternalsPlugin.hpp structs use #pragma pack(4): every field is aligned
//     to min(size, 4). Go aligns float64/uint64/pointers to 8, so those fields
//     use the 4-byte-aligned stand-ins F64, U64 and Ptr below. With those, Go's
//     natural layout equals the C pack(4) layout (verified in layout_test.go).
//   - SharedMemoryInterface.hpp structs come AFTER the pack(pop), so they use
//     default (8-byte) packing; the explicit padding fields reproduce that.
//   - Windows `long` / `unsigned long` are 32-bit.
package lmu

import "math"

// F64 is a C double stored with 4-byte alignment (pack(4)).
type F64 [2]uint32

// V returns the float64 value.
func (f F64) V() float64 { return math.Float64frombits(uint64(f[0]) | uint64(f[1])<<32) }

// U64 is a C 64-bit integer stored with 4-byte alignment.
type U64 [2]uint32

// V returns the uint64 value.
func (u U64) V() uint64 { return uint64(u[0]) | uint64(u[1])<<32 }

// Ptr is a 64-bit pointer field; meaningless in another process.
type Ptr [2]uint32

// Vec3 mirrors TelemVect3.
type Vec3 struct{ X, Y, Z F64 }

// Shared memory names.
const (
	MapName       = "LMU_Data"
	HoldEventName = "LMU_Data_HoldEvent"
	DataEventName = "LMU_Data_DataEvent"
	LockMapName   = "LMU_SharedMemoryLockData"
	LockEventName = "LMU_SharedMemoryLockEvent"
	MaxVehicles   = 104
	maxPath       = 260
	scoringStream = 65536
	numEventSlots = int(SMEMax)
)

// Event mirrors SharedMemoryEvent. generic.Events is a queue of these values.
type Event uint32

const (
	SMEEnter Event = iota
	SMEExit
	SMEStartup
	SMEShutdown
	SMELoad
	SMEUnload
	SMEStartSession
	SMEEndSession
	SMEEnterRealtime
	SMEExitRealtime
	SMEUpdateScoring
	SMEUpdateTelemetry
	SMEInitApplication
	SMEUninitApplication
	SMESetEnvironment
	SMEFFB
	SMEMax
)

// VehicleClass mirrors IP_VehicleClass.
type VehicleClass uint8

const (
	ClassHypercar   VehicleClass = 0x00
	ClassLMP2ELMS   VehicleClass = 0x02
	ClassLMP2       VehicleClass = 0x03
	ClassLMP3       VehicleClass = 0x04
	ClassGTE        VehicleClass = 0x05
	ClassGT3        VehicleClass = 0x06
	ClassInnovative VehicleClass = 0x07
	ClassPaceCar    VehicleClass = 0x08
	ClassUnknown    VehicleClass = 0xFF
)

// TelemWheelV01 mirrors the C struct of the same name (260 bytes).
type TelemWheelV01 struct {
	SuspensionDeflection      F64
	RideHeight                F64
	SuspForce                 F64
	BrakeTemp                 F64
	BrakePressure             F64
	Rotation                  F64
	LateralPatchVel           F64
	LongitudinalPatchVel      F64
	LateralGroundVel          F64
	LongitudinalGroundVel     F64
	Camber                    F64
	LateralForce              F64
	LongitudinalForce         F64
	TireLoad                  F64
	GripFract                 F64
	Pressure                  F64
	Temperature               [3]F64
	Wear                      F64
	TerrainName               [16]byte
	SurfaceType               uint8
	Flat                      bool
	Detached                  bool
	StaticUndeflectedRadius   uint8
	VerticalTireDeflection    F64
	WheelYLocation            F64
	Toe                       F64
	TireCarcassTemperature    F64
	TireInnerLayerTemperature [3]F64
	OptimalTemp               float32
	CompoundIndex             uint8
	CompoundType              uint8
	Expansion                 [18]uint8
}

// TelemInfoV01 mirrors the C struct of the same name.
type TelemInfoV01 struct {
	ID          int32
	DeltaTime   F64
	ElapsedTime F64
	LapNumber   int32
	LapStartET  F64
	VehicleName [64]byte
	TrackName   [64]byte

	Pos        Vec3
	LocalVel   Vec3
	LocalAccel Vec3

	Ori           [3]Vec3
	LocalRot      Vec3
	LocalRotAccel Vec3

	Gear            int32
	EngineRPM       F64
	EngineWaterTemp F64
	EngineOilTemp   F64
	ClutchRPM       F64

	UnfilteredThrottle F64
	UnfilteredBrake    F64
	UnfilteredSteering F64
	UnfilteredClutch   F64

	FilteredThrottle F64
	FilteredBrake    F64
	FilteredSteering F64
	FilteredClutch   F64

	SteeringShaftTorque F64
	Front3rdDeflection  F64
	Rear3rdDeflection   F64

	FrontWingHeight F64
	FrontRideHeight F64
	RearRideHeight  F64
	Drag            F64
	FrontDownforce  F64
	RearDownforce   F64

	Fuel                F64 // liters
	EngineMaxRPM        F64
	ScheduledStops      uint8
	Overheating         bool
	Detached            bool
	Headlights          bool
	DentSeverity        [8]uint8 // 0=none, 1=some, 2=more
	LastImpactET        F64
	LastImpactMagnitude F64
	LastImpactPos       Vec3

	EngineTorque           F64
	CurrentSector          int32 // pit lane in sign bit
	SpeedLimiter           uint8
	MaxGears               uint8
	FrontTireCompoundIndex uint8
	RearTireCompoundIndex  uint8
	FuelCapacity           F64 // liters
	FrontFlapActivated     uint8
	RearFlapActivated      uint8
	RearFlapLegalStatus    uint8
	IgnitionStarter        uint8

	FrontTireCompoundName [18]byte
	RearTireCompoundName  [18]byte

	SpeedLimiterAvailable    uint8
	AntiStallActivated       uint8
	Unused                   [2]uint8
	VisualSteeringWheelRange float32

	RearBrakeBias              F64
	TurboBoostPressure         F64
	PhysicsToGraphicsOffset    [3]float32
	PhysicalSteeringWheelRange float32

	DeltaBest             F64
	BatteryChargeFraction F64

	ElectricBoostMotorTorque      F64
	ElectricBoostMotorRPM         F64
	ElectricBoostMotorTemperature F64
	ElectricBoostWaterTemperature F64
	ElectricBoostMotorState       uint8
	LapInvalidated                bool
	ABSActive                     bool
	TCActive                      bool
	SpeedLimiterActive            bool
	WiperState                    uint8
	TC                            uint8
	TCMax                         uint8
	TCSlip                        uint8
	TCSlipMax                     uint8
	TCCut                         uint8
	TCCutMax                      uint8
	ABS                           uint8
	ABSMax                        uint8
	MotorMap                      uint8
	MotorMapMax                   uint8
	Migration                     uint8
	MigrationMax                  uint8
	FrontAntiSway                 uint8
	FrontAntiSwayMax              uint8
	RearAntiSway                  uint8
	RearAntiSwayMax               uint8
	LiftAndCoastProgress          uint8
	TrackLimitsSteps              uint8
	Regen                         float32 // kW
	SoC                           float32
	VirtualEnergy                 float32
	TimeGapCarAhead               float32
	TimeGapCarBehind              float32
	TimeGapPlaceAhead             float32
	TimeGapPlaceBehind            float32
	VehicleModel                  [30]byte
	VehicleClass                  VehicleClass
	VehicleChampionship           uint8

	Expansion [20]uint8

	Wheel [4]TelemWheelV01 // FL, FR, RL, RR
}

// VehicleScoringInfoV01 mirrors the C struct of the same name.
type VehicleScoringInfoV01 struct {
	ID           int32
	DriverName   [32]byte
	VehicleName  [64]byte
	TotalLaps    int16 // laps completed
	Sector       int8  // 0=sector3, 1=sector1, 2=sector2
	FinishStatus int8  // 0=none, 1=finished, 2=dnf, 3=dq
	LapDist      F64
	PathLateral  F64
	TrackEdge    F64

	BestSector1 F64
	BestSector2 F64
	BestLapTime F64
	LastSector1 F64
	LastSector2 F64
	LastLapTime F64
	CurSector1  F64
	CurSector2  F64

	NumPitstops  int16
	NumPenalties int16
	IsPlayer     bool
	Control      int8
	InPits       bool
	Place        uint8 // 1-based, overall
	VehicleClass [32]byte

	TimeBehindNext   F64
	LapsBehindNext   int32
	TimeBehindLeader F64
	LapsBehindLeader int32
	LapStartET       F64

	Pos        Vec3
	LocalVel   Vec3
	LocalAccel Vec3

	Ori           [3]Vec3
	LocalRot      Vec3
	LocalRotAccel Vec3

	Headlights      uint8
	PitState        uint8 // 0=none, 1=request, 2=entering, 3=stopped, 4=exiting
	ServerScored    uint8
	IndividualPhase uint8

	Qualification int32

	TimeIntoLap      F64
	EstimatedLapTime F64

	PitGroup      [24]byte
	Flag          uint8
	UnderYellow   bool
	CountLapFlag  uint8
	InGarageStall bool

	UpgradePack    [16]uint8
	PitLapDist     float32
	BestLapSector1 float32
	BestLapSector2 float32
	SteamID        U64
	VehFilename    [32]byte
	AttackMode     int16
	FuelFraction   uint8 // 0x00=0%, 0xFF=100%
	DRSState       bool
	Expansion      [4]uint8
}

// ScoringInfoV01 mirrors the C struct of the same name.
type ScoringInfoV01 struct {
	TrackName     [64]byte
	Session       int32 // 0=testday 1-4=practice 5-8=qual 9=warmup 10-13=race
	CurrentET     F64
	EndET         F64
	MaxLaps       int32
	LapDist       F64 // track length
	ResultsStream Ptr
	NumVehicles   int32

	GamePhase       uint8 // 5=green, 6=FCY/SC, 8=session over, 9=paused
	YellowFlagState int8
	SectorFlag      [3]int8
	StartLight      uint8
	NumRedLights    uint8
	InRealtime      bool
	PlayerName      [32]byte
	PlrFileName     [64]byte

	DarkCloud      F64
	Raining        F64
	AmbientTemp    F64
	TrackTemp      F64
	Wind           Vec3
	MinPathWetness F64
	MaxPathWetness F64

	GameMode            uint8
	IsPasswordProtected bool
	ServerPort          uint16
	ServerPublicIP      uint32
	MaxPlayers          int32
	ServerName          [32]byte
	StartET             float32

	AvgPathWetness             F64
	SessionTimeRemaining       float32
	TimeOfDay                  float32
	IsFixedSetup               bool
	TrackGripLevel             uint8
	CloudCoverage              uint8
	TrackLimitsStepsPerPenalty uint8
	TrackLimitsStepsPerPoint   uint8
	Expansion                  [187]uint8

	Vehicle Ptr
}

// ApplicationStateV01 mirrors the C struct of the same name.
type ApplicationStateV01 struct {
	AppWindow       Ptr
	Width           uint32
	Height          uint32
	RefreshRate     uint32
	Windowed        uint32
	OptionsLocation uint8 // 0=main UI, 1=track loading, 2=monitor, 3=on track
	OptionsPage     [31]byte
	Expansion       [204]uint8
}

// --- SharedMemoryInterface.hpp (default packing) ---------------------------

// Generic mirrors SharedMemoryGeneric.
type Generic struct {
	Events      [numEventSlots]Event
	GameVersion int32
	FFBTorque   float32
	AppInfo     ApplicationStateV01
}

// Paths mirrors SharedMemoryPathData.
type Paths struct {
	UserData        [maxPath]byte
	CustomVariables [maxPath]byte
	StewardResults  [maxPath]byte
	PlayerProfile   [maxPath]byte
	PluginsFolder   [maxPath]byte
}

// ScoringData mirrors SharedMemoryScoringData.
type ScoringData struct {
	ScoringInfo       ScoringInfoV01
	_                 [4]byte // size_t below is 8-aligned
	ScoringStreamSize U64
	VehScoringInfo    [MaxVehicles]VehicleScoringInfoV01
	ScoringStream     [scoringStream]byte
}

// TelemetryData mirrors SharedMemoryTelemetryData.
type TelemetryData struct {
	ActiveVehicles   uint8
	PlayerVehicleIdx uint8
	PlayerHasVehicle bool
	_                [1]byte
	TelemInfo        [MaxVehicles]TelemInfoV01
}

// ObjectOut mirrors SharedMemoryObjectOut (and SharedMemoryLayout, which only wraps it).
type ObjectOut struct {
	Generic   Generic
	Paths     Paths
	Scoring   ScoringData
	Telemetry TelemetryData
	_         [4]byte // struct size rounded to 8
}

// CString converts a NUL-terminated C char array to a Go string.
func CString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
