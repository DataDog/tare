package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/DataDog/tare/internal/config"
	"github.com/DataDog/tare/internal/oci"
	"github.com/DataDog/tare/internal/scan"
	"github.com/DataDog/tare/internal/testexec"
	"github.com/DataDog/tare/internal/testplan"
)

// isOCILayout reports whether image refers to an OCI layout directory.
func isOCILayout(image string) bool {
	info, err := os.Stat(image)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Stat(image + "/oci-layout")
	return err == nil
}

// archFromPlatform extracts the architecture from a platform string
// like "linux/amd64" → "amd64".
func archFromPlatform(platform string) string {
	if i := strings.Index(platform, "/"); i >= 0 {
		return platform[i+1:]
	}
	return platform
}

func runCheckOCILayout(sf *sessionFlags, cfg *config.Config, scanPaths, scanIgnore repeatedFlag, scanLimit int) int {
	// Warn about command tests.
	if len(cfg.Commands) > 0 {
		fmt.Fprintf(os.Stderr, "warning: command tests are not available for OCI layouts and will be skipped\n")
	}
	if hasRuntimeOpts(cfg) {
		fmt.Fprintf(os.Stderr, "warning: tare.runtime options are ignored for OCI layouts (no container is created)\n")
	}

	return withOCIRootfs(sf, func(icfg *oci.ImageConfig, fsys *oci.FS) int {
		if len(scanPaths) == 0 && !sf.noAutoscan {
			ensureDefaultScanPath(cfg, icfg, fsysExists(fsys), sf.verbose)
		}
		mergeScanFlags(cfg, scanPaths, scanIgnore, scanLimit)

		hasTests := len(cfg.Metadata) > 0 ||
			len(cfg.Files) > 0 ||
			len(cfg.Scan) > 0
		if !hasTests {
			fmt.Fprintf(os.Stderr, "error: no tests configured\n\nUse config files, --scan, or ensure the image has a scannable entrypoint.\n")
			return 2
		}

		plan := testplan.FromConfig(cfg)

		if sf.verbose {
			fmt.Fprintf(os.Stderr, "running checks...\n")
		}

		failures := testexec.Run(os.Stdout, plan, icfg, testexec.Options{
			FS:          fsys,
			NoCommands:  true,
			LibraryPath: icfg.Getenv("LD_LIBRARY_PATH"),
		})

		if failures > 0 {
			return 1
		}
		return 0
	})
}

func runScanOCILayout(sf *sessionFlags, cfg *config.Config, scanPaths, scanIgnore repeatedFlag, scanLimit int, jsonOutput bool) int {
	return withOCIRootfs(sf, func(icfg *oci.ImageConfig, fsys *oci.FS) int {
		if len(scanPaths) == 0 && !sf.noAutoscan {
			ensureDefaultScanPath(cfg, icfg, fsysExists(fsys), sf.verbose)
		}
		mergeScanFlags(cfg, scanPaths, scanIgnore, scanLimit)

		if len(cfg.Scan) == 0 {
			fmt.Fprintf(os.Stderr, "error: no scan paths found. Use --path or configure scan in a config file.\n")
			return 2
		}

		entries := cfg.Scan
		printScanPreamble(entries)

		var reports []*scan.Report
		for i, entry := range entries {
			var patterns []scan.IgnorePattern
			for _, ig := range entry.Ignore {
				p, err := scan.ParseIgnorePattern(ig)
				if err != nil {
					fmt.Fprintf(os.Stderr, "error: %v\n", err)
					return 1
				}
				patterns = append(patterns, p)
			}

			report, err := scan.Run([]string{entry.Path}, scan.Options{
				Ignore:      patterns,
				Limit:       entry.Limit,
				NoRuntime:   i > 0,
				FS:          fsys,
				TargetArch:  icfg.Architecture,
				LibraryPath: icfg.Getenv("LD_LIBRARY_PATH"),
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return 1
			}
			reports = append(reports, report)
		}

		return emitScanReports(reports, jsonOutput)
	})
}
