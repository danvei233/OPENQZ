package panelweb

import (
	"embed"
	"io/fs"
)

//go:embed dist
var files embed.FS

func Assets() fs.FS {
	sub, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
