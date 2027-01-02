package backend

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestInstanceGuardPerPIDLifecycle(t *testing.T) {
	testID := fmt.Sprintf("com.dlcuy22.molow.test.%d.%d", os.Getpid(), time.Now().UnixNano())

	var focused1 atomic.Bool
	ln1, addr1, err := listenInstance(testID, 1001)
	if err != nil {
		t.Fatalf("listenInstance 1: %v", err)
	}
	stop1 := serveInstanceListener(ln1, addr1, 1001, func() {
		focused1.Store(true)
	})

	listOther := instanceEndpointsForApp(testID, 1003)

	// Cancel stops startup without focusing instance 1.
	prompted := false
	if cont := guardExistingInstanceWith(listOther, func() instanceAction {
		prompted = true
		return instanceActionCancel
	}); cont {
		stop1()
		t.Fatal("Cancel should prevent startup")
	}
	if !prompted {
		stop1()
		t.Fatal("expected prompt when instance 1 is live")
	}

	// Start new lets instance 2 bind its own per-PID endpoint.
	if cont := guardExistingInstanceWith(listOther, func() instanceAction {
		return instanceActionStartNew
	}); !cont {
		stop1()
		t.Fatal("Start new should allow startup")
	}
	var focused2 atomic.Bool
	ln2, addr2, err := listenInstance(testID, 1002)
	if err != nil {
		stop1()
		t.Fatalf("listenInstance 2: %v", err)
	}
	stop2 := serveInstanceListener(ln2, addr2, 1002, func() {
		focused2.Store(true)
	})
	defer stop2()

	// Stopping instance 1 leaves instance 2 discoverable and focusable.
	stop1()

	if cont := guardExistingInstanceWith(listOther, func() instanceAction {
		return instanceActionOpenExisting
	}); cont {
		t.Fatal("Open Existing should exit the new launcher")
	}

	deadline := time.Now().Add(2 * time.Second)
	for !focused2.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !focused2.Load() {
		t.Fatal("expected instance 2 to receive focus after instance 1 exited")
	}
	if focused1.Load() {
		t.Fatal("instance 1 should not have been focused")
	}
}

func TestBypassDoubleDialogEnv(t *testing.T) {
	t.Setenv(instanceBypassEnv, "1")
	if !bypassDoubleDialog() {
		t.Fatal("expected BYPASS_DOUBLE_DIALOG=1 to bypass dialog")
	}
	t.Setenv(instanceBypassEnv, "")
	if bypassDoubleDialog() {
		t.Fatal("expected empty BYPASS_DOUBLE_DIALOG not to bypass dialog")
	}
}
