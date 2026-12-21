package main

// AlienWRT Installer (Go backend). Starts the installer UI on 127.0.0.1.

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"
)

//go:embed assets images/manifest.json
var embeddedFS embed.FS

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func main() {
	port := flag.Int("port", 0, "local port (default: random free port)")
	demo := flag.Bool("demo", false, "simulate every step; never contact a router")
	image := flag.String("image", "", "path to the verified sysupgrade image")
	noOpen := flag.Bool("no-open", false, "do not open the browser")
	flag.Parse()

	manifest, err := loadManifest()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot load manifest:", err)
		os.Exit(1)
	}
	engine, err := newEngine(manifest, *demo, *image)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot start installer:", err)
		os.Exit(1)
	}
	handler, err := newInstallerServer(engine)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot start server:", err)
		engine.cleanup()
		os.Exit(1)
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot listen:", err)
		engine.cleanup()
		os.Exit(1)
	}
	actualPort := listener.Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("http://127.0.0.1:%d/", actualPort)
	server := &http.Server{Handler: handler}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()

	fmt.Printf("AlienWRT Installer preview: %s\n", url)
	fmt.Println("Press Ctrl+C to stop.")
	if *demo {
		fmt.Println("Demo mode: no router will be contacted.")
	}
	if !*noOpen {
		go func() {
			time.Sleep(500 * time.Millisecond)
			openBrowser(url)
		}()
	}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "Server error:", err)
	}
	engine.cleanup()
}
