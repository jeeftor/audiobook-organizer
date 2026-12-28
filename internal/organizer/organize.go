// internal/organizer/organize.go
package organizer

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// processDirectory is the main entry point for processing each directory during filepath.Walk.
// It handles both flat and hierarchical processing modes based on configuration.
func (o *Organizer) processDirectory(path string, info os.FileInfo, err error) error {
	if err != nil {
		return o.handleDirectoryError(err, path)
	}

	if o.config.Flat {
		return o.handleFlatMode(path, info, nil)
	}

	return o.handleHierarchicalMode(path, info)
}

// handleDirectoryError processes errors encountered during directory traversal.
// It gracefully handles non-existent paths (which may have been moved) and reports other errors.
func (o *Organizer) handleDirectoryError(err error, path string) error {
	if os.IsNotExist(err) {
		if o.config.Verbose {
			PrintYellow("⏩ Skipping non-existent path (likely moved): %s", path)
		}
		return nil
	}
	return err
}

// handleFlatMode processes files in flat mode (each file independently)
func (o *Organizer) handleFlatMode(path string, info os.FileInfo, err error) error {
	if err != nil {
		return err
	}

	// Skip output directory to avoid processing files we just organized
	if o.config.OutputDir != "" && o.inPlaceTargets == nil &&
		(path == o.config.OutputDir || isSubPathOf(o.config.OutputDir, path)) {
		return nil
	}

	if !info.IsDir() && !o.IsAllowedSourcePath(path) {
		return nil
	}

	// Skip directories in flat mode, but don't skip traversal
	if info.IsDir() {
		// We still want to traverse subdirectories to find files
		// but we don't need to process the directory itself
		return nil
	}

	if err := o.processFlatDirectory(path, info); err != nil {
		var metadataErr embeddedMetadataError
		if o.config.SkipUnreadableMetadata && errors.As(err, &metadataErr) {
			o.handleMissingMetadata(path)
			return nil
		}
		if o.config.SkipErrors {
			PrintYellow("⏩ Skipping %s: %v", filepath.Base(path), err)
			return nil
		}
		return err
	}
	return nil
}

// handleHierarchicalMode processes directories in standard hierarchical mode,
// organizing books into nested directory structures based on metadata.
func (o *Organizer) handleHierarchicalMode(path string, info os.FileInfo) error {
	if !info.IsDir() {
		return nil
	}

	if o.shouldSkipOutputDirectory(path) {
		return filepath.SkipDir
	}

	if len(o.config.AllowedSourcePaths) > 0 && !contains(o.config.AllowedSourcePaths, path) {
		return nil
	}

	organized, err := o.tryOrganizeWithMetadata(path)
	if err != nil {
		if o.config.SkipErrors {
			PrintRed("❌ Error processing %s: %v", path, err)
			return nil
		}
		return err
	}

	if organized {
		return filepath.SkipDir
	}

	o.handleMissingMetadata(path)
	return nil
}

// shouldSkipOutputDirectory checks if the current path is the output directory
// and should be skipped during processing to avoid recursive organization.
func (o *Organizer) shouldSkipOutputDirectory(path string) bool {
	return o.inPlaceTargets == nil && o.config.OutputDir != "" && path == o.config.OutputDir
}

// handleMissingMetadata logs directories that don't contain any usable metadata.
func (o *Organizer) handleMissingMetadata(path string) {
	o.summary.MetadataMissing = append(o.summary.MetadataMissing, path)
	if o.config.Verbose {
		PrintYellow("⚠️  No metadata found in %s", path)
	}
}

// processFlatDirectory processes a directory in flat mode, scanning for audio files
// and organizing them individually or as multi-file albums. Also handles special test environments.
func (o *Organizer) processFlatDirectory(path string, info os.FileInfo) error {
	// Skip non-directory files when trying to process them as directories
	if !info.IsDir() {
		// Check if this is a supported file type before processing
		ext := strings.ToLower(filepath.Ext(path))
		if IsSupportedFile(ext) {
			// Process individual file
			return o.OrganizeSingleFile(path, nil)
		} else {
			// Skip unsupported files silently
			if o.config.Verbose {
				PrintYellow("⏩ Skipping unsupported file: %s", path)
			}
			return nil
		}
	}

	if o.config.Verbose {
		PrintBlue("🔍 Processing directory in flat mode: %s", path)
	}

	// Handle test environment first
	if o.handleTestBookDirectory(path) {
		return nil
	}

	// Check if this directory contains multiple audio files that should be treated as an album
	if o.shouldProcessAsAlbum(path) {
		return o.ProcessMultiFileAlbum(path)
	}

	// Process audio files in the directory individually
	return o.processSupportedFilesInDirectory(path)
}

// handleTestBookDirectory checks for and processes special test_book directories
// used in testing environments. Returns true if a test book was found and processed.
func (o *Organizer) handleTestBookDirectory(path string) bool {
	testBookDir := filepath.Join(path, TestBookDirName)
	if !o.fileOps.DirectoryExists(testBookDir) {
		return false
	}

	metadataFile := filepath.Join(testBookDir, MetadataFileName)
	audioFile := filepath.Join(testBookDir, TestAudioFileName)

	if !o.fileOps.AllFilesExist(metadataFile, audioFile) {
		return false
	}

	if err := o.processTestBook(metadataFile, audioFile, testBookDir); err != nil {
		PrintRed("❌ Error processing test book: %v", err)
	}

	return true
}

// processTestBook processes a single test book with known metadata.json and audio.mp3 files.
// This is used for testing and development environments.
func (o *Organizer) processTestBook(metadataFile, audioFile, testBookDir string) error {
	metadata, err := o.readMetadataFromJSON(metadataFile)
	if err != nil {
		return fmt.Errorf("error reading metadata from JSON: %w", err)
	}

	targetDir := o.calculateTestBookTargetDir(metadata)
	targetAudioPath := filepath.Join(targetDir, metadata.Title+".mp3")

	if o.config.Verbose {
		message := o.formatTestBookMove(audioFile, targetAudioPath)
		fmt.Println(message)
	}

	if o.config.SkipDestinationHasFiles {
		occupied, err := destinationContainsFiles(filepath.Dir(targetDir))
		if err != nil {
			return err
		}
		if occupied {
			PrintYellow("⏩ Skipping test book %s: destination %s already contains files", metadata.Title, targetDir)
			return nil
		}
	}

	if o.config.DryRun {
		return nil
	}

	if err := o.fileOps.CreateDirIfNotExists(targetDir); err != nil {
		return fmt.Errorf("error creating target directory: %w", err)
	}

	if err := o.moveFile(audioFile, targetAudioPath); err != nil {
		return fmt.Errorf("error moving file: %w", err)
	}

	o.summary.Moves = append(o.summary.Moves, MoveSummary{
		From: testBookDir,
		To:   targetDir,
	})

	return nil
}

// calculateTestBookTargetDir calculates the target directory for test books
// based on author and series information from metadata.
func (o *Organizer) calculateTestBookTargetDir(metadata Metadata) string {
	author := metadata.GetFirstAuthor("Unknown")

	if validSeries := metadata.GetValidSeries(); validSeries != "" {
		return filepath.Join(o.config.OutputDir, author, validSeries)
	}

	return filepath.Join(o.config.OutputDir, author)
}

// processAudioFilesInDirectory should be renamed to processSupportedFilesInDirectory
// and updated to handle all supported file types in flat mode
func (o *Organizer) processSupportedFilesInDirectory(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("error reading directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			if o.config.Verbose {
				PrintYellow(
					"⏩ Skipping subdirectory in flat mode: %s",
					filepath.Join(path, entry.Name()),
				)
			}
			continue
		}

		filePath := filepath.Join(path, entry.Name())
		ext := strings.ToLower(filepath.Ext(filePath))

		// Clean, centralized check for supported file types
		if IsSupportedFile(ext) {
			if err := o.OrganizeSingleFile(filePath, nil); err != nil {
				PrintRed("❌ Error organizing file %s: %v", filePath, err)
			}
		} else if o.config.Verbose {
			PrintYellow("⏩ Skipping unsupported file type: %s", filePath)
		}
	}

	return nil
}

// tryOrganizeWithMetadata attempts to organize a directory using available metadata sources.
// It tries embedded metadata first (if enabled), then falls back to JSON metadata files.
func (o *Organizer) tryOrganizeWithMetadata(path string) (bool, error) {
	if o.config.UseEmbeddedMetadata {
		if organized, err := o.tryEmbeddedMetadata(path); organized || err != nil {
			return organized, err
		}
	}

	return o.tryJSONMetadata(path)
}

// tryEmbeddedMetadata attempts to extract and use metadata embedded within files.
// It tries EPUB files first, then audio files as fallback options.
func (o *Organizer) tryEmbeddedMetadata(path string) (bool, error) {
	// Try EPUB first
	if organized, err := o.tryEPUBMetadata(path); organized || err != nil {
		return organized, err
	}

	// Try audio files as fallback
	return o.tryAudioMetadata(path)
}

// tryEPUBMetadata attempts to extract metadata from EPUB files in the directory
// and organize the audiobook based on that metadata.
func (o *Organizer) tryEPUBMetadata(path string) (bool, error) {
	epubPath, err := FindEPUBInDirectory(path)
	if err != nil {
		if o.config.Verbose {
			PrintYellow("⚠️ No EPUB files found in %s", path)
		}
		return false, nil
	}

	epubProvider := NewEPUBMetadataProvider(epubPath)
	metadata, err := epubProvider.GetMetadata()

	if err != nil || !metadata.IsValid() {
		if o.config.Verbose {
			PrintYellow("⚠️ EPUB found but metadata extraction failed: %s", epubPath)
		}
		return false, nil
	}

	PrintGreen("📚 Found metadata in EPUB file: %s", epubPath)
	if err := o.OrganizeAudiobook(path, epubProvider); err != nil {
		return false, fmt.Errorf("error organizing with EPUB metadata: %v", err)
	}

	return true, nil
}

// tryAudioMetadata attempts to extract metadata from audio files in the directory
// and organize the audiobook based on that metadata.
func (o *Organizer) tryAudioMetadata(path string) (bool, error) {
	audioPath, err := FindAudioFileInDirectory(path)
	if err != nil {
		if o.config.Verbose {
			PrintYellow("⚠️ No supported audio files found in %s", path)
		}
		return false, nil
	}

	audioProvider := NewAudioMetadataProvider(audioPath)
	metadata, err := audioProvider.GetMetadata()

	if err != nil || !metadata.IsValid() {
		if o.config.Verbose {
			PrintYellow("⚠️ Audio file found but metadata extraction failed: %s", audioPath)
		}
		return false, nil
	}

	PrintGreen("🔊 Found metadata in audio file: %s", audioPath)
	if err := o.OrganizeAudiobook(path, audioProvider); err != nil {
		return false, fmt.Errorf("error organizing with audio metadata: %v", err)
	}

	return true, nil
}

// tryJSONMetadata attempts to find and use a metadata.json file in the directory
// for organizing the audiobook.
func (o *Organizer) tryJSONMetadata(path string) (bool, error) {
	metadataPath := filepath.Join(path, MetadataFileName)
	if !o.fileOps.FileExists(metadataPath) {
		return false, nil
	}

	o.summary.MetadataFound = append(o.summary.MetadataFound, metadataPath)
	if err := o.OrganizeAudiobook(path, NewJSONMetadataProvider(metadataPath)); err != nil {
		return false, fmt.Errorf("error organizing with JSON metadata: %v", err)
	}

	return true, nil
}

// OrganizeAudiobook is the main function for organizing a complete audiobook directory.
// It extracts metadata, validates it, calculates target paths, and moves files accordingly.
func (o *Organizer) OrganizeAudiobook(sourcePath string, provider MetadataProvider) error {
	metadata, err := o.prepareMetadata(provider)
	if err != nil {
		return err
	}

	o.logMetadataIfVerbose(metadata, provider)

	if err := metadata.Validate(); err != nil {
		return err
	}

	targetPath, err := o.layoutCalculator.CalculateTargetPathE(metadata)
	if err != nil {
		return fmt.Errorf("error calculating target path: %w", err)
	}

	if o.isAlreadyInCorrectLocation(sourcePath, targetPath) {
		return nil
	}

	if o.shouldSkipMove(metadata, sourcePath, targetPath) {
		return nil
	}

	return o.executeMove(sourcePath, targetPath, &metadata)
}

// prepareMetadata extracts metadata from a provider and applies field mapping
// configuration to ensure proper title, author, and series assignment.
func (o *Organizer) prepareMetadata(provider MetadataProvider) (Metadata, error) {
	metadata, err := ExtractMappedMetadata(provider, o.config.FieldMapping)
	if err != nil {
		return Metadata{}, fmt.Errorf("error getting metadata: %w", err)
	}

	return metadata, nil
}

// isAlreadyInCorrectLocation checks if the source path is already the same as
// the calculated target path, avoiding unnecessary moves.
func (o *Organizer) isAlreadyInCorrectLocation(sourcePath, targetPath string) bool {
	cleanSourcePath := filepath.Clean(sourcePath)
	cleanTargetPath := filepath.Clean(targetPath)

	if cleanSourcePath == cleanTargetPath {
		if o.config.Verbose {
			PrintGreen("✅ Book already in correct location: %s", cleanSourcePath)
		}
		return true
	}
	return false
}

// shouldSkipMove determines if a move operation should be skipped based on
// user prompts or other configuration settings.
func (o *Organizer) shouldSkipMove(metadata Metadata, sourcePath, targetPath string) bool {
	if o.config.Prompt && !o.promptForMoveConfirmation(metadata, sourcePath, targetPath) {
		PrintYellow("⏩ Skipping %s", metadata.Title)
		return true
	}
	return false
}

// destinationContainsFiles reports whether the directory at path contains
// any files directly in it. Subdirectories are ignored, so a folder that
// only contains subfolders is still an eligible destination. A missing
// directory is not considered occupied.
func destinationContainsFiles(path string) (bool, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

// executeMove performs the actual file moving operation for an audiobook directory,
// including logging and cleanup of empty directories.
func (o *Organizer) executeMove(sourcePath, targetPath string, metadata *Metadata) error {
	if err := o.validateDestination(targetPath); err != nil {
		return err
	}
	if o.inPlaceTargets != nil {
		if err := o.checkInPlaceBookDestination(sourcePath, targetPath); err != nil {
			return err
		}
	}
	if o.config.SkipDestinationHasFiles {
		occupied, err := destinationContainsFiles(filepath.Dir(targetPath))
		if err != nil {
			return err
		}
		if occupied {
			PrintYellow("⏩ Skipping %s: destination %s already contains files", metadata.Title, targetPath)
			return nil
		}
	}
	previousMoves, previousEntries := len(o.summary.Moves), len(o.logEntries)
	fileNames, err := o.moveFiles(sourcePath, targetPath, metadata)
	if !o.config.DryRun && len(fileNames) > 0 {
		logErr := o.updateLogAndCleanup(sourcePath, targetPath, fileNames)
		if logErr != nil && len(o.logEntries) == previousEntries {
			o.summary.Moves = o.summary.Moves[:previousMoves]
		}
		err = errors.Join(err, logErr)
	}
	if o.inPlaceTargets != nil && len(o.summary.Moves) > previousMoves {
		o.inPlaceTargets[strings.ToLower(targetPath)] = targetPath
		for parent := filepath.Dir(targetPath); isSubPathOf(o.config.BaseDir, parent); parent = filepath.Dir(parent) {
			o.inPlaceTargets[strings.ToLower(parent)] = ""
		}
	}
	return err
}

// checkInPlaceBookDestination keeps book directories separate in subsequent scans.
func (o *Organizer) checkInPlaceBookDestination(source, target string) error {
	if _, reserved := o.inPlaceTargets[strings.ToLower(target)]; reserved {
		return fmt.Errorf("overlapping in-place destination: %s", target)
	}
	entries, err := os.ReadDir(target)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("in-place destination is not empty: %s", target)
	}

	for parent := filepath.Dir(target); isSubPathOf(o.config.BaseDir, parent); parent = filepath.Dir(parent) {
		if o.inPlaceTargets[strings.ToLower(parent)] != "" {
			return fmt.Errorf("in-place destination is inside another planned book: %s", target)
		}
		if parent == source {
			continue
		}
		entries, err := os.ReadDir(parent)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if entry.Name() == MetadataFileName ||
				(o.config.UseEmbeddedMetadata && IsSupportedFile(strings.ToLower(filepath.Ext(entry.Name())))) {
				return fmt.Errorf("in-place destination is inside an existing book: %s", parent)
			}
		}
	}
	return nil
}

// OrganizeSingleFile organizes an individual file based on its embedded metadata.
// This is primarily used in flat mode where files are processed individually.
func (o *Organizer) OrganizeSingleFile(filePath string, provider MetadataProvider) error {
	readEmbedded := provider == nil
	if provider == nil {
		var err error
		provider, err = o.getMetadataProvider(filePath)
		if err != nil {
			return embeddedMetadataError{fmt.Errorf("error getting metadata provider: %w", err)}
		}
	}

	metadata, err := o.prepareMetadata(provider)
	if err != nil {
		return embeddedMetadataError{err}
	}

	o.logMetadataIfVerbose(metadata, provider)

	if err := metadata.Validate(); err != nil {
		return embeddedMetadataError{err}
	}
	if readEmbedded {
		o.summary.MetadataFound = append(o.summary.MetadataFound, filePath)
	}

	targetPath, err := o.calculateSingleFileTargetPathE(filePath, metadata)
	if err != nil {
		return fmt.Errorf("error calculating target path: %w", err)
	}

	if o.isAlreadyInCorrectLocation(filePath, targetPath) {
		return nil
	}

	if o.shouldSkipMove(metadata, filePath, targetPath) {
		return nil
	}

	return o.executeSingleFileMove(filePath, targetPath, metadata)
}

type embeddedMetadataError struct{ error }

func (e embeddedMetadataError) Unwrap() error { return e.error }

// StaticMetadataProvider returns caller-supplied metadata for a known source path.
type StaticMetadataProvider struct {
	metadata Metadata
}

// NewStaticMetadataProvider creates a metadata provider from already-loaded metadata.
func NewStaticMetadataProvider(metadata Metadata) *StaticMetadataProvider {
	return &StaticMetadataProvider{metadata: metadata}
}

// GetMetadata returns the static metadata.
func (p *StaticMetadataProvider) GetMetadata() (Metadata, error) {
	return p.metadata, nil
}

// OrganizePathWithMetadata organizes a known file or directory using caller-supplied metadata.
func (o *Organizer) OrganizePathWithMetadata(sourcePath string, metadata Metadata) error {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return fmt.Errorf("error checking source path: %w", err)
	}

	provider := NewStaticMetadataProvider(metadata)
	o.summary.MetadataFound = append(o.summary.MetadataFound, sourcePath)
	if info.IsDir() {
		return o.OrganizeAudiobook(sourcePath, provider)
	}
	return o.OrganizeSingleFile(sourcePath, provider)
}

// calculateSingleFileTargetPath determines the complete target path for a single file
// including both directory and filename components.
func (o *Organizer) calculateSingleFileTargetPath(filePath string, metadata Metadata) string {
	targetPath, _ := o.calculateSingleFileTargetPathE(filePath, metadata)
	return targetPath
}

func (o *Organizer) calculateSingleFileTargetPathE(
	filePath string,
	metadata Metadata,
) (string, error) {
	targetDir, err := o.calculateSingleFileTargetDirE(filePath, metadata)
	if err != nil {
		return "", err
	}
	targetFileName := filepath.Base(filePath)
	if ShouldAddTrackPrefix(metadata.TrackNumber, TrackTotalFromMetadata(metadata)) {
		targetFileName = AddTrackPrefix(targetFileName, metadata.TrackNumber)
	}
	return filepath.Join(targetDir, targetFileName), nil
}

// calculateSingleFileTargetDir determines the target directory for a single file
// based on the configured layout (author-only, author-title, author-series-title).
func (o *Organizer) calculateSingleFileTargetDir(filePath string, metadata Metadata) string {
	targetDir, _ := o.calculateSingleFileTargetDirE(filePath, metadata)
	return targetDir
}

func (o *Organizer) calculateSingleFileTargetDirE(
	filePath string,
	metadata Metadata,
) (string, error) {
	return o.layoutCalculator.CalculateTargetPathInBaseE(
		metadata,
		o.getBaseDirForSingleFile(filePath),
	)
}

// getBaseDirForSingleFile determines the base directory to use for single file operations,
// preferring the configured output directory over the source file's directory.
func (o *Organizer) getBaseDirForSingleFile(filePath string) string {
	if o.config.OutputDir != "" {
		return o.config.OutputDir
	}
	return filepath.Dir(filePath)
}

// executeSingleFileMove performs the actual moving of a single file, including
// directory creation, dry-run handling, and logging.
func (o *Organizer) executeSingleFileMove(filePath, targetPath string, metadata Metadata) error {
	targetDir := filepath.Dir(targetPath)
	if err := o.validateDestination(targetPath); err != nil {
		return err
	}
	if err := requireUnoccupied(targetPath); err != nil {
		return err
	}
	if o.inPlaceTargets[strings.ToLower(targetPath)] != "" {
		return fmt.Errorf("duplicate in-place destination: %s", targetPath)
	}

	if o.config.SkipDestinationHasFiles {
		occupied, err := destinationContainsFiles(filepath.Dir(targetDir))
		if err != nil {
			return err
		}
		if occupied {
			PrintYellow("⏩ Skipping %s: destination %s already contains files", metadata.Title, targetDir)
			return nil
		}
	}

	if err := o.fileOps.CreateDirIfNotExists(targetDir); err != nil {
		return fmt.Errorf("error creating target directory: %w", err)
	}

	if o.config.DryRun {
		message := o.formatDryRunMove(filePath, targetPath)
		fmt.Println(message)
		// Add to summary even in dry-run mode
		o.addSingleFileMoveToSummary(filePath, targetPath)
		return nil
	}

	if o.config.Verbose {
		message := o.formatVerboseMove(filePath, targetPath)
		fmt.Println(message)
	}

	if err := o.moveFile(filePath, targetPath); err != nil {
		PrintRed("❌ Error moving %s: %v", filePath, err)
		return err
	}

	originalName := filepath.Base(filePath)
	targetName := filepath.Base(targetPath)
	if err := o.updateLogAndCleanup(
		filepath.Dir(filePath),
		filepath.Dir(targetPath),
		[]FilePair{{From: originalName, To: targetName}},
	); err != nil {
		return err
	}
	o.addSingleFileMoveToSummary(filePath, targetPath)
	return nil
}

// addSingleFileMoveToSummary adds a single file move operation to the summary.
func (o *Organizer) addSingleFileMoveToSummary(filePath, targetPath string) {
	if o.inPlaceTargets != nil {
		o.inPlaceTargets[strings.ToLower(targetPath)] = targetPath
	}
	o.summary.Moves = append(o.summary.Moves, MoveSummary{
		From: filePath,
		To:   targetPath,
	})
}

// String formatting functions - return formatted strings instead of directly printing

// formatTestBookMove returns a formatted string for test book move operations.
func (o *Organizer) formatTestBookMove(audioFile, targetAudioPath string) string {
	return fmt.Sprintf("📦 Moving %s to %s", audioFile, targetAudioPath)
}

// formatDryRunMove returns a formatted string for dry-run move operations.
func (o *Organizer) formatDryRunMove(filePath, targetPath string) string {
	coloredPath := o.formatColoredPath(filePath, targetPath)
	return fmt.Sprintf("📦 [DRY-RUN] Would move %s", coloredPath)
}

// formatVerboseMove returns a formatted string for verbose move operations.
func (o *Organizer) formatVerboseMove(filePath, targetPath string) string {
	coloredPath := o.formatColoredPath(filePath, targetPath)
	return fmt.Sprintf("📦 Moving %s", coloredPath)
}

// formatColoredPath returns a complete formatted string showing source → target path transformation.
func (o *Organizer) formatColoredPath(filePath, targetPath string) string {
	sourcePath := o.formatColoredSourcePath(filePath)
	targetPath = o.formatTargetPathComponents(targetPath)
	return sourcePath + " to " + targetPath
}

// formatColoredSourcePath returns a formatted string representation of the source file path
// with track number and filename coloring.
func (o *Organizer) formatColoredSourcePath(filePath string) string {
	var result strings.Builder

	inputFilename := filepath.Base(filePath)
	inputDir := filepath.Dir(filePath)
	result.WriteString(inputDir + "/")

	trackPrefixRegex := regexp.MustCompile(`^(\d+)\s*-\s*`)
	if matches := trackPrefixRegex.FindStringSubmatch(inputFilename); len(matches) > 1 {
		trackNum := matches[1]
		restOfFilename := inputFilename[len(matches[0]):]
		result.WriteString(TrackNumberColor(trackNum + " - "))
		result.WriteString(FilenameColor(restOfFilename))
	} else {
		result.WriteString(FilenameColor(inputFilename))
	}

	return result.String()
}

// formatTargetPathComponents returns a formatted string representation of the target path
// with color coding for author, series, title, and filename components.
func (o *Organizer) formatTargetPathComponents(targetPath string) string {
	relPath := o.getRelativeTargetPath(targetPath)
	pathParts := strings.Split(filepath.ToSlash(relPath), "/")

	return o.formatPathComponentsWithColors(pathParts)
}

// formatPathComponentsWithColors returns a formatted string with path components colored appropriately.
func (o *Organizer) formatPathComponentsWithColors(pathParts []string) string {
	var result strings.Builder

	// Author
	if len(pathParts) > 1 {
		result.WriteString(AuthorColor(pathParts[0]))
	}

	// Series
	if len(pathParts) > 2 {
		result.WriteString("/")
		result.WriteString(SeriesColor(pathParts[1]))
	}

	// Title
	if len(pathParts) > 3 {
		result.WriteString("/")
		result.WriteString(TitleColor(pathParts[2]))
	}

	// Filename
	if len(pathParts) > 0 {
		result.WriteString("/")
		filename := pathParts[len(pathParts)-1]
		result.WriteString(o.formatColoredFilename(filename))
	}

	return result.String()
}

// formatColoredFilename returns a formatted filename string with track number coloring if present.
func (o *Organizer) formatColoredFilename(filename string) string {
	trackPrefixRegex := regexp.MustCompile(`^(\d+)\s*-\s*`)
	if matches := trackPrefixRegex.FindStringSubmatch(filename); len(matches) > 1 {
		trackNum := matches[1]
		restOfFilename := filename[len(matches[0]):]
		return TrackNumberColor(trackNum+" - ") + FilenameColor(restOfFilename)
	}
	return FilenameColor(filename)
}

// formatFileMove returns a formatted string for file move operations in moveFiles.
func (o *Organizer) formatFileMove(sourceName, targetFullPath string, isDryRun bool) string {
	var result strings.Builder

	if isDryRun {
		result.WriteString(TrackNumberColor("📦 [DRY-RUN] Moving "))
	} else {
		result.WriteString(TrackNumberColor("📦 Moving "))
	}

	result.WriteString(FilenameColor(sourceName))
	result.WriteString(" to ")
	result.WriteString(TargetPathColor(targetFullPath))

	return result.String()
}

// formatDirectoryMoveHeader returns a formatted string for directory move headers.
func (o *Organizer) formatDirectoryMoveHeader(sourcePath, targetPath string) string {
	return fmt.Sprintf("🔄 Moving contents from %s to %s", sourcePath, targetPath)
}

// getRelativeTargetPath converts an absolute target path to a relative path for display.
func (o *Organizer) getRelativeTargetPath(targetPath string) string {
	relPath, err := filepath.Rel(filepath.Dir(o.config.BaseDir), targetPath)
	if err != nil {
		return targetPath
	}
	return relPath
}

// logMetadataIfVerbose displays formatted metadata information when verbose mode is enabled.
func (o *Organizer) logMetadataIfVerbose(metadata Metadata, provider MetadataProvider) {
	if !o.config.Verbose {
		return
	}

	providerIcon, providerType := getProviderTypeDisplay(provider)
	fmt.Printf("\n%s Found %s\n", providerIcon, providerType)
	formatter := NewMetadataFormatter(metadata, o.config.FieldMapping)
	fmt.Print(formatter.FormatMetadataWithMapping())
	fmt.Println()
}

// getProviderTypeDisplay returns appropriate icon and description for different metadata providers.
func getProviderTypeDisplay(provider MetadataProvider) (string, string) {
	switch provider.(type) {
	case *JSONMetadataProvider:
		return "📋", "JSON metadata file"
	case *EPUBMetadataProvider:
		return "📚", "EPUB embedded metadata"
	case *AudioMetadataProvider:
		return "🎵", "Audio embedded metadata"
	case *FileMetadataProvider:
		return "🔍", "Auto-detected metadata"
	default:
		return "📄", "Metadata provider"
	}
}

// promptForMoveConfirmation asks the user for confirmation before moving files.
func (o *Organizer) promptForMoveConfirmation(
	metadata Metadata,
	sourcePath, targetPath string,
) bool {
	return o.PromptForConfirmation(metadata, sourcePath, targetPath)
}

// getMetadataProvider creates an appropriate metadata provider based on file extension.
func (o *Organizer) getMetadataProvider(filePath string) (MetadataProvider, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".epub":
		return NewEPUBMetadataProvider(filePath), nil
	case ".mp3", ".m4b", ".m4a":
		return NewAudioMetadataProvider(filePath), nil
	default:
		return nil, fmt.Errorf("unsupported file type: %s", ext)
	}
}

// updateLogAndCleanup records the move operation in logs and cleans up empty directories.
func (o *Organizer) updateLogAndCleanup(sourcePath, targetPath string, fileNames []FilePair) error {
	o.logEntries = append(o.logEntries, LogEntry{
		Timestamp:  time.Now(),
		SourcePath: sourcePath,
		TargetPath: targetPath,
		Files:      fileNames,
	})

	if err := o.saveLog(); err != nil {
		// Do not strand completed moves without durable recovery history.
		entry := &o.logEntries[len(o.logEntries)-1]
		for i := len(entry.Files) - 1; i >= 0; i-- {
			file := entry.Files[i]
			from, to := filepath.Join(targetPath, file.To), filepath.Join(sourcePath, file.From)
			if rollbackErr := moveNoReplace(from, to); rollbackErr != nil {
				return errors.Join(
					err,
					fmt.Errorf("rollback %s to %s failed: %w", from, to, rollbackErr),
				)
			}
			entry.Files = entry.Files[:i]
		}
		o.logEntries = o.logEntries[:len(o.logEntries)-1]
		return fmt.Errorf("saving organization log failed; moves rolled back: %w", err)
	}
	return nil
}

// readMetadataFromJSON reads and processes metadata from a JSON file,
// applying field mapping configuration.
func (o *Organizer) readMetadataFromJSON(filePath string) (Metadata, error) {
	provider := NewJSONMetadataProvider(filePath)
	metadata, err := provider.GetMetadata()
	if err != nil {
		return Metadata{}, err
	}

	metadata.ApplyFieldMapping(o.config.FieldMapping)

	return metadata, nil
}

// cleanEmptyParents recursively removes empty parent directories up to a specified boundary.
// It ensures that empty directories created during file moves are cleaned up properly.
func (o *Organizer) cleanEmptyParents(dir string, stopAt string) error {
	// Stop if we've reached the boundary directory
	if dir == stopAt || (o.config.OutputDir != "" && dir == o.config.OutputDir) {
		return nil
	}

	// Get absolute paths for more reliable comparison
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	absStopAt, err := filepath.Abs(stopAt)
	if err != nil {
		return err
	}

	// Extra safety check: make sure we don't go above the stop directory
	if absDir == absStopAt || isSubPathOf(absStopAt, absDir) {
		return nil
	}

	// Check if directory exists (it might have been removed by another operation)
	_, err = os.Stat(dir)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}

	// Check if directory is empty
	if !isEmptyDir(dir) {
		return nil
	}

	// Prompt for removal of parent directory if enabled
	if o.config.Prompt {
		if !o.PromptForDirectoryRemoval(dir, true) {
			if o.config.Verbose {
				PrintYellow("⏩ Skipping removal of parent directory %s", dir)
			}
			return nil
		}
	}

	if o.config.Verbose {
		PrintYellow("🗑️  Removing newly empty parent directory: %s", dir)
	}

	// Store parent before removing current directory
	parentDir := filepath.Dir(dir)

	// Remove the empty directory
	if !o.config.DryRun {
		if err := os.Remove(dir); err != nil {
			return fmt.Errorf("failed to remove empty parent directory %s: %v", dir, err)
		}

		// Add to summary
		o.summary.EmptyDirsRemoved = append(o.summary.EmptyDirsRemoved, dir)

		// After removing the directory, check if parent is now empty,
		// but don't go beyond the input directory
		if parentDir != o.config.BaseDir {
			if err := o.cleanEmptyParents(parentDir, o.config.BaseDir); err != nil {
				PrintRed("❌ Error cleaning parent directories: %v", err)
			}
		}
	}

	// Skip further processing of this directory since it's been removed
	return filepath.SkipDir
}

// isSubPathOf checks if a child path is a subdirectory of a parent path.
func isSubPathOf(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)

	// Split both paths into components
	parentParts := strings.Split(parent, string(filepath.Separator))
	childParts := strings.Split(child, string(filepath.Separator))

	// Child path must be longer than parent path
	if len(childParts) <= len(parentParts) {
		return false
	}

	// Check if child starts with parent
	for i := range parentParts {
		if parentParts[i] != childParts[i] {
			return false
		}
	}

	return true
}

// isEmptyDir is defined in organizer.go - removing duplicate

// debugLog logs debug messages only if verbose mode is enabled
func (o *Organizer) debugLog(format string, args ...interface{}) {
	if o.config.Verbose {
		log.Printf("[DEBUG] "+format, args...)
	}
}

// moveFile moves a file from source to target, handling cross-device moves
// by falling back to copy-and-delete when necessary.
func (o *Organizer) moveFile(source, target string) error {
	if o.config.DryRun {
		return nil
	}
	if err := o.fileOps.CreateDirIfNotExists(filepath.Dir(target)); err != nil {
		return err
	}
	return moveNoReplace(source, target)
}

// copyAndDeleteFile performs a copy-and-delete operation when os.Rename fails.
func (o *Organizer) copyAndDeleteFile(source, target, targetDir string) error {
	if o.config.DryRun {
		return nil
	}
	return copyNoReplace(source, target)
}

// syncTargetDirectory ensures that directory changes are written to disk.
func (o *Organizer) syncTargetDirectory(targetDir string) error {
	targetDirFile, err := os.Open(targetDir)
	if err != nil {
		return fmt.Errorf("error opening target directory: %w", err)
	}
	defer targetDirFile.Close()

	if err := targetDirFile.Sync(); err != nil {
		return fmt.Errorf("error syncing target directory: %w", err)
	}
	o.debugLog("Successfully synced target directory %s", targetDir)
	return nil
}

// moveFiles moves all files from a source directory to a target directory,
// handling track number prefixes and maintaining a list of moved files.
func (o *Organizer) moveFiles(
	sourcePath, targetPath string,
	dirMetadata *Metadata,
) ([]FilePair, error) {
	if o.config.Verbose {
		message := o.formatDirectoryMoveHeader(sourcePath, targetPath)
		PrintCyan("%s", message)
	}

	entries, err := os.ReadDir(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("error reading source directory: %w", err)
	}
	if o.inPlaceTargets != nil && sourcePath == o.config.BaseDir {
		entries = slices.DeleteFunc(entries, func(entry os.DirEntry) bool {
			return entry.Name() == LogFileName || entry.Name() == ".abook-rename.log"
		})
	}

	// Validate the whole book before moving metadata or any audio.
	if dirMetadata == nil {
		dirMetadata = o.getDirectoryMetadata(sourcePath)
	}
	planned := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		target := filepath.Join(
			targetPath,
			o.calculateFileTargetName(sourcePath, entry.Name(), dirMetadata),
		)
		if err := o.validateDestination(target); err != nil {
			return nil, err
		}
		if err := requireUnoccupied(target); err != nil {
			return nil, err
		}
		if planned[target] {
			return nil, fmt.Errorf("duplicate destination: %s", target)
		}
		planned[target] = true
	}
	if err := o.fileOps.CreateDirIfNotExists(targetPath); err != nil {
		return nil, err
	}
	files, err := o.processDirectoryFiles(entries, sourcePath, targetPath, dirMetadata)
	if len(files) > 0 {
		o.summary.Moves = append(o.summary.Moves, MoveSummary{From: sourcePath, To: targetPath})
	}
	return files, err
}

// getDirectoryMetadata attempts to load metadata from a metadata.json file in the directory.
func (o *Organizer) getDirectoryMetadata(sourcePath string) *Metadata {
	metadataPath := filepath.Join(sourcePath, MetadataFileName)
	if o.fileOps.FileExists(metadataPath) {
		provider := NewJSONMetadataProvider(metadataPath)
		if md, err := provider.GetMetadata(); err == nil {
			md.ApplyFieldMapping(o.config.FieldMapping) // Changed from 'metadata' to 'md'
			return &md
		}
	}
	return nil
}

// processDirectoryFiles processes individual files in a directory for moving.
func (o *Organizer) processDirectoryFiles(
	entries []os.DirEntry,
	sourcePath, targetPath string,
	dirMetadata *Metadata,
) ([]FilePair, error) {
	var fileNames []FilePair

	for _, entry := range entries {
		if entry.IsDir() {
			continue // Skip subdirectories
		}

		sourceName := filepath.Join(sourcePath, entry.Name())
		targetName := o.calculateFileTargetName(sourcePath, entry.Name(), dirMetadata)
		targetFullPath := filepath.Join(targetPath, targetName)

		if o.config.Verbose || o.config.DryRun {
			message := o.formatFileMove(sourceName, targetFullPath, o.config.DryRun)
			fmt.Println(message)
		}

		if !o.config.DryRun {
			if err := o.moveFile(sourceName, targetFullPath); err != nil {
				return fileNames, fmt.Errorf("moving %s: %w", sourceName, err)
			}
		}
		fileNames = append(fileNames, FilePair{From: entry.Name(), To: targetName})
	}

	return fileNames, nil
}

// calculateFileTargetName determines the target filename, adding track prefixes when appropriate.
func (o *Organizer) calculateFileTargetName(
	sourcePath, fileName string,
	dirMetadata *Metadata,
) string {
	// Use the FilenameNormalizer for consistent processing
	normalizer := NewFilenameNormalizer()

	if IsSupportedAudioFile(filepath.Ext(fileName)) {
		trackNumber, trackTotal := o.resolveFileTrackMetadata(sourcePath, fileName, dirMetadata)
		if ShouldAddTrackPrefix(trackNumber, trackTotal) {
			normalizer = normalizer.WithTrackPrefix(trackNumber)
		}
	}

	// Apply space replacement if configured
	if o.config.ReplaceSpace != "" {
		normalizer = normalizer.WithSpaceReplacement(o.config.ReplaceSpace)
	}

	return normalizer.Normalize(fileName)
}

// resolveFileTrackMetadata prefers embedded per-file track metadata over book-level values.
func (o *Organizer) resolveFileTrackMetadata(
	sourcePath, fileName string,
	dirMetadata *Metadata,
) (trackNumber, trackTotal int) {
	if IsSupportedAudioFile(filepath.Ext(fileName)) {
		filePath := filepath.Join(sourcePath, fileName)
		if fileMetadata, err := extractFileLevelMetadata(filePath); err == nil {
			trackNumber = fileMetadata.TrackNumber
			trackTotal = TrackTotalFromMetadata(fileMetadata)
			if trackNumber > 0 {
				return trackNumber, trackTotal
			}
		}
	}

	if dirMetadata != nil {
		return dirMetadata.TrackNumber, TrackTotalFromMetadata(*dirMetadata)
	}

	return 0, 0
}
