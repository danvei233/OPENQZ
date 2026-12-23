//go:build !windows

package hostpipe

import "net/http"

func Serve(http.Handler, func(error), bool) (func(), error)    { return func() {}, nil }
func ForwardWorker(func() uint32, func(error)) (func(), error) { return func() {}, nil }
func ManualStart() error                                       { return nil }
