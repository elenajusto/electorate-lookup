// zone_transfer_cleanup.go
//
// Finds files named "*:Zone.Identifier" (created by Windows when files are
// downloaded, and visible inside WSL) and optionally deletes them.
//
// Usage:
//
//	go run zonecleanup.go [dir]            list matches only (dry run)
//	go run zonecleanup.go -delete [dir]    delete matches
//
// dir defaults to the current directory.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const suffix = ":zone.identifier"

func main() {
	del := flag.Bool("delete", false, "delete the files (default is a dry run)")
	flag.Parse()

	root := "."
	if flag.NArg() > 0 {
		root = flag.Arg(0)
	}

	var found, removed, failed int
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			log.Printf("skipping %s: %v", p, err)
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), suffix) {
			return nil
		}
		found++
		if !*del {
			fmt.Println(p)
			return nil
		}
		if err := os.Remove(p); err != nil {
			log.Printf("could not delete %s: %v", p, err)
			failed++
			return nil
		}
		fmt.Println("deleted", p)
		removed++
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}

	if *del {
		fmt.Printf("Found %d, deleted %d, failed %d\n", found, removed, failed)
	} else {
		fmt.Printf("Found %d (dry run, nothing deleted). Run again with -delete to remove them.\n", found)
	}
}