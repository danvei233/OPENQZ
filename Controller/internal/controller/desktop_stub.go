//go:build headless || (!production && !dev) || (!windows && !darwin && !linux)

package controller

import "errors"

func OpenDesktop(raw string) error {
	if _, err := localTarget(raw); err != nil {
		return err
	}
	return errors.New("desktop window unavailable in this build; use the browser controller or build with -tags production")
}
