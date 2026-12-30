package javert

import (
	"errors"
	"testing"
)

func TestLiveCheck(t *testing.T) {
	for value, want := range map[string]bool{"": true, "on": true, "ON": true, "true": true, "True": true, "1": true, " on ": true,
		"off": false, "OFF": false, "Off": false, "false": false, "FALSE": false, "0": false, "off\n": false} {
		t.Setenv(LiveCheckEnv, value)
		on, err := liveCheck()
		if err != nil || on != want {
			t.Errorf("%q: %v, %v", value, on, err)
		}
	}
	for _, value := range []string{"no", "yes", "of", "2", "off off", "none"} {
		t.Setenv(LiveCheckEnv, value)
		_, err := liveCheck()
		if !errors.Is(err, ErrBadLiveCheck) {
			t.Errorf("%q: %v", value, err)
		}
	}
}
