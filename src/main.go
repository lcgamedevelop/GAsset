package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/app/desktop"
	"github.com/lcgamedevelop/GAsset/src/app/headless"
	"github.com/lcgamedevelop/GAsset/src/app/mcpcli"
	"github.com/lcgamedevelop/GAsset/src/app/runtimeassets"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
)

func main() {
	stateDir := flag.String("state-dir", "", "directory for this application's state")
	safeMode := flag.Bool("safe-mode", false, "start the core with plugin activation suspended")
	sftpAuthorization := flag.String("sftp-authorize-slot", "", "check an SSH tool certificate against an SFTP slot lease directory")
	sftpConfig := flag.String("sftp-config", "", "read configuration for provisioned OpenSSH SFTP slots")
	withoutGUI := flag.Bool("headless", false, "serve MCP without a visible application window")
	hidden := flag.Bool("hidden", false, "create the desktop window without showing it")
	mcpEndpoint := flag.String("mcp", "", "call a GAsset MCP endpoint from the command line")
	listen := flag.String("listen", "127.0.0.1:0", "headless MCP listening address")
	workspace := flag.String("workspace", "", "headless workspace name or registered ID")
	tokenFile := flag.String("token-file", "", "headless bearer token file")
	readyFile := flag.String("ready-file", "", "write headless MCP endpoints and server identity to this file")
	writes := flag.Bool("allow-writes", false, "grant headless file changes")
	administration := flag.Bool("allow-admin", false, "grant headless host and plugin administration")
	allowHTTP := flag.Bool("allow-http", false, "allow cleartext MCP on a non-loopback headless listener")
	certificate := flag.String("tls-cert", "", "headless HTTPS certificate file")
	key := flag.String("tls-key", "", "headless HTTPS private key file")
	var mounts pathsFlag
	flag.Var(&mounts, "mount", "folder to register on first headless startup; repeat for multiple folders")
	flag.Parse()
	if *sftpAuthorization != "" {
		if flag.NArg() != 2 {
			os.Exit(1)
		}
		line, err := automation.AuthorizeSFTPSlot(*sftpAuthorization, flag.Arg(0), flag.Arg(1))
		if err != nil {
			os.Exit(1)
		}
		if _, err := fmt.Fprintln(os.Stdout, line); err != nil {
			os.Exit(1)
		}
		return
	}
	if *mcpEndpoint != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := mcpcli.Run(ctx, *mcpEndpoint, *tokenFile, *workspace, flag.Args(), os.Stdout)
		stop()
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		startupError(err, *withoutGUI || *hidden)
	}
	layout, err := runtimeassets.Open(executable)
	if err != nil {
		startupError(err, *withoutGUI || *hidden)
	}
	startup := host.Startup{Installation: layout.Installation, Packages: &layout.Packages, SafeMode: *safeMode}
	library.ProtectInstallation(layout.Protected)
	directory := *stateDir
	if directory == "" {
		path, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatal(err)
		}
		directory = filepath.Join(path, "mygo-library")
	}
	if err := library.CheckInstallationWrite(directory); err != nil {
		startupError(err, *withoutGUI || *hidden)
	}
	compilers := documents.Compilers{"uipreview": artboard.Compile}
	if *withoutGUI {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := headless.Run(ctx, headless.Options{
			StateDir: directory, Mounts: mounts, Workspace: *workspace, Listen: *listen,
			TokenFile: *tokenFile, ReadyFile: *readyFile, Writes: *writes, Certificate: *certificate,
			Key: *key, Administration: *administration, AllowHTTP: *allowHTTP, SFTPConfig: *sftpConfig, Startup: &startup,
		}, compilers)
		stop()
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	bridge := documents.NewBridge()
	var startupErr error
	mygo.App.WhenReady(func() {
		desktop.Open(directory, bridge, compilers, *hidden, startup, func(err error) {
			if err != nil {
				startupErr = err
				mygo.App.Quit()
			}
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	if startupErr != nil {
		log.Fatal(startupErr)
	}
}

func startupError(err error, background bool) {
	log.Print(err)
	if !background {
		mygo.App.WhenReady(func() {
			go func() {
				_, _ = mygo.Dialog.Message(mygo.MessageOptions{
					Title: "GAsset could not start", Message: err.Error(),
					Detail: "Restore the matching installation files and reopen GAsset.",
				})
				mygo.App.Quit()
			}()
		})
		_ = mygo.App.Run()
	}
	os.Exit(1)
}

type pathsFlag []string

func (p *pathsFlag) String() string { return fmt.Sprint([]string(*p)) }
func (p *pathsFlag) Set(value string) error {
	*p = append(*p, value)
	return nil
}
