//go:build openqz_bundle

package main

import (
	"embed"
	"io/fs"
)

// Deploy/master/build.py stages the merged portal and admin output here.
//
//go:embed all:dist/web
var releaseFiles embed.FS

func init() {
	var err error
	bundledWeb, err = fs.Sub(releaseFiles, "dist/web")
	if err != nil {
		panic(err)
	}
}
