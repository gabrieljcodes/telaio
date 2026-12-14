//go:build ignore

package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: zip_archive <out.zip> <file...>\n")
		os.Exit(2)
	}
	outPath := os.Args[1]
	files := os.Args[2:]

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir: %v\n", err)
		os.Exit(1)
	}
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create %s: %v\n", outPath, err)
		os.Exit(1)
	}
	zw := zip.NewWriter(f)
	for _, src := range files {
		info, err := os.Stat(src)
		if err != nil {
			fmt.Fprintf(os.Stderr, "stat %s: %v\n", src, err)
			os.Exit(1)
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			fmt.Fprintf(os.Stderr, "header %s: %v\n", src, err)
			os.Exit(1)
		}
		hdr.Name = filepath.Base(src)
		hdr.Method = zip.Deflate
		hdr.Modified = info.ModTime().In(time.UTC)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "create zip entry %s: %v\n", src, err)
			os.Exit(1)
		}
		in, err := os.Open(src)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open %s: %v\n", src, err)
			os.Exit(1)
		}
		if _, err := io.Copy(w, in); err != nil {
			_ = in.Close()
			fmt.Fprintf(os.Stderr, "copy %s: %v\n", src, err)
			os.Exit(1)
		}
		_ = in.Close()
	}
	if err := zw.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close zip: %v\n", err)
		os.Exit(1)
	}
	if err := f.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close file: %v\n", err)
		os.Exit(1)
	}
}
