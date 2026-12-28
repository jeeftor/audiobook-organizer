package cmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/jeeftor/audiobook-organizer/internal/app"
	"github.com/jeeftor/audiobook-organizer/internal/server"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var webCmd = &cobra.Command{
	Use:   "web",
	Short: "Start the local browser-based web UI",
	Long: `Start the Audiobook Organizer local web UI.

The web UI serves from the same binary and binds to localhost by default.
It exposes local API endpoints for scan, preview, rename, and Audiobookshelf
configuration while reusing the existing organizer and ABS packages.`,
	RunE: runWeb,
}

func init() {
	addWebFlags(webCmd)
	rootCmd.AddCommand(webCmd)
}

func addWebFlags(cmd *cobra.Command) {
	cmd.Flags().String("host", "127.0.0.1", "Host interface for the local web UI")
	cmd.Flags().Int("port", 0, "Port for the local web UI (0 chooses an available port)")
	cmd.Flags().Bool("open", true, "Open the web UI in the default browser")
	cmd.Flags().Bool("no-open", false, "Do not open the web UI in the default browser")
	cmd.Flags().
		Bool("no-token", false, "Disable session token authentication (use when a trusted reverse proxy handles access control)")
	cmd.Flags().
		StringSlice("browse-root", nil, "Server directory root available to the web UI (repeatable)")
}

func runWeb(cmd *cobra.Command, args []string) error {
	host, _ := cmd.Flags().GetString("host")
	port, _ := cmd.Flags().GetInt("port")
	openBrowser, _ := cmd.Flags().GetBool("open")
	noOpen, _ := cmd.Flags().GetBool("no-open")
	browseRoots, _ := cmd.Flags().GetStringSlice("browse-root")
	if noOpen {
		openBrowser = false
	}

	noToken, _ := cmd.Flags().GetBool("no-token")

	var token string
	if !noToken {
		var err error
		token, err = newSessionToken()
		if err != nil {
			return err
		}
	}

	webConfig := initialWebConfig(viper.GetViper(), host, port, openBrowser)
	webConfig.BrowseRoots = browseRoots
	service := app.NewService(webConfig)
	webServer, err := server.New(server.Config{Token: token}, service)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		return err
	}
	url := server.URL(host, listener, token)

	fmt.Fprintf(cmd.OutOrStdout(), "Audiobook Organizer web UI running at:\n%s\n", url)
	if warning := webBindWarning(host, runningInContainer()); warning != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), warning)
	}
	if noToken && !isLoopbackHost(host) {
		fmt.Fprintln(
			cmd.ErrOrStderr(),
			"Warning: session token disabled. Ensure access is restricted by your reverse proxy.",
		)
	}
	if openBrowser {
		if err := openURL(url); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "Could not open browser automatically: %v\n", err)
		}
	}

	return webServer.Serve(context.Background(), listener)
}

func initialWebConfig(
	settings *viper.Viper,
	host string,
	port int,
	openBrowser bool,
) app.WebConfig {
	inputDir := firstNonEmpty(settings.GetString("input"), settings.GetString("dir"))
	outputDir := firstNonEmpty(settings.GetString("output"), settings.GetString("out"))
	config := app.DefaultWebConfig(host, port, openBrowser, inputDir, outputDir)
	config.Organizer.Layout = firstNonEmpty(settings.GetString("layout"), config.Organizer.Layout)
	config.Organizer.LayoutTemplate = settings.GetString("layout-template")
	config.Organizer.Flat = settings.GetBool("flat")
	config.Organizer.UseEmbeddedMetadata = config.Organizer.Flat ||
		settings.GetBool(useEmbeddedMetaKey)
	config.Organizer.RemoveEmpty = settings.GetBool(removeEmptyKey)
	config.Rename.Template = firstNonEmpty(
		settings.GetString("template"),
		settings.GetString("rename-template"),
		config.Rename.Template,
	)
	return config
}

func webBindWarning(host string, inContainer bool) string {
	if inContainer && isLoopbackHost(host) {
		return "Warning: web UI is bound to loopback inside a container; published Docker ports cannot reach it. Use --host=0.0.0.0 or an in-container proxy."
	}
	if !isLoopbackHost(host) {
		return "Warning: web UI is network-reachable. Treat the session-token URL as a password and prefer a trusted HTTPS/authenticated reverse proxy."
	}
	return ""
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

func runningInContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	contents, err := os.ReadFile("/proc/1/cgroup")
	if err != nil {
		return false
	}
	return strings.Contains(string(contents), "docker") ||
		strings.Contains(string(contents), "containerd")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func newSessionToken() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("creating web session token: %w", err)
	}
	return hex.EncodeToString(bytes), nil
}

func openURL(url string) error {
	var command string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		command = "open"
		args = []string{url}
	case "windows":
		command = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", url}
	default:
		command = "xdg-open"
		args = []string{url}
	}
	cmd := exec.Command(command, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Start()
}
