//go:build !linux

package main

import (
	"context"
	"openqz/domain"
)

func checkPVE(string) error { return domain.ErrPVEPlatform }
func runPVE(context.Context, string, string, string, func(error), chan<- struct{}) error {
	return domain.ErrPVEPlatform
}
