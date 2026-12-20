// mkicon writes the exe icon of lmuoverlay as a Windows resource object
// (.syso), which go build links in by itself. Run it with go generate in
// cmd/lmuoverlay after changing the icon (internal/appicon).
package main

import (
	"flag"
	"image"
	"log"
	"os"

	"github.com/tc-hib/winres"

	"lmuoverlay/internal/appicon"
)

// sizes are the icon sizes Windows uses, from the tray (16) to large
// Explorer views (256), with the scaled-display steps in between.
var sizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

func main() {
	out := flag.String("o", "rsrc_windows_amd64.syso", "output file")
	flag.Parse()

	var imgs []image.Image
	for _, s := range sizes {
		imgs = append(imgs, appicon.Draw(s))
	}
	icon, err := winres.NewIconFromImages(imgs)
	if err != nil {
		log.Fatal(err)
	}
	var rs winres.ResourceSet
	if err := rs.SetIcon(winres.Name("APP"), icon); err != nil {
		log.Fatal(err)
	}
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	if err := rs.WriteObject(f, winres.ArchAMD64); err != nil {
		f.Close()
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}
