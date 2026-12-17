//go:build !windows

package hostpipe

import "net/http"

func Serve(http.Handler, func(error)) func() { return func() {} }
func ManualStart() error                     { return nil }
