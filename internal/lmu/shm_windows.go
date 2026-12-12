//go:build windows

package lmu

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procOpenFileMapping = kernel32.NewProc("OpenFileMappingW")
)

// ErrNotRunning means LMU_Data does not exist: the game is not running, or
// Settings > Gameplay > "Enable Plugins" is off (needs a game restart).
var ErrNotRunning = errors.New("LMU_Data shared memory not found (game not running, or Enable Plugins is off)")

// lockData mirrors SharedMemoryLock::LockData.
type lockData struct {
	waiters int32
	busy    int32
}

// Reader is a connection to LMU's shared memory, following the protocol from
// SharedMemoryInterface.hpp: wait for the Hold then Data events, take the
// spin/event lock, copy, unlock.
type Reader struct {
	dataMap  windows.Handle
	dataView uintptr
	src      *ObjectOut

	lockMap   windows.Handle
	lockView  uintptr
	lock      *lockData
	lockEvent windows.Handle

	holdEvent windows.Handle
	dataEvent windows.Handle
	hasEvents bool

	// MappedSize is the size of the mapped region reported by VirtualQuery,
	// a sanity check that our struct layout fits the game's mapping.
	MappedSize uintptr
}

// asPtr converts a mapped address to a pointer without tripping go vet.
func asPtr[T any](addr uintptr) *T {
	return (*T)(*(*unsafe.Pointer)(unsafe.Pointer(&addr)))
}

func openFileMapping(access uint32, name string) (windows.Handle, error) {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, _, callErr := procOpenFileMapping.Call(uintptr(access), 0, uintptr(unsafe.Pointer(n)))
	if h == 0 {
		return 0, callErr
	}
	return windows.Handle(h), nil
}

// Open connects to the game's shared memory.
func Open() (*Reader, error) {
	r := &Reader{}
	ok := false
	defer func() {
		if !ok {
			r.Close()
		}
	}()

	h, err := openFileMapping(windows.FILE_MAP_READ, MapName)
	if err != nil {
		return nil, ErrNotRunning
	}
	r.dataMap = h
	size := unsafe.Sizeof(ObjectOut{})
	r.dataView, err = windows.MapViewOfFile(h, windows.FILE_MAP_READ, 0, 0, size)
	if err != nil {
		return nil, fmt.Errorf("MapViewOfFile(%s): %w", MapName, err)
	}
	r.src = asPtr[ObjectOut](r.dataView)

	var mbi windows.MemoryBasicInformation
	if err := windows.VirtualQuery(r.dataView, &mbi, unsafe.Sizeof(mbi)); err == nil {
		r.MappedSize = mbi.RegionSize
	}

	// The lock lives in its own mapping; the game creates it too, so
	// CreateFileMapping opens the existing one (as the official sample does).
	lockName, _ := windows.UTF16PtrFromString(LockMapName)
	// x/sys reports ERROR_ALREADY_EXISTS as err with a valid handle; that is
	// the normal case here because the game created the lock first.
	r.lockMap, err = windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, uint32(unsafe.Sizeof(lockData{})), lockName)
	alreadyExisted := errors.Is(err, windows.ERROR_ALREADY_EXISTS)
	if r.lockMap == 0 {
		return nil, fmt.Errorf("lock mapping: %w", err)
	}
	r.lockView, err = windows.MapViewOfFile(r.lockMap, windows.FILE_MAP_READ|windows.FILE_MAP_WRITE, 0, 0, unsafe.Sizeof(lockData{}))
	if err != nil {
		return nil, fmt.Errorf("lock view: %w", err)
	}
	r.lock = asPtr[lockData](r.lockView)
	if !alreadyExisted {
		atomic.StoreInt32(&r.lock.waiters, 0)
		atomic.StoreInt32(&r.lock.busy, 0)
	}
	evName, _ := windows.UTF16PtrFromString(LockEventName)
	r.lockEvent, err = windows.CreateEvent(nil, 0, 0, evName) // auto-reset
	if r.lockEvent == 0 {
		return nil, fmt.Errorf("lock event: %w", err)
	}

	// Frame events exist only in newer builds; fall back to polling without them.
	if hold, err := openEvent(HoldEventName); err == nil {
		if data, err := openEvent(DataEventName); err == nil {
			r.holdEvent, r.dataEvent, r.hasEvents = hold, data, true
		} else {
			windows.CloseHandle(hold)
		}
	}

	ok = true
	return r, nil
}

func openEvent(name string) (windows.Handle, error) {
	n, _ := windows.UTF16PtrFromString(name)
	return windows.OpenEvent(windows.SYNCHRONIZE, false, n)
}

// HasFrameEvents reports whether the game provides the Hold/Data frame events.
func (r *Reader) HasFrameEvents() bool { return r.hasEvents }

// WaitForNextFrame blocks until the game publishes a new frame or the timeout
// passes. Without frame events it just sleeps ~10 ms (polling at 100 Hz).
func (r *Reader) WaitForNextFrame(timeout time.Duration) bool {
	if !r.hasEvents {
		time.Sleep(10 * time.Millisecond)
		return true
	}
	ms := uint32(timeout / time.Millisecond)
	// Hold first, then Data: the only race-free order per the SDK.
	if ev, _ := windows.WaitForSingleObject(r.holdEvent, ms); ev != windows.WAIT_OBJECT_0 {
		return false
	}
	if ev, _ := windows.WaitForSingleObject(r.dataEvent, ms); ev != windows.WAIT_OBJECT_0 {
		return false
	}
	return true
}

func (r *Reader) acquire(timeout time.Duration) bool {
	for i := 0; i < 4000; i++ {
		if atomic.CompareAndSwapInt32(&r.lock.busy, 0, 1) {
			return true
		}
	}
	atomic.AddInt32(&r.lock.waiters, 1)
	defer atomic.AddInt32(&r.lock.waiters, -1)
	deadline := time.Now().Add(timeout)
	for {
		if atomic.CompareAndSwapInt32(&r.lock.busy, 0, 1) {
			return true
		}
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		if ev, _ := windows.WaitForSingleObject(r.lockEvent, uint32(left/time.Millisecond)+1); ev != windows.WAIT_OBJECT_0 {
			// Timed out on the event; one last CAS attempt happens on the next loop.
			if time.Until(deadline) <= 0 {
				return atomic.CompareAndSwapInt32(&r.lock.busy, 0, 1)
			}
		}
	}
}

func (r *Reader) release() {
	atomic.StoreInt32(&r.lock.busy, 0)
	if atomic.LoadInt32(&r.lock.waiters) > 0 {
		windows.SetEvent(r.lockEvent)
	}
}

// Updated says which parts of dst a Copy refreshed.
type Updated struct {
	Scoring, Telemetry, Paths bool
}

// Copy copies the current shared memory into dst under the game's lock,
// mirroring CopySharedMemoryObj: generic always, the other sections only when
// the event queue says they were updated. dst keeps older data otherwise.
func (r *Reader) Copy(dst *ObjectOut) (Updated, error) {
	var u Updated
	if !r.acquire(100 * time.Millisecond) {
		return u, errors.New("shared memory lock timeout")
	}
	defer r.release()

	src := r.src
	dst.Generic = src.Generic
	for _, ev := range dst.Generic.Events {
		switch ev {
		case SMEUpdateScoring:
			u.Scoring = true
		case SMEUpdateTelemetry:
			u.Telemetry = true
		case SMEEnter, SMEExit, SMESetEnvironment:
			u.Paths = true
		}
	}

	if u.Scoring {
		dst.Scoring.ScoringInfo = src.Scoring.ScoringInfo
		n := clamp(int(dst.Scoring.ScoringInfo.NumVehicles), 0, MaxVehicles)
		copy(dst.Scoring.VehScoringInfo[:n], src.Scoring.VehScoringInfo[:n])
		ss := clamp(int(src.Scoring.ScoringStreamSize.V()), 0, scoringStream-1)
		copy(dst.Scoring.ScoringStream[:ss], src.Scoring.ScoringStream[:ss])
		dst.Scoring.ScoringStream[ss] = 0
		dst.Scoring.ScoringStreamSize = src.Scoring.ScoringStreamSize
	}
	if u.Telemetry {
		dst.Telemetry.ActiveVehicles = src.Telemetry.ActiveVehicles
		dst.Telemetry.PlayerHasVehicle = src.Telemetry.PlayerHasVehicle
		dst.Telemetry.PlayerVehicleIdx = src.Telemetry.PlayerVehicleIdx
		n := clamp(int(dst.Telemetry.ActiveVehicles), 0, MaxVehicles)
		copy(dst.Telemetry.TelemInfo[:n], src.Telemetry.TelemInfo[:n])
	}
	if u.Paths {
		dst.Paths = src.Paths
	}
	return u, nil
}

// Close releases all handles. Safe to call more than once.
func (r *Reader) Close() {
	if r.dataView != 0 {
		windows.UnmapViewOfFile(r.dataView)
		r.dataView, r.src = 0, nil
	}
	if r.lockView != 0 {
		windows.UnmapViewOfFile(r.lockView)
		r.lockView, r.lock = 0, nil
	}
	for _, h := range []*windows.Handle{&r.dataMap, &r.lockMap, &r.lockEvent, &r.holdEvent, &r.dataEvent} {
		if *h != 0 {
			windows.CloseHandle(*h)
			*h = 0
		}
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
