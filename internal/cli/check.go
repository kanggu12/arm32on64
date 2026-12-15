package cli

import (
	"fmt"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/core"
)

// checkPackage refuses a package name that is none as a wrong command line, before any
// device is asked: the service would refuse it later, with another exit status.
func checkPackage(pkg string) error {
	if err := adb.CheckPackage(pkg); err != nil {
		return usageError{err}
	}
	return nil
}

// checkDeviceSettings refuses, as a wrong command line, a setting that only packing reads:
// set changes settings on a device, where the runtime never reads such a one.
func checkDeviceSettings(s core.Settings) error {
	for _, k := range core.SettingKeys {
		if _, given := s[k]; !given {
			continue
		}
		// The words the service uses for it, so that both ways of calling it read alike.
		if info, _ := core.Setting(k); info.Packing {
			return usageError{fmt.Errorf("%s only applies when packing: pack and install the app again to change it", k)}
		}
	}
	return nil
}
