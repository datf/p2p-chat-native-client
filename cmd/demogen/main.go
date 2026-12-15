package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	outDir := flag.String("out-dir", "docs", "output directory for demo.svg and screenshots/")
	validateOnly := flag.String("validate-only", "", "validate an existing demo.svg and exit")
	flag.Parse()

	if *validateOnly != "" {
		if err := validateSVG(*validateOnly); err != nil {
			fmt.Fprintf(os.Stderr, "demo SVG validation failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("OK: %s passed all GitHub CSP & size checks.\n", *validateOnly)
		return
	}

	shotsDir := filepath.Join(*outDir, "screenshots")
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", shotsDir, err)
		os.Exit(1)
	}

	frames, err := captureDemoScenes(shotsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "capture scenes: %v\n", err)
		os.Exit(1)
	}

	svgPath := filepath.Join(*outDir, "demo.svg")
	if err := assembleDemoSVG(svgPath, frames); err != nil {
		fmt.Fprintf(os.Stderr, "assemble SVG: %v\n", err)
		os.Exit(1)
	}

	if err := validateSVG(svgPath); err != nil {
		fmt.Fprintf(os.Stderr, "demo SVG validation failed: %v\n", err)
		os.Exit(1)
	}

	info, _ := os.Stat(svgPath)
	fmt.Printf("Generated %s (%d bytes) and %d screenshots in %s\n", svgPath, info.Size(), len(frames), shotsDir)
}
