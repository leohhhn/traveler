// Command build bundles the frontend into web/static/dist.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

func run() error {
	result := api.Build(api.BuildOptions{
		EntryPointsAdvanced: []api.EntryPoint{
			{InputPath: "web/src/main.ts", OutputPath: "app"},
			{InputPath: "web/src/styles.css", OutputPath: "styles"},
		},
		Outdir:            "web/static/dist",
		Bundle:            true,
		Write:             true,
		Format:            api.FormatESModule,
		Target:            api.ES2022,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Sourcemap:         api.SourceMapLinked,
		LogLevel:          api.LogLevelWarning,
	})
	if len(result.Errors) > 0 {
		return fmt.Errorf("esbuild reported %d errors", len(result.Errors))
	}

	// MapLibre runs its tile processing in a separate worker module.
	const worker = "maplibre-gl-worker.mjs"
	b, err := os.ReadFile(filepath.Join("node_modules/maplibre-gl/dist", worker))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join("web/static/dist", worker), b, 0o644)
}
