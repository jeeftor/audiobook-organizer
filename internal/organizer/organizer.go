// internal/organizer/organizer.go
package organizer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fatih/color"
)

// Constants
const (
	LogFileName        = ".abook-org.log"
	TestBookDirName    = "test_book"
	MetadataFileName   = "metadata.json"
	TestAudioFileName  = "audio.mp3"
	TrackPrefixFormat  = "%02d - "
	InvalidSeriesValue = "__INVALID_SERIES__"
)

// OrganizerConfig contains all configuration parameters for an Organizer
type OrganizerConfig struct {
	BaseDir             string
	OutputDir           string
	ReplaceSpace        string
	Verbose             bool
	DryRun              bool
	Undo                bool
	Prompt              bool
	RemoveEmpty         bool
	UseEmbeddedMetadata bool
	Flat                bool
	SkipErrors          bool   // Skip files with missing/invalid metadata instead of stopping
	Layout              string // Directory structure layout (author-series-title, author-title, author-only)
	LayoutTemplate      string // Custom directory layout template overriding Layout when set
	AuthorFormat        string
	FieldMapping        FieldMapping // Configuration for mapping metadata fields
	AllowedSourcePaths  []string     // When non-empty, only process book dirs whose path is in this list

	// SkipUnreadableMetadata lets flat scans warn and continue after metadata errors.
	SkipUnreadableMetadata bool

	// SkipDestinationHasFiles skips moving a book into a target folder that
	// already contains files instead of moving into it. Folders that contain
	// only subfolders are still eligible destinations.
	SkipDestinationHasFiles bool
}

// Validate checks if the configuration is valid and returns helpful error messages
func (c *OrganizerConfig) Validate() error {
	// Check base directory
	if c.BaseDir == "" {
		return fmt.Errorf(
			"base directory is required\n\nPlease specify an input directory:\n  --dir=/path/to/audiobooks\n  or\n  --input=/path/to/audiobooks",
		)
	}

	// Check if base directory exists
	info, err := os.Stat(c.BaseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf(
				"base directory does not exist: %s\n\nPlease check the path and try again",
				c.BaseDir,
			)
		}
		if os.IsPermission(err) {
			return fmt.Errorf(
				"permission denied accessing: %s\n\nTry running with appropriate permissions:\n  sudo audiobook-organizer --dir=%s",
				c.BaseDir,
				c.BaseDir,
			)
		}
		return fmt.Errorf("error accessing base directory %s: %w", c.BaseDir, err)
	}

	// Verify it's a directory
	if !info.IsDir() {
		return fmt.Errorf(
			"%s is not a directory\n\nPlease specify a directory, not a file",
			c.BaseDir,
		)
	}

	// If output directory is specified, validate it
	if c.OutputDir != "" {
		// Check if output directory exists or can be created
		if _, err := os.Stat(c.OutputDir); err != nil {
			if os.IsNotExist(err) && !c.DryRun {
				// Try to create it
				if err := os.MkdirAll(c.OutputDir, 0o755); err != nil {
					return fmt.Errorf(
						"cannot create output directory %s: %w\n\nPlease check permissions or create it manually",
						c.OutputDir,
						err,
					)
				}
			} else if os.IsPermission(err) {
				return fmt.Errorf("permission denied accessing output directory: %s\n\nTry running with appropriate permissions", c.OutputDir)
			}
		}
	}

	// Validate layout option
	validLayouts := map[string]bool{
		"author-series-title":        true,
		"author-series-title-number": true,
		"author-series":              true,
		"author-title":               true,
		"author-only":                true,
		"series-title":               true,
		"series-title-number":        true,
	}
	if c.LayoutTemplate != "" {
		if err := ValidateTemplate(c.LayoutTemplate); err != nil {
			return fmt.Errorf("invalid layout template: %w", err)
		}
	}
	if c.LayoutTemplate == "" && c.Layout != "" && !validLayouts[c.Layout] {
		return fmt.Errorf(
			"invalid layout: %s\n\nValid options are:\n  author-series-title (default)\n  author-series-title-number\n  author-series\n  author-title\n  author-only\n  series-title\n  series-title-number",
			c.Layout,
		)
	}

	// Validate replace_space character (should be single char or empty)
	if len(c.ReplaceSpace) > 1 {
		return fmt.Errorf(
			"replace_space must be a single character, got: %q\n\nExamples:\n  --replace_space=_\n  --replace_space=.\n  --replace_space=-",
			c.ReplaceSpace,
		)
	}

	return nil
}

// FileOps handles file system operations with dry-run support
type FileOps struct {
	dryRun bool
}

// NewFileOps creates a new file operations handler
func NewFileOps(dryRun bool) *FileOps {
	return &FileOps{dryRun: dryRun}
}

// CreateDirIfNotExists creates a directory if it doesn't exist, respecting dry-run mode
func (f *FileOps) CreateDirIfNotExists(dir string) error {
	if f.dryRun {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}

// FileExists checks if a file exists on the filesystem
func (f *FileOps) FileExists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// DirectoryExists checks if a directory exists on the filesystem
func (f *FileOps) DirectoryExists(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// AllFilesExist checks if all specified files exist on the filesystem
func (f *FileOps) AllFilesExist(files ...string) bool {
	for _, file := range files {
		if !f.FileExists(file) {
			return false
		}
	}
	return true
}

// LayoutCalculator handles path calculations based on layout configuration
type LayoutCalculator struct {
	config    *OrganizerConfig
	sanitizer func(string) string
}

// NewLayoutCalculator creates a new layout calculator
func NewLayoutCalculator(config *OrganizerConfig, sanitizer func(string) string) *LayoutCalculator {
	return &LayoutCalculator{
		config:    config,
		sanitizer: sanitizer,
	}
}

// CalculateTargetPath determines the target directory path based on metadata and layout
func (lc *LayoutCalculator) CalculateTargetPath(metadata Metadata) string {
	targetPath, _ := lc.CalculateTargetPathE(metadata)
	return targetPath
}

// CalculateTargetPathE determines the target directory path and reports template errors.
func (lc *LayoutCalculator) CalculateTargetPathE(metadata Metadata) (string, error) {
	return lc.CalculateTargetPathInBaseE(metadata, lc.getTargetBase())
}

// CalculateTargetPathInBaseE determines the target directory path under a caller-selected base.
func (lc *LayoutCalculator) CalculateTargetPathInBaseE(
	metadata Metadata,
	targetBase string,
) (string, error) {
	if strings.TrimSpace(lc.config.LayoutTemplate) != "" {
		return lc.calculateCustomTemplatePath(metadata, targetBase)
	}

	authorDir := lc.sanitizer(strings.Join(metadata.Authors, ","))
	titleDir := lc.sanitizer(metadata.Title)

	switch lc.config.Layout {
	case "author-only":
		return filepath.Join(targetBase, authorDir), nil
	case "author-series":
		// Author/Series layout (no title subdirectory)
		// Used for multi-file audiobooks where each file is a chapter
		if validSeries := metadata.GetValidSeries(); validSeries != "" {
			seriesDir := lc.sanitizer(validSeries)
			return filepath.Join(targetBase, authorDir, seriesDir), nil
		}
		// If no series, fall back to author/title
		return filepath.Join(targetBase, authorDir, titleDir), nil
	case "author-title":
		return filepath.Join(targetBase, authorDir, titleDir), nil
	case "author-series-title", "":
		return filepath.Join(targetBase, authorDir, lc.calculateSeriesPath(titleDir, metadata)), nil
	case "author-series-title-number":
		return filepath.Join(
			targetBase,
			authorDir,
			lc.calculateSeriesPathWithNumber(titleDir, metadata),
		), nil
	case "series-title":
		return filepath.Join(targetBase, lc.calculateSeriesPath(titleDir, metadata)), nil
	case "series-title-number":
		return filepath.Join(targetBase, lc.calculateSeriesPathWithNumber(titleDir, metadata)), nil
	default:
		return filepath.Join(targetBase, authorDir, titleDir), nil
	}
}

func (lc *LayoutCalculator) calculateCustomTemplatePath(
	metadata Metadata,
	targetBase string,
) (string, error) {
	template := strings.TrimSpace(lc.config.LayoutTemplate)
	if filepath.IsAbs(template) || filepath.VolumeName(template) != "" ||
		startsWithPathSeparator(template) {
		return "", fmt.Errorf("layout template must be relative")
	}

	segments := splitLayoutTemplateSegments(template)
	pathSegments := make([]string, 0, len(segments))
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		if segment == "." || segment == ".." {
			return "", fmt.Errorf("layout template must not contain traversal segment %q", segment)
		}

		rendered, err := renderTemplateSegment(segment, metadata, lc.config.AuthorFormat)
		if err != nil {
			return "", err
		}
		rendered = strings.TrimSpace(rendered)
		if rendered == "" {
			continue
		}
		if rendered == "." || rendered == ".." {
			return "", fmt.Errorf("layout template rendered unsafe segment %q", rendered)
		}
		pathSegments = append(pathSegments, lc.sanitizer(rendered))
	}
	if len(pathSegments) == 0 {
		return "", fmt.Errorf("layout template rendered no usable path segments")
	}

	return filepath.Join(append([]string{targetBase}, pathSegments...)...), nil
}

func renderTemplateSegment(segment string, metadata Metadata, authorFormat string) (string, error) {
	template, err := ParseTemplate(segment)
	if err != nil {
		return "", err
	}
	renderer := NewTemplateRenderer(template, NewAuthorFormatter(parseAuthorFormat(authorFormat)))
	return renderer.Render(metadata)
}

func parseAuthorFormat(authorFormat string) AuthorFormat {
	switch strings.ToLower(strings.TrimSpace(authorFormat)) {
	case "last-first":
		return AuthorFormatLastFirst
	case "preserve":
		return AuthorFormatPreserve
	default:
		return AuthorFormatFirstLast
	}
}

func splitLayoutTemplateSegments(template string) []string {
	return strings.FieldsFunc(template, func(r rune) bool {
		return r == '/' || r == '\\'
	})
}

func startsWithPathSeparator(template string) bool {
	return strings.HasPrefix(template, "/") || strings.HasPrefix(template, "\\")
}

// getTargetBase returns the base directory for organizing files
func (lc *LayoutCalculator) getTargetBase() string {
	if lc.config.OutputDir != "" {
		return lc.config.OutputDir
	}
	return lc.config.BaseDir
}

// calculateSeriesPath handles series-based path calculation
// Returns the series/title portion of the path (e.g., "Series/Title" or just "Title")
func (lc *LayoutCalculator) calculateSeriesPath(titleDir string, metadata Metadata) string {
	if validSeries := metadata.GetValidSeries(); validSeries != "" {
		seriesDir := lc.sanitizer(validSeries)
		return filepath.Join(seriesDir, titleDir)
	}
	return titleDir
}

// calculateSeriesPathWithNumber handles series-based path calculation with series number in title
// Returns the series/title portion of the path (e.g., "Series/#1 - Title" or just "Title")
func (lc *LayoutCalculator) calculateSeriesPathWithNumber(
	titleDir string,
	metadata Metadata,
) string {
	if validSeries := metadata.GetValidSeries(); validSeries != "" {
		seriesDir := lc.sanitizer(validSeries)

		// Get series number and prefix the title with it
		seriesNumber := GetSeriesNumberFromMetadata(metadata)
		if seriesNumber != "" {
			numberedTitle := fmt.Sprintf("#%s - %s", seriesNumber, titleDir)
			return filepath.Join(seriesDir, numberedTitle)
		}

		// If no series number, fall back to regular series path
		return filepath.Join(seriesDir, titleDir)
	}
	return titleDir
}

// Organizer is the main struct that performs audiobook organization
type Organizer struct {
	config           OrganizerConfig
	summary          Summary
	inPlaceTargets   map[string]string // Lowercase destinations, with empty values for grouping directories.
	logEntries       []LogEntry
	fileOps          *FileOps
	layoutCalculator *LayoutCalculator
}

// NewOrganizer creates a new Organizer with the provided configuration
func NewOrganizer(config *OrganizerConfig) (*Organizer, error) {
	// Validate configuration first
	if err := config.Validate(); err != nil {
		return nil, err
	}

	org := &Organizer{
		config:  *config,
		fileOps: NewFileOps(config.DryRun),
	}

	org.layoutCalculator = NewLayoutCalculator(&org.config, org.SanitizePath)
	if !config.DryRun {
		if err := loadExistingLog(org.GetLogPath(), &org.logEntries); err != nil {
			return nil, err
		}
	}

	// Set the verbose mode flag for the metadata providers
	SetVerboseMode(config.Verbose)

	// Initialize default field mapping if not provided
	if config.FieldMapping.IsEmpty() {
		config.FieldMapping = DefaultFieldMapping()
	}

	return org, nil
}

// GetLogPath returns the path where operation logs are stored
func (o *Organizer) GetLogPath() string {
	logBase := o.config.BaseDir
	if o.config.OutputDir != "" {
		logBase = o.config.OutputDir
	}
	return filepath.Join(logBase, LogFileName)
}

// BaseDir returns the resolved base directory currently used by the organizer.
func (o *Organizer) BaseDir() string {
	return o.config.BaseDir
}

// IsAllowedSourcePath reports whether a source path is included by the current selection.
func (o *Organizer) IsAllowedSourcePath(path string) bool {
	return len(o.config.AllowedSourcePaths) == 0 || contains(o.config.AllowedSourcePaths, path)
}

// GetSummary returns the current operation summary
func (o *Organizer) GetSummary() Summary {
	return o.summary
}

// ResolvePaths cleans and resolves configured paths to absolute, symlink-free paths.
func (o *Organizer) ResolvePaths() error {
	cleanBase := filepath.Clean(o.config.BaseDir)
	absBase, err := filepath.Abs(cleanBase)
	if err != nil {
		return fmt.Errorf("error resolving base directory path: %v", err)
	}
	resolvedBaseDir, err := filepath.EvalSymlinks(absBase)
	if err != nil {
		return fmt.Errorf("error resolving base directory path: %v", err)
	}
	o.config.BaseDir = resolvedBaseDir

	if o.config.OutputDir != "" {
		cleanOut := filepath.Clean(o.config.OutputDir)
		absOut, err := filepath.Abs(cleanOut)
		if err != nil {
			return fmt.Errorf("error resolving output directory path: %v", err)
		}
		resolvedOutputDir, err := resolveFuturePath(absOut)
		if err != nil {
			return fmt.Errorf("error resolving output directory path: %v", err)
		}
		o.config.OutputDir = resolvedOutputDir
	}

	// Resolve symlinks in AllowedSourcePaths so comparisons against Walk paths work on macOS.
	for i, p := range o.config.AllowedSourcePaths {
		clean := filepath.Clean(p)
		abs, err := filepath.Abs(clean)
		if err != nil {
			return fmt.Errorf("error resolving allowed source path %s: %v", p, err)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return fmt.Errorf("error resolving allowed source path %s: %v", p, err)
		}
		o.config.AllowedSourcePaths[i] = resolved
	}

	return nil
}

// Finish writes pending logs, removes configured empty directories, and prints the summary.
func (o *Organizer) Finish(startTime time.Time) error {
	if !o.config.DryRun && len(o.logEntries) > 0 {
		color.Blue("💾 Saving operation log...")
		if err := o.saveLog(); err != nil {
			return fmt.Errorf("error saving log: %v", err)
		}
	}

	// Remove empty directories after all moves are complete
	if err := o.removeEmptySourceDirs(); err != nil {
		color.Red("❌ Error removing empty directories: %v", err)
	}

	o.printSummary(startTime)
	return nil
}

// Execute runs the main organization process
func (o *Organizer) Execute() error {
	// Clean and resolve the paths to absolute, symlink-free paths.
	color.Blue("🔍 Resolving paths...")
	if err := o.ResolvePaths(); err != nil {
		return err
	}

	// Check if the base path is a file rather than a directory
	fileInfo, err := os.Stat(o.config.BaseDir)
	if err != nil {
		return fmt.Errorf("error checking base path: %v", err)
	}

	// If it's a single file, process it directly
	if !fileInfo.IsDir() {
		if o.config.Verbose {
			color.Blue("🔍 Processing single file: %s", o.config.BaseDir)
		}

		// In flat mode, we need embedded metadata
		if o.config.Flat && !o.config.UseEmbeddedMetadata {
			return fmt.Errorf("flat mode requires embedded metadata to be enabled")
		}

		// Process the single file
		return o.OrganizeSingleFile(o.config.BaseDir, nil)
	}

	if o.config.Undo {
		color.Yellow("↩️  Undoing previous operations...")
		return o.undoMoves()
	}

	if o.config.DryRun {
		color.Yellow("🔍 Running in dry-run mode - no files will be moved")
	}

	startTime := time.Now()
	color.Blue("📚 Scanning for audiobooks...")
	if o.config.BaseDir == o.config.OutputDir {
		err = o.walkInPlace()
	} else {
		err = filepath.Walk(o.config.BaseDir, o.processDirectory)
	}
	if err != nil {
		return fmt.Errorf("error walking directory: %v", err)
	}

	return o.Finish(startTime)
}

// walkInPlace snapshots inputs before moving any files, preserving book-directory pruning.
func (o *Organizer) walkInPlace() error {
	type entry struct {
		path string
		info os.FileInfo
	}
	var inputs []entry
	err := filepath.Walk(o.config.BaseDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return o.handleDirectoryError(err, path)
		}
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() != o.config.Flat {
			inputs = append(inputs, entry{path, info})
		}
		return nil
	})
	if err != nil {
		return err
	}

	o.inPlaceTargets = make(map[string]string)
	defer func() { o.inPlaceTargets = nil }()
	var skippedDir string
	for _, input := range inputs {
		if skippedDir != "" && isSubPathOf(skippedDir, input.path) {
			continue
		}
		if target := o.inPlaceTargets[strings.ToLower(input.path)]; !o.config.Flat && target != "" {
			if info, err := os.Stat(target); err == nil && os.SameFile(info, input.info) {
				continue
			}
		}
		if err := o.processDirectory(input.path, input.info, nil); err == filepath.SkipDir {
			skippedDir = input.path
		} else if err != nil {
			return err
		}
	}
	return nil
}

// isEmptyDir checks if a directory is empty
func isEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return len(entries) == 0
}

// removeEmptyDirs removes empty directories recursively up the tree
// It stops when it encounters a non-empty directory or reaches the BaseDir
func (o *Organizer) removeEmptyDirs(dir string) error {
	if !o.config.RemoveEmpty || dir == o.config.BaseDir {
		return nil
	}

	// Check if directory exists
	_, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return nil
	}

	// If directory is not empty, stop here
	if !isEmptyDir(dir) {
		return nil
	}

	if o.config.Verbose {
		color.Yellow("🗑️  Removing empty directory: %s", dir)
	}

	if !o.config.DryRun {
		if err := os.Remove(dir); err != nil {
			return fmt.Errorf("failed to remove directory %s: %v", dir, err)
		}
	}

	// Recursively check parent directory
	parent := filepath.Dir(dir)
	if parent != o.config.BaseDir {
		return o.removeEmptyDirs(parent)
	}

	return nil
}

func (o *Organizer) removeEmptySourceDirs() error {
	if !o.config.RemoveEmpty {
		return nil
	}

	if o.config.Verbose {
		PrintBlue("🔍 Scanning for empty directories...")
	}

	// Dry-run reports a single pass because no directories will disappear.
	if o.config.DryRun {
		return nil
	}

	// Keep removing empty directories until no more are found
	for {
		emptyDirs, err := o.findEmptyDirectories()
		if err != nil {
			return err
		}

		// If no empty directories found, we're done
		if len(emptyDirs) == 0 {
			break
		}

		// Sort by depth (deepest first) for safe removal
		sort.Slice(emptyDirs, func(i, j int) bool {
			depthI := strings.Count(emptyDirs[i], string(filepath.Separator))
			depthJ := strings.Count(emptyDirs[j], string(filepath.Separator))
			return depthI > depthJ
		})

		// Remove empty directories in this iteration
		var removedAny bool
		for _, dir := range emptyDirs {
			if err := o.removeEmptyDir(dir); err != nil {
				PrintRed("❌ Error removing directory %s: %v", dir, err)
			} else if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
				removedAny = true
			}
		}

		// If we couldn't remove any directories, break to avoid infinite loop
		if !removedAny {
			break
		}
	}

	return nil
}

// Helper function to find empty directories in a single pass
func (o *Organizer) findEmptyDirectories() ([]string, error) {
	var emptyDirs []string

	err := filepath.Walk(o.config.BaseDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip non-directories
		if !info.IsDir() {
			return nil
		}

		// Skip the base directory itself
		if path == o.config.BaseDir {
			return nil
		}

		// Skip the output directory if it's different from base
		if o.config.OutputDir != "" && path == o.config.OutputDir {
			return filepath.SkipDir
		}

		// Check if directory is empty
		if o.isEmptyDir(path) {
			emptyDirs = append(emptyDirs, path)
		}

		return nil
	})

	return emptyDirs, err
}

func (o *Organizer) removeEmptyDir(dir string) error {
	// Double-check it's still empty (might have been removed already)
	if !o.isEmptyDir(dir) {
		return nil
	}

	// Prompt if enabled
	if o.config.Prompt {
		if !o.PromptForDirectoryRemoval(dir, false) {
			if o.config.Verbose {
				PrintYellow("⏩ Skipping removal of directory %s", dir)
			}
			return nil
		}
	}

	if o.config.Verbose {
		PrintYellow("🗑️  Removing empty directory: %s", dir)
	}

	if !o.config.DryRun {
		if err := os.Remove(dir); err != nil {
			return fmt.Errorf("failed to remove directory: %v", err)
		}
		// Add to summary
		o.summary.EmptyDirsRemoved = append(o.summary.EmptyDirsRemoved, dir)
	}

	return nil
}

func (o *Organizer) isEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return len(entries) == 0
}
