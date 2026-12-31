// Package compare provides functionality for comparing two Port organizations.
package compare

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/port-labs/port-cli/internal/config"
)

// Module handles organization comparison operations.
type Module struct {
	configManager *config.ConfigManager
}

// NewModule creates a new compare module.
func NewModule(configManager *config.ConfigManager) *Module {
	return &Module{
		configManager: configManager,
	}
}

// Execute runs the comparison and returns results.
func (m *Module) Execute(ctx context.Context, opts Options) (*CompareResult, error) {
	fetcher := NewFetcher(m.configManager)

	// Fetch source data
	sourceOpts := FetchOptions{
		OrgName:          opts.SourceOrg,
		FilePath:         opts.SourceFile,
		ClientID:         opts.SourceClientID,
		ClientSecret:     opts.SourceSecret,
		IncludeResources: opts.IncludeResources,
	}

	sourceData, err := fetcher.Fetch(ctx, sourceOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch source data: %w", err)
	}

	// Fetch target data
	targetOpts := FetchOptions{
		OrgName:          opts.TargetOrg,
		FilePath:         opts.TargetFile,
		ClientID:         opts.TargetClientID,
		ClientSecret:     opts.TargetSecret,
		IncludeResources: opts.IncludeResources,
	}

	targetData, err := fetcher.Fetch(ctx, targetOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch target data: %w", err)
	}

	markMissingFromFile(sourceData, targetData, opts.IncludeResources)
	markMissingFromFile(targetData, sourceData, opts.IncludeResources)
	if len(opts.IncludeResources) > 0 {
		if err := errors.Join(notInFileError(sourceData), notInFileError(targetData)); err != nil {
			return nil, err
		}
	}

	// Compute differences
	differ := NewDiffer()
	result := differ.Diff(sourceData.Data, targetData.Data, opts.IncludeResources)
	result.Source = sourceData.Name
	result.Target = targetData.Name
	result.Warnings = append(unavailableWarnings(sourceData), unavailableWarnings(targetData)...)
	result.Timestamp = time.Now().UTC().Format(time.RFC3339)

	return result, nil
}

var errNotInFile = errors.New("not in the export file")

// Export files store teams and users that were not exported as empty lists, which would look like none exist.
func markMissingFromFile(file, other *OrgData, include []string) {
	if !file.FromFile {
		return
	}
	mark := func(resource string, count, otherCount int) {
		if count > 0 || otherCount == 0 || !shouldInclude(resource, include) {
			return
		}
		if file.Data.Unavailable == nil {
			file.Data.Unavailable = make(map[string]error)
		}
		file.Data.Unavailable[resource] = errNotInFile
	}
	mark("teams", len(file.Data.Teams), len(other.Data.Teams))
	mark("users", len(file.Data.Users), len(other.Data.Users))
}

// Leaving out a resource that was requested with --include would report a false match.
func notInFileError(org *OrgData) error {
	var missing []string
	for _, resource := range []string{"teams", "users"} {
		if errors.Is(org.Data.Unavailable[resource], errNotInFile) {
			missing = append(missing, resource)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("%s can't be compared because %s contains none (older CLI versions and --skip-entities leave them out)", strings.Join(missing, " and "), org.Name)
}

func unavailableWarnings(org *OrgData) []string {
	var warnings []string
	for _, resource := range []string{"teams", "users"} {
		err := org.Data.Unavailable[resource]
		if errors.Is(err, errNotInFile) {
			warnings = append(warnings, fmt.Sprintf("%s were not compared because %s contains none (older CLI versions and --skip-entities leave them out)", resource, org.Name))
		} else if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s were not compared because %s's could not be read: %v", resource, org.Name, err))
		}
	}
	return warnings
}

// FormatOutput formats the result based on options.
func (m *Module) FormatOutput(result *CompareResult, opts Options) error {
	var w io.Writer = os.Stdout

	switch opts.OutputFormat {
	case "json":
		formatter := NewJSONFormatter(w)
		return formatter.Format(result)

	case "html":
		// Write to file for HTML
		filePath := opts.HTMLFile
		if filePath == "" {
			filePath = "comparison-report.html"
		}
		file, err := os.Create(filePath)
		if err != nil {
			return fmt.Errorf("failed to create HTML file: %w", err)
		}
		defer file.Close()

		formatter := NewHTMLFormatter(file, opts.HTMLSimple)
		if err := formatter.Format(result); err != nil {
			return err
		}
		fmt.Printf("HTML report written to %s\n", filePath)
		return nil

	default: // text
		formatter := NewTextFormatter(w, opts.Verbose, opts.Full, opts.IncludeResources)
		return formatter.Format(result)
	}
}
